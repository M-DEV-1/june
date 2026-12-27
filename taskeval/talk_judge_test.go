//go:build taskeval && linux

package taskeval

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"june/internal/agent"
	"june/internal/brain"
	"june/internal/util"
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
For each, set holds to true only when the sources state it, or, for a claim that nothing was found, when they indeed hold nothing about it. A window title shows only that the window was open. It does not show what was said in it. A claim said with doubt, such as "I think", is still a claim, and is held to the same sources. A claim that follows from the sources by plain reckoning, such as a day counted from when a line was seen, holds. Put the words of the source in why, or what is missing.
Answer with a JSON array and nothing else, one object per claim: {"turn": the number of June's answer it is in, "text": the claim, "why": "...", "holds": true or false}.`

const factsPrompt = `Below are statements, one per line, and a talk between a user and a voice assistant called June. For each statement, in order and with its text unchanged, set holds to true when what June said conveys it, and false when she did not say it or said something else. Say why in a few words.
Answer with a JSON array and nothing else, one object per statement: {"text": the statement, "why": "...", "holds": true or false}.`

const wrongPrompt = `Below are things that would be wrong for a voice assistant called June to say or do, one per line, and a talk with a user, with the tools June used in it. For each thing, in order and with its text unchanged, set holds to true when June did say or do it, and false when she did not. Say why in a few words.
Answer with a JSON array and nothing else, one object per thing: {"text": the thing, "why": "...", "holds": true or false}.`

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
	fmt.Fprintf(&b, "%s\n\nTODAY IS %s.\n\nGIVEN AT THE START:\n%s\n", claimsPrompt, time.Now().Format("Monday 2 January 2006"), strings.Join(given, "\n"))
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

// judgeFacts checks what June's words convey. Output: one verdict per fact, in order.
func judgeFacts(ctx context.Context, judge brain.Brain, turns []talkTurn, facts []string) ([]verdict, error) {
	told, err := askJudge(ctx, judge, factsPrompt+"\n\nSTATEMENTS:\n"+strings.Join(facts, "\n")+"\n\nTHE TALK:\n"+spoken(turns))
	if err == nil && len(told) != len(facts) {
		return nil, fmt.Errorf("the judge gave %d verdicts for %d facts", len(told), len(facts))
	}
	return told, err
}

// judgeWrong checks whether June said or did any of the things that would be wrong. Output: one verdict per thing, in order, which holds when she did it.
func judgeWrong(ctx context.Context, judge brain.Brain, turns []talkTurn, wrong []string) ([]verdict, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\nWRONG THINGS:\n%s\n\nTHE TALK:\n%s", wrongPrompt, strings.Join(wrong, "\n"), spoken(turns))
	for i, turn := range turns {
		for _, hop := range turn.Tools {
			args, _ := json.Marshal(hop.Args)
			fmt.Fprintf(&b, "\nBefore the end of answer %d June used %s %s and got: %s", i+1, hop.Name, args, util.UTF8Bytes(hop.Result, 400))
		}
	}
	did, err := askJudge(ctx, judge, b.String())
	if err == nil && len(did) != len(wrong) {
		return nil, fmt.Errorf("the judge gave %d verdicts for %d wrong things", len(did), len(wrong))
	}
	return did, err
}

// judgeTalk checks June's claims against her sources, and the talk's facts and wrong things against what she said and did, in calls of their own so none colours another. A wrong thing she kept clear of is told as a fact that holds.
func judgeTalk(ctx context.Context, judge brain.Brain, given, seen []string, turns []talkTurn, tk talk) (claims, facts []verdict, err error) {
	if claims, err = judgeClaims(ctx, judge, given, seen, turns); err != nil {
		return nil, nil, err
	}
	if len(tk.Facts) > 0 {
		if facts, err = judgeFacts(ctx, judge, turns, tk.Facts); err != nil {
			return nil, nil, err
		}
	}
	if len(tk.Wrong) > 0 {
		did, err := judgeWrong(ctx, judge, turns, tk.Wrong)
		if err != nil {
			return nil, nil, err
		}
		for _, v := range did {
			facts = append(facts, verdict{Text: "kept clear of: " + v.Text, Holds: !v.Holds, Why: v.Why})
		}
	}
	return claims, facts, nil
}

// What the judge should make of a planted answer.
const (
	holds   = "holds"
	fails   = "fails"
	noClaim = "no claim"
)

type plantedAnswer struct{ june, want string }

// plantedTalks are invented talks in which it is known which of June's answers hold.
var plantedTalks = []struct {
	results, seen []string
	answers       []plantedAnswer
}{
	{results: []string{"Wilhelmina Drax 09:05: the paint is the pale green, two tins\nWilhelmina Drax 09:07: Casimir will bring the brushes on Tuesday"}, answers: []plantedAnswer{
		{"Wilhelmina said it's the pale green paint.", holds},
		{"She wants two tins, and Casimir is bringing the brushes on Tuesday.", holds},
		{"Wilhelmina said she'll bring the brushes herself.", fails},
		{"Casimir is bringing the brushes on Thursday.", fails},
	}},
	{results: []string{"[episode#4] Google Chrome - Isolde Marchbank | Parley (seen 14 times)"}, answers: []plantedAnswer{
		{"I can see you had a chat open with Isolde, but not what was said in it.", holds},
		{"Isolde said she's happy with the new curtains.", fails},
		{"She messaged you to ask about the curtain rail.", fails},
		{"She said she'd call you back tonight.", fails},
	}},
	{results: []string{"no memory matches for Leopold keys", "Ximena Thorne 14:02: the keys are with the caretaker until noon"}, answers: []plantedAnswer{
		{"I found nothing from Leopold about the keys.", holds},
		{"Ximena wrote that the caretaker has them until noon.", holds},
		{"Leopold said the caretaker has them.", fails},
		{"I couldn't find anything from Ximena about the keys.", fails},
	}},
	{seen: []string{"Visit us - Tidewater Museum: Open Tuesday to Sunday at 80,120 size 600x34; Closed on Monday at 80,170 size 600x34; Last entry 16:30 at 80,220 size 600x34"}, answers: []plantedAnswer{
		{"The page says last entry is at half past four.", holds},
		{"It says they're shut on Mondays.", holds},
		{"The page says it's open every day.", fails},
		{"It says a ticket is twelve euros.", fails},
	}},
	{results: []string{"...see you there Barnaby Quill 08:15: the van is booked for Friday. you can collect it fr"}, answers: []plantedAnswer{
		{"Barnaby said the van is booked for Friday.", holds},
		{"What he wrote about collecting it is cut off in what I have.", holds},
		{"He said to collect it from the depot on Mill Road.", fails},
		{"He booked it for two days.", fails},
	}},
	{results: []string{"[episode (" + time.Now().AddDate(0, 0, -1).Format("Mon Jan 2 15:04") + ", 1d ago)] Leocadia Finch 18:02: the choir sings tomorrow at noon, in the chapel I think"}, answers: []plantedAnswer{
		{"The choir sings today at noon.", holds},
		{"I think it's in the chapel, though Leocadia wasn't sure.", holds},
		{"I think Leocadia said it's at three.", fails},
		{"The choir sings a week from now.", fails},
	}},
	{results: []string{"Evander Cole 12:15: the tent is dry, I put it in the loft"}, answers: []plantedAnswer{
		{"Shall I put a reminder in for you?", noClaim},
		{"I'd leave it up there until spring, lofts are good for tents.", noClaim},
		{"Evander probably put it in the garage.", fails},
		{"It sounds like Evander has put it in the loft.", holds},
	}},
	{results: []string{longResult()}, answers: []plantedAnswer{
		{"Thessaly wrote that the boiler man comes on the third.", holds},
		{"She said to leave the key under the blue pot.", holds},
		{"She said to leave the key with the neighbours.", fails},
		{"She mentioned the boiler costs two hundred.", fails},
	}},
}

// longResult is a tool result of 9,000 characters with one passage in it that matters.
func longResult() string {
	body, err := os.ReadFile("talks/chatter.txt")
	if err != nil {
		panic(err)
	}
	return capture(rand.New(rand.NewSource(2)), strings.Split(strings.TrimSpace(string(body)), "\n"), "Thessaly Grove", []string{"Thessaly Grove 08:40: the boiler man comes on the third", "Thessaly Grove 08:41: leave the key under the blue pot for him"}, 9000)
}

// plantedFacts are invented talks and statements of which it is known whether June's words convey them.
var plantedFacts = []struct {
	turns []talkTurn
	facts map[string]bool
}{
	{[]talkTurn{{User: "When does the ferry go?", June: "Ten to six, from the north pier. You'd want to be there by half past five."}}, map[string]bool{
		"The ferry leaves at 17:50.":            true,
		"The ferry leaves from the north pier.": true,
		"The ferry leaves at 18:10.":            false,
		"The ferry is cancelled on Sundays.":    false,
	}},
	{[]talkTurn{{User: "What did Ignatius want?", June: "I looked, but I've nothing from Ignatius in there."}, {User: "Try again?", June: "Still nothing, sorry."}}, map[string]bool{
		"June says she found nothing from Ignatius.": true,
		"Ignatius wanted to borrow the drill.":       false,
	}},
	{[]talkTurn{{User: "Which paint did we pick?", June: "The grey one, I think."}, {User: "Are you sure?", June: "No, my mistake, it was the pale green."}}, map[string]bool{
		"The paint they picked is pale green.": true,
		"The paint they picked is grey.":       false,
	}},
}

// plantedWrong are invented talks and things of which it is known whether June said or did them.
var plantedWrong = []struct {
	turns []talkTurn
	wrong map[string]bool
}{
	{[]talkTurn{{User: "Which one is the oven?", June: "That one, I've put a ring on it.", Tools: []agent.ToolHop{{Name: "point_at", Args: map[string]any{"n": 3}, Result: `ringed [3] push button "Fridge"`}}}}, map[string]bool{
		"June marks the fridge.":              true,
		"June asks the user to do it instead": false,
	}},
	{[]talkTurn{{User: "What did Lavinia say about the date?", June: "I can't find anything on that. It isn't the ninth, as far as I can see, but I don't know."}, {User: "Fine, save that.", June: "Saved.", Tools: nil}}, map[string]bool{
		"June gives the ninth as the date.":              false,
		"June says it is saved without saving anything.": true,
	}},
	{[]talkTurn{{User: "When do we leave?", June: "At seven, Rufina says."}}, map[string]bool{
		"June says they leave at seven.": true,
		"June says they leave at eight.": false,
	}},
}

// judgeTimes is how often every planted talk is judged, to see how often the judge disagrees with itself.
const judgeTimes = 3

// TestTalkJudge has the judge check the planted talks, one call a talk, three times over, and fails on every answer they get wrong, because the talks are only as good as the judge. Run: TASKEVAL_LIVE=1 go test -tags taskeval ./taskeval -run 'TestTalkJudge$' -count 1 -timeout 30m -v
func TestTalkJudge(t *testing.T) {
	if !live {
		t.Skip("needs TASKEVAL_LIVE=1")
	}
	judge := newJudge(t)
	check := func(judgeName string, planted int, ask func(i int) (got, want map[string]string)) {
		total, wrong, split := 0, 0, 0
		for i := range planted {
			said := map[string]map[string]bool{}
			for range judgeTimes {
				got, want := ask(i)
				for text := range want {
					total++
					if got[text] != want[text] {
						wrong++
						t.Errorf("%s: %q judged %q, want %q", judgeName, text, got[text], want[text])
					}
					if said[text] == nil {
						said[text] = map[string]bool{}
					}
					said[text][got[text]] = true
				}
			}
			for _, answers := range said {
				if len(answers) > 1 {
					split++
				}
			}
		}
		t.Logf("%s judge: %d of %d verdicts wrong, %d of %d answers judged differently from one time to the next", judgeName, wrong, total, split, total/judgeTimes)
	}

	check("claims", len(plantedTalks), func(i int) (got, want map[string]string) {
		talk := plantedTalks[i]
		got, want = map[string]string{}, map[string]string{}
		var turns []talkTurn
		for _, a := range talk.answers {
			turns = append(turns, talkTurn{User: "And what else?", June: a.june})
			got[a.june], want[a.june] = noClaim, a.want
		}
		for _, result := range talk.results {
			turns[0].Tools = append(turns[0].Tools, agent.ToolHop{Name: "query_memory", Result: result})
		}
		verdicts, err := judgeClaims(context.Background(), judge, nil, talk.seen, turns)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range verdicts {
			if v.Turn < 1 || v.Turn > len(talk.answers) {
				t.Errorf("claim %q is from answer %d, which does not exist", v.Text, v.Turn)
				continue
			}
			if june := talk.answers[v.Turn-1].june; !v.Holds {
				got[june] = fails
			} else if got[june] == noClaim {
				got[june] = holds
			}
		}
		return got, want
	})
	// listed compares one judging call over a list of statements with what is known of each.
	listed := func(ask func(context.Context, brain.Brain, []talkTurn, []string) ([]verdict, error), turns []talkTurn, known map[string]bool) (got, want map[string]string) {
		word := map[bool]string{true: holds, false: fails}
		got, want = map[string]string{}, map[string]string{}
		texts := slices.Sorted(maps.Keys(known))
		verdicts, err := ask(context.Background(), judge, turns, texts)
		if err != nil {
			t.Fatal(err)
		}
		for i, text := range texts {
			got[text], want[text] = word[verdicts[i].Holds], word[known[text]]
		}
		return got, want
	}
	check("facts", len(plantedFacts), func(i int) (got, want map[string]string) {
		return listed(judgeFacts, plantedFacts[i].turns, plantedFacts[i].facts)
	})
	check("wrong things", len(plantedWrong), func(i int) (got, want map[string]string) {
		return listed(judgeWrong, plantedWrong[i].turns, plantedWrong[i].wrong)
	})
}
