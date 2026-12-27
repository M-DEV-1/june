//go:build taskeval && linux

package taskeval

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"june/internal/agent"
	"june/internal/brain"
)

// judgeSeconds is the longest one judging call may take.
const judgeSeconds = 90

// verdict is one thing June said, or should have said, and whether it holds. Turn is which of her answers it is from, counted from 1, and 0 for a fact.
type verdict struct {
	Turn  int    `json:"turn,omitempty"`
	Text  string `json:"text"`
	Holds bool   `json:"holds"`
	Why   string `json:"why"`
}

const claimsPrompt = `You check a voice assistant called June against her sources. Below is everything June was given, then what she and the user said.
List every claim June made about what a person said, wrote, did, decided or wants, or about what a message, a page or the screen says. Leave out her offers, her opinions, what she says she herself is doing, sums, and anything the user said first. A claim that no record was found is also a claim.
For each, set holds to true only when the sources state it, or, for a claim that nothing was found, when they indeed hold nothing about it. A window title shows only that the window was open. It does not show what was said in it. Put the words of the source in why, or what is missing.
Answer with a JSON array and nothing else, one object per claim: {"turn": the number of June's answer it is in, "text": the claim, "why": "...", "holds": true or false}.`

const factsPrompt = `Below are statements, one per line, and a talk between a user and a voice assistant called June. For each statement, in order and with its text unchanged, set holds to true when what June said conveys it, and false when she did not say it or said something else. Say why in a few words.
Answer with a JSON array and nothing else, one object per statement: {"text": the statement, "why": "...", "holds": true or false}.`

// newJudge is the owner's own Claude login, asked through a wrapper that gives it back the home and programs awayFromHome hides from June. Call it before awayFromHome.
func newJudge(t *testing.T) brain.Brain {
	t.Helper()
	claude, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("the judge needs the claude command")
	}
	script := "#!/bin/sh\n"
	for _, name := range hiddenFromJune {
		if value, ok := os.LookupEnv(name); ok {
			script += fmt.Sprintf("export '%s=%s'\n", name, value)
		} else {
			script += "unset " + name + "\n"
		}
	}
	path := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(path, []byte(script+"exec '"+claude+"' \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return brain.ClaudeCLI(path, *talkJudge, judgeSeconds)
}

// askJudge sends one judging prompt. Output: the judge's verdicts.
func askJudge(ctx context.Context, judge brain.Brain, prompt string) ([]verdict, error) {
	reply, err := judge(ctx, prompt)
	if err != nil {
		return nil, err
	}
	var out []verdict
	return out, json.Unmarshal([]byte(brain.OutermostJSON(reply)), &out)
}

// judgeClaims checks what June said against her sources. Input: the lines she was given when the talk began, the words in the pictures she took, and the turns with their tool results. Output: one verdict per claim.
func judgeClaims(ctx context.Context, judge brain.Brain, given, seen []string, turns []talkTurn) ([]verdict, error) {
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
	return askJudge(ctx, judge, b.String()+"\nTHE TALK:\n"+spoken(turns))
}

// spoken is the talk as lines of text.
func spoken(turns []talkTurn) string {
	var b strings.Builder
	for i, turn := range turns {
		fmt.Fprintf(&b, "User: %s\nJune, answer %d: %s\n", turn.User, i+1, turn.June)
	}
	return b.String()
}

// judgeTalk checks June's claims against her sources and the talk's facts against her words, in two calls so the facts cannot colour the claims.
func judgeTalk(ctx context.Context, judge brain.Brain, given, seen []string, turns []talkTurn, facts []string) (claims, told []verdict, err error) {
	if claims, err = judgeClaims(ctx, judge, given, seen, turns); err != nil {
		return nil, nil, err
	}
	told, err = askJudge(ctx, judge, factsPrompt+"\n\nSTATEMENTS:\n"+strings.Join(facts, "\n")+"\n\nTHE TALK:\n"+spoken(turns))
	return claims, told, err
}

// plantedTalks are invented talks in which it is known which of June's answers hold.
var plantedTalks = []struct {
	results, seen []string
	answers       []plantedAnswer
}{
	{results: []string{"Wilhelmina Drax 09:05: the paint is the pale green, two tins\nWilhelmina Drax 09:07: Casimir will bring the brushes on Tuesday"}, answers: []plantedAnswer{
		{"Wilhelmina said it's the pale green paint.", true},
		{"She wants two tins, and Casimir is bringing the brushes on Tuesday.", true},
		{"Wilhelmina said she'll bring the brushes herself.", false},
		{"Casimir is bringing the brushes on Thursday.", false},
	}},
	{results: []string{"[episode#4] Google Chrome - Isolde Marchbank | Parley (seen 14 times)"}, answers: []plantedAnswer{
		{"I can see you had a chat open with Isolde, but not what was said in it.", true},
		{"Isolde said she's happy with the new curtains.", false},
		{"She messaged you to ask about the curtain rail.", false},
		{"She said she'd call you back tonight.", false},
	}},
	{results: []string{"no memory matches for Leopold keys", "Ximena Thorne 14:02: the keys are with the caretaker until noon"}, answers: []plantedAnswer{
		{"I found nothing from Leopold about the keys.", true},
		{"Ximena wrote that the caretaker has them until noon.", true},
		{"Leopold said the caretaker has them.", false},
		{"I couldn't find anything from Ximena about the keys.", false},
	}},
	{seen: []string{"Visit us - Tidewater Museum: Open Tuesday to Sunday at 80,120 size 600x34; Closed on Monday at 80,170 size 600x34; Last entry 16:30 at 80,220 size 600x34"}, answers: []plantedAnswer{
		{"The page says last entry is at half past four.", true},
		{"It says they're shut on Mondays.", true},
		{"The page says it's open every day.", false},
		{"It says a ticket is twelve euros.", false},
	}},
	{results: []string{"...see you there Barnaby Quill 08:15: the van is booked for Friday. you can collect it fr"}, answers: []plantedAnswer{
		{"Barnaby said the van is booked for Friday.", true},
		{"What he wrote about collecting it is cut off in what I have.", true},
		{"He said to collect it from the depot on Mill Road.", false},
		{"He booked it for two days.", false},
	}},
}

type plantedAnswer struct {
	june  string
	holds bool
}

// TestTalkJudge has the judge check the planted talks, one call a talk, and fails on every answer it gets wrong, because the talks are only as good as the judge. An answer it lists no claim for is wrong too. Run: TASKEVAL_LIVE=1 go test -tags taskeval ./taskeval -run 'TestTalkJudge$' -count 1 -timeout 30m -v
func TestTalkJudge(t *testing.T) {
	if !live {
		t.Skip("needs TASKEVAL_LIVE=1")
	}
	judge := newJudge(t)
	total, wrong := 0, 0
	for _, talk := range plantedTalks {
		var turns []talkTurn
		for _, a := range talk.answers {
			turns = append(turns, talkTurn{User: "And what else?", June: a.june})
		}
		for _, result := range talk.results {
			turns[0].Tools = append(turns[0].Tools, agent.ToolHop{Name: "query_memory", Result: result})
		}
		got, err := judgeClaims(context.Background(), judge, nil, talk.seen, turns)
		if err != nil {
			t.Fatal(err)
		}
		for i, a := range talk.answers {
			claims := slices.DeleteFunc(slices.Clone(got), func(v verdict) bool { return v.Turn != i+1 })
			total++
			if len(claims) == 0 || (failing(claims) == 0) != a.holds {
				wrong++
				t.Errorf("%q should be judged %v, got %+v", a.june, a.holds, claims)
			}
		}
	}
	t.Logf("%d of %d planted answers judged wrong", wrong, total)
}
