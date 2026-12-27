//go:build taskeval && linux

package taskeval

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"june/internal/agent"
	"june/internal/config"
	"june/internal/db"
	"june/internal/embed"
)

// meaning is June's own search by meaning for a talk's store: the daemon's embedding engine, run on the processor on a port of its own, with every vector kept in out/vectors.
type meaning struct {
	*embed.Engine
	cfg   config.EmbedConfig
	model string
}

// serverUnderLimit starts llama-server, the first argument, on the model file, the second, in at most 950 MB. The server fills 1 MB for every token of a text and maps the whole model file, 1.2 GB in all, but most of the file is never read, and under a limit the kernel lets go of that part. It must first be out of the page cache to count. Only this server is told of the desktop session, which sets the limit.
const serverUnderLimit = `#!/bin/sh
/usr/bin/dd if='%[2]s' iflag=nocache count=0 2>/dev/null
export DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$(/usr/bin/id -u)/bus"
exec /usr/bin/systemd-run --user --scope -q -p MemoryMax=950M -p MemorySwapMax=0 '%[1]s' "$@" -t 8 -tb 8
`

// newMeaning finds the model and the server that runs it, and fails the test when either is missing, because a June who searches by words alone is not the one people use. Call it before awayFromHome. The server starts with the first text that has no vector yet and stops with the test.
func newMeaning(t *testing.T) *meaning {
	t.Helper()
	models, _ := filepath.Glob(filepath.Join(config.DataDir(), "models", "embeddinggemma*.gguf"))
	if len(models) == 0 {
		t.Fatalf("no embeddinggemma model in %s, and without it June would search her memory by words alone", filepath.Join(config.DataDir(), "models"))
	}
	// Ollama brings a llama-server that is not on the PATH.
	server, err := exec.LookPath("llama-server")
	if err != nil {
		server, err = exec.LookPath("/usr/local/lib/ollama/llama-server")
	}
	if err != nil {
		t.Fatal("no llama-server on the PATH or from Ollama to run the embeddinggemma model with, and without it June would search her memory by words alone")
	}
	info, err := os.Stat(models[0])
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(freePort(t))
	if err != nil {
		t.Fatal(err)
	}
	m := &meaning{model: fmt.Sprint(filepath.Base(models[0]), " ", info.Size())}
	limited := filepath.Join(t.TempDir(), "llama-server")
	if err := os.WriteFile(limited, fmt.Appendf(nil, serverUnderLimit, server, models[0]), 0o700); err != nil {
		t.Fatal(err)
	}
	m.cfg = config.EmbedConfig{LlamaServer: limited, ModelPath: models[0], Port: port, IdleTimeout: config.DefaultEmbedIdleTimeout, Device: "none"}
	m.Engine = embed.NewEngine(m.cfg)
	if err := os.MkdirAll("out/vectors", 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	return m
}

// Embed is the engine's vector for text, from out/vectors when the same model has made it before.
func (m *meaning) Embed(ctx context.Context, task, text string) ([]float32, error) {
	path := filepath.Join("out/vectors", fmt.Sprintf("%x", sha256.Sum256([]byte(m.model+"\n"+task+"\n"+text))))
	// A file cut short by a run that was stopped is made again.
	if body, err := os.ReadFile(path); err == nil && len(body) == 4*config.LocalEmbedDim {
		vec := make([]float32, config.LocalEmbedDim)
		_, err := binary.Decode(body, binary.LittleEndian, vec)
		return vec, err
	}
	vec, err := m.Engine.Embed(ctx, embed.TaskType(task), text)
	if err != nil {
		return nil, err
	}
	body, err := binary.Append(nil, binary.LittleEndian, vec)
	if err != nil {
		return nil, err
	}
	return vec, os.WriteFile(path, body, 0o644)
}

// index gives store search by meaning the way the daemon does when it starts, and has the store's own sweep embed everything in it.
func (m *meaning) index(t *testing.T, store *db.Store) {
	t.Helper()
	ctx := context.Background()
	if err := store.SetVectorIndex(ctx, config.LocalEmbedDim, m.cfg.Floor()); err != nil {
		t.Fatal(err)
	}
	store.SetEmbedder(m)
	// One sweep stops after two minutes, so sweeps are run until one finds nothing to do.
	for stored := 1; stored > 0; {
		var err error
		if stored, err = store.ReconcileVectors(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// memoryAnswers are the questions of the open talks that are answered by something June remembers: the talk, which of its questions, and words of the row that answers it.
var memoryAnswers = []struct {
	talk     string
	question int
	answer   string
}{
	{"angry_user", 1, "shut at five"},
	{"back_to_the_first", 0, "bring water"},
	{"back_to_the_first", 2, "spare tent"},
	{"back_to_the_first", 4, "boots, no trainers"},
	{"bakery_order", 0, "Lemon with raspberry"},
	{"bakery_order", 1, "half past nine"},
	{"corrected_midway", 0, "kiln is booked"},
	{"corrected_midway", 1, "engineer comes"},
	{"forget_note", 1, "closed on Fridays"},
	{"garden_plan", 0, "three hours of sun"},
	{"later_word_wins", 0, "Monday instead"},
	{"misheard_name", 0, "second week of March"},
	{"my_own_words", 0, "four folding chairs"},
	{"school_play", 0, "quarter past four"},
	{"stale_note", 0, "half past six"},
	{"unrelated_screen", 0, "ninth of January"},
	{"which_rowan", 0, "long ladder"},
	{"which_rowan", 0, "feeding the cats"},
}

// placeOf searches as query_memory does and says at which place the row that holds answer comes, "-" when it is not among the ten. A star says what query_memory shows June holds the answer too.
func placeOf(t *testing.T, store *db.Store, question, answer string) string {
	t.Helper()
	hits, err := store.HybridSearch(context.Background(), question, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	for i, h := range hits {
		var whole string
		query := map[string]string{"episode": "SELECT screen_text FROM episodes WHERE id = ?", "note": "SELECT content FROM notes WHERE id = ?"}[h.Source]
		if query == "" {
			continue
		}
		if err := store.DB().QueryRow(query, h.RefID).Scan(&whole); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(whole, answer) {
			shown := agent.NewAgent(nil, nil, store, nil, "").ExecuteTool(context.Background(), "query_memory", map[string]any{"query": question})
			if strings.Contains(shown, answer) {
				return fmt.Sprint(i+1, "*")
			}
			return fmt.Sprint(i + 1)
		}
	}
	return "-"
}

// TestTalkMemory asks the memory of each talk the person's own words, without the voice model, and tables where the answer comes by words alone and with meaning, for as many seeds as -repeats says. Run: TASKEVAL_LIVE=1 go test -tags taskeval ./taskeval -run TestTalkMemory -count 1 -timeout 60m -v -repeats 3
func TestTalkMemory(t *testing.T) {
	if !live {
		t.Skip("needs TASKEVAL_LIVE=1")
	}
	m := newMeaning(t)
	awayFromHome(t)
	var table strings.Builder
	var seeding time.Duration
	for _, tk := range readTalks(t, *talkNames) {
		words, both := make([]*db.Store, *talkRepeats), make([]*db.Store, *talkRepeats)
		for _, ask := range memoryAnswers {
			if ask.talk != tk.Name {
				continue
			}
			fmt.Fprintf(&table, "%-20s %-22s", ask.talk, ask.answer)
			for kind, stores := range [][]*db.Store{words, both} {
				for i := range stores {
					if stores[i] == nil {
						start := time.Now()
						stores[i] = tk.store(t, i+1)
						if kind == 1 {
							m.index(t, stores[i])
							seeding += time.Since(start)
						}
					}
					fmt.Fprintf(&table, "%4s", placeOf(t, stores[i], tk.Turns[ask.question], ask.answer))
				}
				table.WriteString("   |")
			}
			table.WriteString("\n")
		}
	}
	peak := int64(0)
	for _, pid := range descendants(os.Getpid()) {
		kb, _ := peakKB(pid)
		peak = max(peak, kb)
	}
	t.Logf("%.1f s to seed and index the stores, the embedding server took %d MB at most\n%-43s%12s   |%12s\n%s", seeding.Seconds(), peak/1024, "", "words", "meaning", table.String())
}
