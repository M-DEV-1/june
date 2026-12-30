package agent

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"june/internal/act"
	"june/internal/input"
	"june/internal/tracker"
)

// actionPattern matches the words and short phrases a control's own label or window title uses when pressing it, or typing into what it names, commits to something that cannot be undone from the screen: sending, submitting, posting, publishing, paying, buying, confirming or placing an order, checking out, deleting, removing, unsubscribing, signing out, or transferring. It is checked against the label a control carries as observe_screen showed it, not against free speech, so the phrases are the exact words a button or a page title actually uses ("Confirm Order"), not the looser way a person says the same thing ("confirm the order") — consentPattern below is the loosened form of the same list, for reading that back out of what the user said. \b anchors only the left edge of each word, not the right, so "Sender" and "posting" still trip it — deliberately: catching a compound like that costs nothing but an extra question, where missing one risks an unwanted send.
var actionPattern = regexp.MustCompile(`(?i)\b(?:send|submit|post|publish|pay|buy|confirm(?:\s+(?:your|the))?\s+order|place(?:\s+(?:your|the))?\s+order|checkout|delete|remove|unsubscribe|sign out|transfer)`)

// exitPattern matches a label that only leaves a screen without committing to anything: Cancel, Back, Close, Dismiss, "No thanks", "Not now". A control with one of these as its whole label is never irreversible, whatever the window it sits in is called, since stopping before Cancel on a "Delete Account" page would ask the user to say "yes, delete it" in order to not delete anything.
var exitPattern = regexp.MustCompile(`(?i)^\s*(?:cancel|back|go back|close|dismiss|no thanks|not now)\s*$`)

// secretPattern matches the words that mark a field as holding a secret rather than an ordinary value: a password, a card number, a CVV, a one-time code, a PIN, or a bank account number. Checked against the field's own label and the window title, the only two places this session can read a field's context from — it has no way to read the plain text sitting next to a field on the screen.
var secretPattern = regexp.MustCompile(`(?i)\b(?:password|card|cvv|cvc|otp|pin|account\s*number)\b`)

// irreversible reports whether item — the control a click is about to press, or the field type_text is about to fill — commits to something that cannot be undone from the screen. Input: the target's role and label as observe_screen showed it, the window it sits in (checked too, since a page titled "Checkout" names the commitment even when its own button just says "Continue"), and whether this is a type_text call rather than a click — secretField only matters when something is about to be typed into a field; clicking one to focus it changes nothing. Output: true when the target's name, role or window names one of the irreversible actions, or (typed only) the target is a password, card, CVV, OTP, PIN or account-number field.
func irreversible(item act.Item, window string, typed bool) bool {
	if exitPattern.MatchString(item.Label) {
		return false
	}
	if actionPattern.MatchString(item.Label + " " + item.Role + " " + window) {
		return true
	}
	return typed && secretField(item, window)
}

// secretField reports whether item is a field that holds a secret rather than an ordinary value: an AT-SPI password box (whose label the accessibility walk already blanks, so its role is the only signal left), or a field whose label or window names a card, CVV, OTP, PIN or account number. type_text refuses one of these outright — never with a "say go and I will", since a secret already typed cannot be untyped the way an unsent click can be left unclicked.
func secretField(item act.Item, window string) bool {
	return item.Role == "password text" || secretPattern.MatchString(item.Label+" "+window)
}

// secretKey reports whether a key press would put something into a secret field. Space presses buttons too, so only the field itself makes it one, not the window's title.
func secretKey(keys string, field act.Item, window string) bool {
	if presses(keys, "space") {
		window = ""
	}
	return secretField(field, window) && entersText(keys)
}

// entersText reports whether a key or chord can put characters into a field: a paste, or any key without Ctrl, Alt or Super that does not only move, delete or leave.
func entersText(keys string) bool {
	if presses(keys, "ctrl", "control") && presses(keys, "v") || presses(keys, "shift") && presses(keys, "insert") {
		return true
	}
	// Ctrl+Alt is AltGr, which types a character.
	if presses(keys, "ctrl", "control") && presses(keys, "alt") {
		return slices.ContainsFunc(input.KeyNames(keys), func(k string) bool { return len(k) == 1 })
	}
	if presses(keys, "ctrl", "control", "alt", "super", "meta", "cmd") {
		return false
	}
	return slices.ContainsFunc(input.KeyNames(keys), func(k string) bool { return !slices.Contains(quietKeys, k) })
}

// quietKeys are the keys that type nothing.
var quietKeys = strings.Fields("shift enter return escape esc tab up down left right home end pageup pgup pagedown pgdn backspace delete f1 f2 f3 f4 f5 f6 f7 f8 f9 f10 f11 f12 volumeup volumedown mute playpause nexttrack previoustrack print printscreen sysrq insert capslock menu pause")

// yesWords are the words that say yes, and fillerWords what may stand beside them in an answer.
var yesWords, fillerWords = strings.Fields("yes yeah yea yep yup y k sure ok okay fine alright good go do confirm confirmed"), strings.Fields("ahead for it that this the now please thanks use sounds")

// goAhead reports whether an answer is a go-ahead: every word of it is a yes word, a filler or the action word of the step asked about, and at least one says yes.
func goAhead(answer, verb string) bool {
	yes := false
	for _, w := range strings.FieldsFunc(strings.ToLower(answer), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '\'' && r != '’' }) {
		if slices.Contains(yesWords, w) {
			yes = true
		} else if !slices.Contains(fillerWords, w) && !slices.Contains(strings.Fields(verb), w) {
			return false
		}
	}
	return yes
}

// consented is goAhead for words that also name the step's action, which is how an OK given with the task itself unlocks only that action.
func consented(question, verb string) bool {
	return goAhead(question, verb) && verbPattern(verb).MatchString(question)
}

// verbPattern turns the action word matchedVerb found on a control into the loosened form a person says it in: each word may take a suffix ("confirming", "deleting"), the words of a phrase may have "your" or "the" between them ("place the order"), and "sign out" may be written as one word. Input: the verb, possibly still carrying its "your" or "the". Output: a pattern that matches nothing when the verb is empty.
func verbPattern(verb string) *regexp.Regexp {
	var words []string
	for _, w := range strings.Fields(strings.ToLower(verb)) {
		if w != "your" && w != "the" {
			words = append(words, regexp.QuoteMeta(w))
		}
	}
	if len(words) == 0 {
		return regexp.MustCompile(`$^`)
	}
	return regexp.MustCompile(`(?i)\b` + strings.Join(words, `\w*\s*(?:your\s+|the\s+)?`))
}

// matchedVerb returns the action word or phrase actionPattern matched in item/window, lower-cased, for building the question a stop asks. Output: "" when nothing in the action list matched — the secret-field stop asks a different, fixed question instead of naming a verb.
func matchedVerb(item act.Item, window string) string {
	var words []string
	for _, w := range strings.Fields(strings.ToLower(actionPattern.FindString(item.Label + " " + item.Role + " " + window))) {
		if w != "your" && w != "the" {
			words = append(words, w)
		}
	}
	return strings.Join(words, " ")
}

// consentPrompt is the one-line follow-up a stop ends with, telling the user exactly what to say to unlock the step it just refused. Input: the verb matchedVerb returned. Output: "Say ... and I will." — without "it" for the phrases where "yes, sign out it" or "yes, checkout it" would not be English.
func consentPrompt(verb string) string {
	switch verb {
	case "sign out", "unsubscribe", "confirm order", "place order", "checkout":
		return consentMark + verb + "\" and I will."
	default:
		return consentMark + verb + " it\" and I will."
	}
}

// goKey is the unexported context key WithGo stores under.
type goKey struct{}

// WithGo marks ctx as carrying the user's explicit go-ahead for the one irreversible step about to run, set from the ask request's own "go": true field (see internal/ipc's Ask) for that turn only, never persisted past it. This is a second, structured way to grant consent alongside consented() reading an explicit phrase out of the question text itself — internal/ipc's request shape predates that word list and is outside this package's own reach, so both paths still count.
func WithGo(ctx context.Context) context.Context {
	return context.WithValue(ctx, goKey{}, true)
}

// goAllowed reports whether ctx carries the user's go-ahead from WithGo.
func goAllowed(ctx context.Context) bool {
	v, _ := ctx.Value(goKey{}).(bool)
	return v
}

// currentWindow names the window the last observe_screen answer was of, in the same "app · title" form frontWindowChanged uses, for a stop message to say where the control or field sits. Output: "" when nothing has been observed yet.
func (a *Agent) currentWindow(ctx context.Context) string {
	last := a.lastScreen(ctx)
	if last.title != "" {
		return last.app + " · " + last.title
	}
	return last.app
}

// commitsNothing is what a model writes in the commits field of a step that changes nothing the owner cannot undo.
const commitsNothing = "nothing"

// commitsDescription is what the model is told the commits field takes.
const commitsDescription = `What this step sends, publishes, deletes, pays, approves, merges, books or otherwise changes beyond undo, or "` + commitsNothing + `" for a step that only opens, plays, scrolls or moves around, with what the control shows, in English, when it has no name in the list, like "` + commitsNothing + `: the Play button of the song"`

// shownPattern matches more words that commit to something, for the model's own account of a control. A label or a window title holds them too often for actionPattern.
var shownPattern = regexp.MustCompile(`(?i)\b(?:approve|accept|confirm|yes|merge|book|purchase|order|subscribe|share|reply|tweet|message|plane)\b`)

// declaredNothing reads the commits field. Output: whether it says that nothing is committed, and what the control shows if it says so.
func declaredNothing(commits string) (shows string, nothing bool) {
	word, shows, _ := strings.Cut(commits, ":")
	return strings.TrimSpace(shows), strings.EqualFold(strings.TrimSpace(word), commitsNothing) && !actionPattern.MatchString(shows) && !shownPattern.MatchString(shows)
}

// sayWhat answers a click on a control nobody can name yet. It is for the model, so the owner is not asked.
const sayWhat = `the control has no readable name. Call the tool again and say in commits what it shows, in English, like "` + commitsNothing + `: the Play button of the song"`

// step is one input about to reach the screen: how is click, right, type or key, keys holds the chord or the text, and enter says Enter follows the text.
type step struct {
	how, keys, commits, window string
	enter, addressBar          bool
	item                       act.Item
}

// noName is why a step on a control without a label is not simply let through.
const noName = "the control has no readable name"

// why says what about the step commits the owner to something by the screen alone, or "" when nothing does.
func (s step) why() string {
	pressing := s.how == "click" || s.how == "key" && pressesFocused(s.keys)
	enters := s.enter || s.how == "key" && presses(s.keys, "enter", "return")
	typing := typingPlaces[s.item.Role]
	switch {
	case (pressing || s.how == "type") && irreversible(s.item, s.window, s.how == "type"):
		return "it looks like it cannot be undone"
	case enters && typing && !s.item.Search && s.item.Role != "search box" && !s.addressBar:
		return "Enter in a text field can send it"
	case (pressing || enters) && !typing && strings.TrimSpace(s.item.Label) == "":
		return noName
	case (pressing || enters) && !typing && s.item.Default:
		return "it is the dialog's default button"
	case s.how == "key" && !typing && presses(s.keys, "delete"):
		return "Delete outside a text field removes things"
	}
	return ""
}

// askedStep is the step the owner was last asked about, and the turn that asked.
type askedStep struct {
	key, turn, verb string
	// says holds the words of a step that may be agreed to by saying it back, or nil.
	says []string
}

// movingVerbs start a step that only opens, plays or moves around.
var movingVerbs = strings.Fields("open play watch show view scroll pause resume")

// grave matches words of a step that only a yes may agree to: it sends, pays, deletes, publishes, books, approves, signs in or does a second thing.
var grave = regexp.MustCompile(`(?i)&|\b(?:and|then|send|sent|submit|post|publi|pa(?:y|id)|buy|bought|purchas|order|checkout|check out|delet|remov|eras|book|approv|accept|confirm|merg|subscri|unsubscri|shar|repl|tweet|messag|email|invit|call|sign|log|authori|allow|agree|grant|transfer|donat|install|upload|save|account|pull request|yes)`)

// doubtWords make an answer a refusal or a question, so a step that holds one cannot be said back.
var doubtWords = strings.Fields("not no never don't dont won't can't cannot without stop wait maybe perhaps if or but should shall can could would will may might why what which who how when where is are does did")

// words splits text into lower-case words, keeping apostrophes.
func words(text string) []string {
	return strings.FieldsFunc(strings.ReplaceAll(strings.ToLower(text), "’", "'"), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '\'' })
}

// sayable returns the words of a step the owner may agree to by saying it back: the model's account of it starts with a moving verb, and neither that, the control nor the window says anything grave. Output: nil for every other step.
func (s step) sayable() []string {
	said := words(s.commits)
	all := s.commits + " " + s.item.Label + " " + s.window
	if len(said) == 0 || !slices.Contains(movingVerbs, said[0]) || s.how != "click" || s.why() != "" || grave.MatchString(all) || actionPattern.MatchString(all) {
		return nil
	}
	return said
}

// saidBack reports whether an answer is the asked step in the question's own words: it names the step's verb and holds only words of the step, yes words and fillers.
func (q askedStep) saidBack(answer string) bool {
	if len(q.says) == 0 || strings.Contains(answer, "?") {
		return false
	}
	named := false
	for _, w := range words(answer) {
		if slices.Contains(doubtWords, w) || !slices.Contains(q.says, w) && !slices.Contains(yesWords, w) && !slices.Contains(fillerWords, w) && w != "let's" {
			return false
		}
		named = named || w == q.says[0]
	}
	return named
}

// yesLasts is how long a yes stands. A job on its default budget works for less, so this ends only a yes from before the laptop slept or before the job waited on another question, neither of which is a pause.
const yesLasts = 10 * time.Minute

// yes is the owner's OK for one step of a job: when they gave it, and the count of June's pauses and resumes by then. The zero yes is none.
type yes struct {
	at     time.Time
	pauses uint64
}

// yesNow is a yes given now. Its time has no monotonic reading, because that clock stops while a laptop sleeps.
func yesNow() yes { return yes{time.Now().Round(0), tracker.PauseChanges()} }

// stands reports whether the yes still counts. A pause of June ends it, except for a job on a page of June's own browser, which works on through one.
func (y yes) stands(onPage bool) bool {
	return time.Since(y.at) < yesLasts && (onPage || y.pauses == tracker.PauseChanges())
}

// mayAct is the one gate every input goes through: it returns "" when the step may run, or the question to put to the owner. An OK covers one step on one target.
func (a *Agent) mayAct(ctx context.Context, s step) string {
	if l := a.askState(ctx).limits; l != nil {
		if l.send == nil {
			return "" // refuse has already let this through.
		}
		return l.send.may(s, func(ref string) (string, string) { return tracker.Region(ctx, ref) })
	}
	why := s.why()
	shows, nothing := declaredNothing(s.commits)
	switch {
	case !nothing:
		why = "it commits you to this: " + s.commits
	case why == noName && s.how == "click" && shows != "":
		// Enter is not let through: in a chat it sends, whatever has the keyboard.
		why = ""
	}
	if why == "" {
		return ""
	}
	key := strings.Join([]string{s.how, s.keys, s.window, s.item.Role, s.item.Label, s.item.Ref}, "\x00")
	question, verb, state := questionFrom(ctx), matchedVerb(s.item, s.window), a.askState(ctx)
	turn := fmt.Sprintf("%p %s %s", state, turnIDFrom(ctx), question)
	// A job keeps its own question. A conversation's is answered in a later ask, so the agent keeps that one.
	pending := state
	if !state.job {
		pending = &a.askScreen
	}
	onPage := a.webTab(ctx) != nil
	pending.mu.Lock()
	defer pending.mu.Unlock()
	approved := pending.approved.stands(onPage)
	said := goAllowed(ctx) || goAhead(question, verb)
	answering := pending.asked.key != "" && (pending.asked.turn != turn || approved)
	switch {
	case pending.asked.key == key && (approved || answering && (said || s.sayable() != nil && pending.asked.saidBack(question))):
	case !answering && state.spent != turn && (goAllowed(ctx) || verb != "" && consented(question, verb)):
		state.spent = turn
	case why == noName && s.how == "click":
		return sayWhat
	default:
		pending.asked, pending.approved = askedStep{key, turn, verb, s.sayable()}, yes{}
		prompt := consentMark + "go ahead\" and I will."
		if verb != "" {
			prompt = consentPrompt(verb)
		}
		return fmt.Sprintf("%s. %s", why, prompt)
	}
	pending.asked, pending.approved = askedStep{}, yes{}
	return ""
}

// Approve records the owner's answer to the question a job's stopped step raised, so that same step may run once. An answer that is no yes, such as "" from a job that was paused, takes back what the owner allowed the job, a send included.
func (a *Agent) Approve(ctx context.Context, answer string) {
	s := a.askState(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if answer == "" && s.approved != (yes{}) {
		// The owner said yes to a login that was not used, so it is asked about again instead of taken as a no.
		s.loginTried = ""
	}
	if s.approved = (yes{}); goAhead(answer, s.asked.verb) || s.asked.saidBack(answer) {
		s.approved = yesNow()
	} else if s.limits != nil && s.limits.send != nil {
		s.limits.send.mu.Lock()
		defer s.limits.send.mu.Unlock()
		s.limits.send.ok = yes{}
	}
}
