package hide

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// head is the model's last layer as little-endian float32: 384 weights for each label, then one bias for each label.
//
//go:embed head.bin
var head []byte

// labels are the stand-in kinds of the model's labels two by two (begin and inside), after label 0 which means nothing private: person, street, birthday, id, secret, user name, company, product, place, date, public figure. An empty kind is kept, and a Place is kept unless it continues an address. The model cannot tell a public figure from a friend, so both are hidden.
var labels = []string{"Person", "Address", "Birthday", "Account", "Secret", "Person", "", "", "Place", "", "Person"}

const (
	width = 384
	// lean is added to the private labels' scores: a value hidden by mistake is put back later, a missed one is not.
	lean float32 = 1
	// The model reads at most 256 tokens at once, two of them its start and end marks. Neighbouring windows share the rest.
	window, step = 254, 222
)

var wordPattern = regexp.MustCompile(`[^\s\p{Z}\p{C}]+`)

// piece is one token of the text: its id and the bytes it covers.
type piece struct{ id, start, end int }

// classifyWithin is how long the model may take over one text. It reads about 20 KB a second on an idle laptop.
var classifyWithin = time.Minute

// classify labels every token of text on the server at url and returns the private spans, each widened to whole words.
func classify(ctx context.Context, url, text string) ([]span, error) {
	ctx, cancel := context.WithTimeout(ctx, classifyWithin)
	defer cancel()
	at := wordPattern.FindAllStringIndex(text, -1)
	words := make([]string, len(at))
	for i, w := range at {
		words[i] = text[w[0]:w[1]]
	}
	tokens := map[string][]piece{}
	if err := tokenize(ctx, url, slices.Compact(slices.Sorted(slices.Values(words))), tokens); err != nil {
		return nil, err
	}
	var pieces []piece
	for i, w := range at {
		for _, p := range tokens[words[i]] {
			pieces = append(pieces, piece{p.id, w[0] + p.start, w[0] + p.end})
		}
	}
	kinds := make([]string, len(pieces))
	var wg sync.WaitGroup
	var mu sync.Mutex
	var failed error
	busy := make(chan struct{}, 4)
	for from := 0; from < len(pieces); from += step {
		busy <- struct{}{}
		wg.Go(func() {
			defer func() { <-busy }()
			found, err := label(ctx, url, pieces[from:min(from+window, len(pieces))])
			mu.Lock()
			defer mu.Unlock()
			failed = cmp.Or(failed, err)
			for i, k := range found {
				kinds[from+i] = cmp.Or(k, kinds[from+i])
			}
		})
	}
	wg.Wait()
	if failed != nil {
		return nil, failed
	}
	var spans []span
	inWord := func(r rune) bool { return nameWord.MatchString(string(r)) }
	notWord := func(r rune) bool { return !inWord(r) }
	for i, p := range pieces {
		if kinds[i] == "" || strings.IndexFunc(text[p.start:p.end], inWord) < 0 {
			continue
		}
		s := span{strings.LastIndexFunc(text[:p.start], notWord) + 1, len(text), kinds[i]}
		if n := strings.IndexFunc(text[p.end:], notWord); n >= 0 {
			s.end = p.end + n
		}
		n := len(spans) - 1
		if n >= 0 && spans[n].kind == "Address" && (s.kind == "Address" || s.kind == "Place") && strings.Trim(text[min(spans[n].end, s.start):s.start], " ,") == "" {
			spans[n].end = max(spans[n].end, s.end)
		} else if s.kind != "Place" {
			spans = append(spans, s)
		}
	}
	return spans, nil
}

// label returns the kind of each token of one window, "" for those that are kept.
func label(ctx context.Context, url string, part []piece) ([]string, error) {
	ids := []int{0}
	for _, p := range part {
		ids = append(ids, p.id)
	}
	var out []struct{ Embedding [][]float32 }
	if err := post(ctx, url+"/embedding", map[string]any{"content": append(ids, 2), "embd_normalize": -1}, &out); err != nil {
		return nil, err
	}
	if len(out) != 1 || len(out[0].Embedding) != len(part)+2 {
		return nil, fmt.Errorf("hide: the model did not answer for every token")
	}
	kinds := make([]string, len(part))
	for i := range part {
		kinds[i] = kindOf(out[0].Embedding[i+1])
	}
	return kinds, nil
}

// tokenize splits words into tokens and files them in tokens. Every word opens with a token that has a space before it, so the words go in one request; when the count of words does not come back, they are split in halves and asked again. When the model rewrites a word's characters, each of its tokens covers the whole word.
func tokenize(ctx context.Context, url string, words []string, tokens map[string][]piece) error {
	if len(words) == 0 {
		return nil
	}
	var out struct {
		Tokens []struct {
			ID    int
			Piece json.RawMessage
		}
	}
	if err := post(ctx, url+"/tokenize", map[string]any{"content": strings.Join(words, " "), "with_pieces": true, "parse_special": false}, &out); err != nil {
		return err
	}
	var ids [][]int
	var spelled []string
	for i, t := range out.Tokens {
		var s string
		json.Unmarshal(t.Piece, &s)
		if i == 0 || len(words) > 1 && strings.HasPrefix(s, " ") {
			ids, spelled = append(ids, nil), append(spelled, "")
		}
		n := len(ids) - 1
		ids[n], spelled[n] = append(ids[n], t.ID), spelled[n]+"\x00"+strings.TrimPrefix(s, " ")
	}
	if len(ids) != len(words) && len(words) > 1 {
		half := len(words) / 2
		return errors.Join(tokenize(ctx, url, words[:half], tokens), tokenize(ctx, url, words[half:], tokens))
	}
	for i := range ids {
		word, end := words[i], 0
		exact := strings.ReplaceAll(spelled[i], "\x00", "") == word
		for j, s := range strings.Split(spelled[i], "\x00")[1:] {
			p := piece{ids[i][j], 0, len(word)}
			if exact {
				p.start, p.end = end, end+len(s)
				end = p.end
			}
			tokens[word] = append(tokens[word], p)
		}
	}
	return nil
}

// kindOf applies the model's last layer to one token's vector. Output: the stand-in kind of the best label, "" for one that is kept.
func kindOf(v []float32) string {
	at := func(i int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(head[4*i:])) }
	best, kind := float32(math.Inf(-1)), ""
	for l := range 1 + 2*len(labels) {
		score := at((1+2*len(labels))*width + l)
		for i, x := range v {
			score += x * at(l*width+i)
		}
		k := ""
		if l > 0 {
			k = labels[(l-1)/2]
		}
		if k != "" && k != "Place" {
			score += lean
		}
		if score > best {
			best, kind = score, k
		}
	}
	return kind
}

// post sends body as JSON to the local server and decodes the answer into out.
func post(ctx context.Context, url string, body, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("hide: the local model answered %s", resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
