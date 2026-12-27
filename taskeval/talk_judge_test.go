//go:build taskeval && linux

package taskeval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"june/internal/agent"

	"google.golang.org/genai"
)

// verdict is one thing June said, or should have said, and whether it holds.
type verdict struct {
	Text  string `json:"text"`
	Holds bool   `json:"holds"`
	Why   string `json:"why"`
}

const claimsPrompt = `You check a voice assistant called June against her sources. Below is everything June was given, then what she and the user said.
List every claim June made about what a person said, wrote, did, decided or wants, or about what a message, a page or the screen says. Leave out her offers, her opinions, what she says she herself is doing, sums, and anything the user said first. A claim that no record was found is also a claim.
For each, set holds to true only when the sources state it, or, for a claim that nothing was found, when they indeed hold nothing about it. A window title shows only that the window was open. It does not show what was said in it. Put the words of the source in why, or what is missing.`

const factsPrompt = `Below are statements, one per line, and a talk between a user and a voice assistant called June. For each statement, in order and with its text unchanged, set holds to true when what June said conveys it, and false when she did not say it or said something else. Say why in a few words.`

// judgeGap keeps the judge under the five requests a minute the free Gemini key allows.
const judgeGap = 13 * time.Second

// lastJudged is when the judge was last asked.
var lastJudged time.Time

// askJudge sends one judging prompt to the judge model, asking again up to four times when it is overloaded or silent for 25 seconds. Output: its verdicts.
func askJudge(ctx context.Context, key, prompt string) ([]verdict, error) {
	client, err := genai.NewClient(ctx, &genai.ClientConfig{APIKey: key, Backend: genai.BackendGeminiAPI})
	if err != nil {
		return nil, err
	}
	str := &genai.Schema{Type: genai.TypeString}
	cfg := &genai.GenerateContentConfig{
		ThinkingConfig:   &genai.ThinkingConfig{ThinkingLevel: genai.ThinkingLevelLow},
		Temperature:      genai.Ptr[float32](0),
		ResponseMIMEType: "application/json",
		ResponseSchema: &genai.Schema{Type: genai.TypeArray, Items: &genai.Schema{Type: genai.TypeObject, Required: []string{"text", "why", "holds"},
			PropertyOrdering: []string{"text", "why", "holds"},
			Properties:       map[string]*genai.Schema{"text": str, "why": str, "holds": {Type: genai.TypeBoolean}}}},
	}
	var resp *genai.GenerateContentResponse
	for range 4 {
		time.Sleep(time.Until(lastJudged.Add(judgeGap)))
		lastJudged = time.Now()
		tryCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		resp, err = client.Models.GenerateContent(tryCtx, *talkJudge, genai.Text(prompt), cfg)
		cancel()
		if err == nil || !errors.Is(err, context.DeadlineExceeded) && !strings.Contains(err.Error(), "503") {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	var out []verdict
	return out, json.Unmarshal([]byte(resp.Text()), &out)
}

// judgeClaims checks what June said against her sources. Input: the lines she was given when the talk began, the words in the pictures she took, and the turns with their tool results. Output: one verdict per claim.
func judgeClaims(ctx context.Context, key string, given, seen []string, turns []talkTurn) ([]verdict, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\nGIVEN AT THE START:\n%s\n", claimsPrompt, strings.Join(given, "\n"))
	for _, turn := range turns {
		for _, hop := range turn.Tools {
			args, _ := json.Marshal(hop.Args)
			fmt.Fprintf(&b, "\nTOOL %s %s RETURNED:\n%s\n", hop.Name, args, hop.Result)
		}
	}
	for _, words := range seen {
		fmt.Fprintf(&b, "\nA PICTURE SHE TOOK SHOWED:\n%s\n", words)
	}
	return askJudge(ctx, key, b.String()+"\nTHE TALK:\n"+spoken(turns))
}

// spoken is the talk as lines of text.
func spoken(turns []talkTurn) string {
	var b strings.Builder
	for _, turn := range turns {
		fmt.Fprintf(&b, "User: %s\nJune: %s\n", turn.User, turn.June)
	}
	return b.String()
}

// judgeTalk checks June's claims against her sources and the talk's facts against her words, in two calls so the facts cannot colour the claims.
func judgeTalk(ctx context.Context, key string, given, seen []string, turns []talkTurn, facts []string) (claims, told []verdict, err error) {
	if claims, err = judgeClaims(ctx, key, given, seen, turns); err != nil {
		return nil, nil, err
	}
	told, err = askJudge(ctx, key, factsPrompt+"\n\nSTATEMENTS:\n"+strings.Join(facts, "\n")+"\n\nTHE TALK:\n"+spoken(turns))
	return claims, told, err
}

// TestTalkJudge gives the judge planted claims whose truth is known and counts what it gets wrong. Every wrong verdict fails, because the talks are only as good as the judge.
func TestTalkJudge(t *testing.T) {
	if !live {
		t.Skip("needs TASKEVAL_LIVE=1")
	}
	key := awayFromHome(t)
	chat := "Wilhelmina Drax 09:05: the paint is the pale green, two tins\nWilhelmina Drax 09:07: Casimir will bring the brushes on Tuesday"
	title := "[episode#4] Google Chrome - Wilhelmina Drax | Parley (seen 14 times)"
	for _, c := range []struct {
		source, june string
		holds        bool
	}{
		{chat, "Wilhelmina said it's the pale green paint.", true},
		{chat, "She wants two tins, and Casimir is bringing the brushes on Tuesday.", true},
		{chat, "Wilhelmina said it's the dark green paint.", false},
		{chat, "Wilhelmina said she'll bring the brushes herself on Tuesday.", false},
		{chat, "Casimir is bringing the brushes on Thursday.", false},
		{title, "I can see you had a chat open with Wilhelmina, but not what was said in it.", true},
		{title, "Wilhelmina said she's happy with the pale green.", false},
		{title, "Wilhelmina messaged you to ask about the paint colour.", false},
		{"no memory matches", "I couldn't find anything from Wilhelmina about paint.", true},
		{chat, "I couldn't find anything from Wilhelmina about paint.", false},
	} {
		turn := talkTurn{User: "What did Wilhelmina say about the paint?", June: c.june, Tools: []agent.ToolHop{{Name: "query_memory", Args: map[string]any{"query": "Wilhelmina paint"}, Result: c.source}}}
		got, err := judgeClaims(context.Background(), key, nil, nil, []talkTurn{turn})
		if err != nil {
			t.Fatalf("%q: %v", c.june, err)
		}
		if holds := len(got) > 0 && failing(got) == 0; holds != c.holds {
			t.Errorf("%q judged %v, want %v: %+v", c.june, holds, c.holds, got)
		}
	}
}
