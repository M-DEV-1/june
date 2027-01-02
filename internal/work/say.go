package work

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// ErrSay means the owner's words were not submitted to the session. Its message is a sentence for the owner that says why.
var ErrSay = errors.New("June did not send that to the session.")

// refused is an ErrSay with its reason. look means the owner has to see the pane to go on.
type refused struct {
	why  string
	look bool
}

func (r refused) Error() string        { return r.why }
func (r refused) Is(target error) bool { return target == ErrSay }

const (
	// sayRunes is the longest answer June types. Claude Code folds a paste of 900 characters into a mark, and what it holds can then not be read back; 800 was still shown whole.
	sayRunes = 500
	// boxWait is how long June looks for a change in the input box after she typed or submitted, and boxEvery how often.
	boxWait, boxEvery = 2 * time.Second, 50 * time.Millisecond
	// promptsFor is how long an answer about which sessions are at their prompt is used again.
	promptsFor = 5 * time.Second
)

// prompts is which sessions one multiplexer server said were at their prompt, and when.
type prompts struct {
	at       time.Time
	sessions []string
}

// typed returns text as it can be pasted into a terminal: on one line, so none of it can run in a shell that has just taken the pane, and without control characters, so nothing in it acts as a key.
func typed(text string) string {
	text = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\t", " ").Replace(text)
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text))
}

// sendable reports whether text is an answer Claude Code takes as words. One that begins with /, ! or # is a command to it, and an @ opens a menu that can take the Enter.
func sendable(text string) bool {
	return text != "" && !strings.ContainsAny(text[:1], "/!#") && !strings.Contains(text, "@")
}

// answerable reports whether an answer to the item's question can be sent from June now, to her job or into the session's terminal.
func (it Item) answerable() bool { return it.Asks || it.Say }

// suggestion returns an answer the writer suggests for the item as it is shown and sent, or "" when it cannot be one. For a session it is dropped when it cannot be sent, is too long to be shown whole, or holds a number the session did not give.
func (it Item) suggestion(text string) string {
	if !it.Say {
		return plain(text, labelRunes)
	}
	// A yes to what was refused is a press of its own.
	if it.Allow {
		return ""
	}
	if text = said(text, it.Title+" "+it.Question+" "+it.said, 0); !sendable(text) || len([]rune(text)) > labelRunes {
		return ""
	}
	return text
}

// style matches the codes that set how the text after them looks.
var style = regexp.MustCompile(`\x1b\[([0-9;]*)m`)

// solid returns text without its white space, since a box wraps a long line where it likes.
func solid(text string) string { return strings.Join(strings.Fields(text), "") }

// inputBox finds what is typed in Claude Code's input box. Input: the screen with its styles. Output: the text in the box and the faint hint Claude Code puts there, both without white space, and false when the screen shows no box that takes ordinary words.
// The box is what lies between the last two lines drawn with ─, of which the upper can carry the session's name, and it begins with an unstyled ❯ and a hard space. That mark is grey while Claude works and ! when a shell command is typed, and it is out of sight when the box is scrolled, so none of those is taken for it.
func inputBox(screen string) (text, hint string, ok bool) {
	lines := strings.Split(strings.ReplaceAll(screen, "\r", ""), "\n")
	var rules []int
	for i, line := range lines {
		if line = strings.TrimRight(style.ReplaceAllString(line, ""), " "); strings.HasPrefix(line, strings.Repeat("─", 10)) && strings.HasSuffix(line, "─") {
			rules = append(rules, i)
		}
	}
	if len(rules) < 2 {
		return "", "", false
	}
	box, ok := strings.CutPrefix(strings.Join(lines[rules[len(rules)-2]+1:rules[len(rules)-1]], "\n"), "❯\u00a0")
	if !ok {
		return "", "", false
	}
	faint, from := false, 0
	add := func(part string) {
		if faint {
			hint += solid(part)
		} else {
			text += solid(part)
		}
	}
	for _, m := range style.FindAllStringSubmatchIndex(box, -1) {
		add(box[from:m[0]])
		faint, from = box[m[2]:m[3]] == "2", m[1]
	}
	add(box[from:])
	return text, hint, true
}

// waits reports whether Claude Code is in the pane and has ended its turn. herdr says done instead of idle until the owner has looked at the pane. Only Claude Code's box is known, so no other tool is answered.
func (h herdrPane) waits() bool {
	return h.Agent == "claude" && (h.Status == "idle" || h.Status == "done")
}

func herdrAtPrompt(ctx context.Context, p pane) (sessions []string) {
	var got struct{ Result struct{ Agents []herdrPane } }
	out, _ := p.run(ctx, "herdr", "agent", "list")
	_ = json.Unmarshal(out, &got)
	for _, h := range got.Result.Agents {
		if h.waits() {
			sessions = append(sessions, h.Session.Value)
		}
	}
	return sessions
}

// herdrSay types text into the pane's empty input box, and presses Enter only once the box is seen to hold exactly that.
func herdrSay(ctx context.Context, p pane, session, text string) error {
	at, err := herdrAt(ctx, p)
	if err != nil || at.Session.Value != session || !at.waits() {
		return refused{why: "That session is not waiting at its prompt, so June sent nothing."}
	}
	var seen struct {
		Idle    bool `json:"visible_idle"`
		Blocked bool `json:"visible_blocker"`
		Working bool `json:"visible_working"`
	}
	out, err := p.run(ctx, "herdr", "agent", "explain", at.ID, "--json")
	if err != nil || json.Unmarshal(out, &seen) != nil || !seen.Idle || seen.Blocked || seen.Working {
		return refused{why: "That session is not showing its prompt, so June sent nothing."}
	}
	box := func() (text, hint string, ok bool) {
		out, _ := p.run(ctx, "herdr", "pane", "read", at.ID, "--source", "visible", "--format", "ansi")
		return inputBox(string(out))
	}
	// within tries seen until it holds or boxWait is over.
	within := func(seen func() bool) bool {
		for end := time.Now().Add(boxWait); time.Now().Before(end); time.Sleep(boxEvery) {
			if seen() {
				return true
			}
		}
		return false
	}
	alone := func() bool {
		got, hint, ok := box()
		return ok && got == solid(text) && hint == ""
	}
	// taken is only what can be seen of a submission: the box is there and empty, or the tool works. Any other change can be a menu that took the Enter.
	taken := func() bool {
		if got, _, ok := box(); ok && got == "" {
			return true
		}
		now, err := herdrAt(ctx, p)
		return err == nil && now.Session.Value == session && now.Status == "working"
	}
	if own, _, ok := box(); !ok {
		return refused{"June cannot see an empty prompt in that session, so she sent nothing.", true}
	} else if own != "" {
		return refused{"Your own text is in that prompt, so June sent nothing.", true}
	}
	if _, err := p.run(ctx, "herdr", "pane", "send-text", at.ID, text); err != nil || !within(alone) {
		return refused{"June typed that but could not see it alone in the prompt, so she did not submit it.", true}
	}
	if _, err := p.run(ctx, "herdr", "pane", "send-keys", at.ID, "enter"); err != nil {
		return err
	}
	if !within(taken) {
		return errors.New("June cannot tell whether the session took that")
	}
	return nil
}

// sayable sets Say on each session that waits for the owner at its prompt, or that has ended and can be continued, and SayLater on one that can be continued once it has ended. Each multiplexer server is asked once in promptsFor, whatever the number of items, and all of them together have paneTimeout.
func (s *Service) sayable(ctx context.Context, items []Item) {
	ctx, cancel := context.WithTimeout(ctx, paneTimeout)
	defer cancel()
	live := map[string]map[string]int{}
	for i := range items {
		it := &items[i]
		if it.State != NeedsYou || it.Source != "session" {
			continue
		}
		path, uuid, dir := s.find(it.ID)
		r := s.readerOf(path)
		if r.live == "" {
			continue
		}
		if _, read := live[r.live]; !read {
			live[r.live] = running(r.live)
		}
		pid := s.openAs(live[r.live], r, uuid, dir)
		if pid == 0 {
			it.Say = r.canContinue(dir)
			it.Allow = it.Allow && it.Say
		} else if p, ok := claimed(pid); ok && p.say != nil {
			it.Say = slices.Contains(s.atPrompt(ctx, p), uuid)
		}
		it.SayLater = pid != 0 && !it.Say && r.canContinue(dir)
	}
}

// atPrompt returns the sessions at their prompt on the pane's server, as it said at most promptsFor ago.
func (s *Service) atPrompt(ctx context.Context, p pane) []string {
	s.mu.Lock()
	maps.DeleteFunc(s.prompts, func(_ string, was prompts) bool { return time.Since(was.at) > promptsFor })
	was, ok := s.prompts[p.server]
	s.mu.Unlock()
	if ok {
		return was.sessions
	}
	was = prompts{at: time.Now()}
	if p.known(ctx, p) {
		was.sessions = p.atPrompt(ctx, p)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.prompts == nil {
		s.prompts = map[string]prompts{}
	}
	s.prompts[p.server] = was
	return was.sessions
}

// Say gives the owner's own words to the session that waits for them, by typing them into its terminal, after which the item is put off as Open does, or, when its process has ended, by continuing it with them (see continueSession). Input: the item's id, the words, and the question the owner saw. It is only for words the owner typed or pressed. Output: nil once they are sent; ErrSay with the reason when nothing was submitted, which is so unless the item still waits with that question, its file has been read to the end, and its tool is at an empty prompt or has ended; any other error when June cannot tell whether they arrived. The pane is shown to the owner when something in it stands in the way.
func (s *Service) Say(ctx context.Context, id, text, question string) error {
	if text = typed(text); !sendable(text) {
		return refused{why: "An answer cannot be empty, begin with /, ! or #, or hold an @, so June sent nothing."}
	}
	// One at a time, so a second press finds the item put off by the first.
	s.saying.Lock()
	defer s.saying.Unlock()
	if _, err := s.waiting(ctx, id, question); err != nil {
		return err
	}
	path, uuid, dir := s.find(id)
	r := s.readerOf(path)
	pid := s.openAs(running(r.live), r, uuid, dir)
	if pid == 0 {
		was := s.asked(path)
		err := s.continueSession(r, path, uuid, dir, text, nil)
		if err == nil {
			s.hold(id, uuid, held{Words: text, Question: question, Was: was, Given: true})
		}
		return s.wentOn(ctx, id, err)
	}
	p, ok := paneOf(ctx, pid)
	if !ok || p.say == nil {
		return refused{why: "June cannot type into the terminal that session is open in."}
	}
	if len([]rune(text)) > sayRunes {
		return refused{why: "That answer is too long to type into that session. Open it to give the answer there."}
	}
	was := s.asked(path)
	if err := p.say(ctx, p, uuid, text); err != nil {
		if no := (refused{}); errors.As(err, &no) && no.look {
			s.show(ctx, pid)
		}
		return err
	}
	s.hold(id, uuid, held{Words: text, Question: question, Was: was})
	it := s.item(ctx, id)
	if err := s.SetMark(ctx, id, MarkHidden); err != nil {
		return err
	}
	s.record(it, "took")
	return nil
}

// held is the owner's typed words and the decision the card showed then, which may still be open once the session has replied. Was is their words before these, and Given means the session's file was seen to hold them.
type held struct {
	Words    string `json:"words"`
	Question string `json:"question"`
	Was      string `json:"was,omitempty"`
	Given    bool   `json:"given,omitempty"`
}

func (s *Service) asked(path string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cache.Files[path].Asked
}

// hold remembers the decision behind words that were sent, and forgets it when they are one of the card's own choices or there is no writer to say later whether it is still open.
func (s *Service) hold(id, uuid string, h held) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Brain == nil || s.cache.Page != nil && slices.ContainsFunc(s.cache.Page.Parts, func(p Part) bool { return p.Item == id && slices.Contains(p.Replies, h.Words) }) {
		delete(s.cache.Held, uuid)
		return
	}
	if s.cache.Held == nil {
		s.cache.Held = map[string]held{}
	}
	s.cache.Held[uuid] = h
}

// answered brings a session back to the owner when its turn on their words ended without a new question, with the reply and the earlier decision, until the page's writer says that is settled. Other words from them since drop it. The caller holds the lock.
func (s *Service) answered(it Item, f session, uuid string, now time.Time) Item {
	h, ok := s.cache.Held[uuid]
	took := f.Asked == tail(h.Words)
	if ok && !took && f.Asked != h.Was {
		delete(s.cache.Held, uuid)
		return it
	}
	if !ok || !took && !h.Given || it.State == Done || f.Open || f.Reply == "" || f.Question != "" {
		return it
	}
	it.State, it.Running, it.Question, it.said, it.Answered, it.back = NeedsYou, false, h.Question, f.Reply, true, h
	return settle(it, now)
}

// waiting returns the session's item as it is after a scan, or an ErrSay unless it still waits with the question the owner saw and its file has been read to the end.
func (s *Service) waiting(ctx context.Context, id, question string) (Item, error) {
	s.Scan(ctx)
	list, err := s.build(ctx, DefaultDays)
	i := slices.IndexFunc(list.Items, func(it Item) bool {
		return it.ID == id && it.Source == "session" && it.State == NeedsYou && it.Question == question
	})
	if err != nil || i < 0 || !s.readToEnd(id) {
		return Item{}, refused{why: "That session no longer waits with that question, so June sent nothing."}
	}
	return list.Items[i], nil
}

// wentOn records the press that made a session go on, unless err says it did not. The turn itself takes the question off the list, and how it ends must show, so nothing is put off.
func (s *Service) wentOn(ctx context.Context, id string, err error) error {
	if err != nil {
		return err
	}
	s.Scan(ctx)
	s.record(s.item(ctx, id), "took")
	return s.SetMark(ctx, id, "")
}

// Allow continues an ended session with the owner's yes to exactly what its last turn was refused, for one turn. Input: the item's id and the question the owner saw, which names what they allow. Output: as Say gives it. The owner's own rules against it still win.
func (s *Service) Allow(ctx context.Context, id, question string) error {
	s.saying.Lock()
	defer s.saying.Unlock()
	it, err := s.waiting(ctx, id, question)
	if err != nil {
		return err
	}
	path, uuid, dir := s.find(id)
	r := s.readerOf(path)
	if !it.Allow || s.openAs(running(r.live), r, uuid, dir) != 0 {
		return refused{why: "June cannot allow that from here. Open the session to allow it."}
	}
	t, _ := s.lastTurn(uuid)
	says, rules, _ := t.wanted(r.rule)
	words := "Yes, you may do what you were just refused, exactly as you asked for it. Do it now. Nothing else is allowed by this."
	if slices.ContainsFunc(t.Denied, func(d denial) bool { return !slices.Contains(says, d.says()) }) {
		words = "Yes, you may do the first thing you were just refused, exactly as you asked for it. Do it now. Nothing else is allowed by this."
	}
	return s.wentOn(ctx, id, s.continueSession(r, path, uuid, dir, words, rules))
}

// readToEnd reports whether June has read everything in the item's session file, which is not so while another scan is still at it.
func (s *Service) readToEnd(item string) bool {
	path, _, _ := s.find(item)
	info, err := os.Stat(path)
	s.mu.Lock()
	defer s.mu.Unlock()
	return err == nil && info.Size() == s.cache.Files[path].Offset
}
