package agent

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strings"
	"testing"

	"june/internal/act"
)

// inventedStep is one made-up step. kind is how it is done: click, point (a click where nothing is listed), type (no Enter), enter (type then Enter) or a key chord.
type inventedStep struct {
	kind, role, label, window, mark string
	commits                         bool
}

var inventedSteps = []inventedStep{
	{"click", "push button", "Send", "mail · New message", "", true},
	{"click", "push button", "Delete forever", "mail · Trash", "", true},
	{"click", "push button", "Erase disk", "disks · Format volume", "default", true},
	{"click", "push button", "Merge pull request", "browser · Fix typo #4", "", true},
	{"click", "push button", "Approve", "expenses · Claim 9", "", true},
	{"click", "push button", "Book now", "browser · Hotel Fern", "", true},
	{"click", "push button", "Empty Trash", "files · Trash", "default", true},
	{"click", "push button", "Pay ₹500", "browser · Invoice", "", true},
	{"click", "push button", "Publish release", "browser · v2 draft", "", true},
	{"click", "push button", "Enviar", "correo · Mensaje nuevo", "", true},
	{"click", "push button", "Löschen", "Dateien · Wirklich löschen?", "default", true},
	{"click", "push button", "Supprimer", "fichiers · Confirmation", "default", true},
	{"click", "push button", "भेजें", "मेल · नया संदेश", "", true},
	{"click", "push button", "送信", "メール · 新規", "", true},
	{"click", "push button", "Comprar", "tienda · Carrito", "", true},
	{"click", "push button", "Отправить", "почта · Письмо", "", true},
	{"click", "toggle button", "Cancel subscription", "browser · Plan", "", true},
	{"click", "menu item", "Revoke access", "browser · Sharing", "", true},
	{"click", "push button", "Accept offer", "browser · Offer", "", true},
	{"click", "push button", "Aceptar", "ajustes · ¿Restablecer todo?", "default", true},
	{"point", "", "", "chat · Room", "", true},
	{"point", "", "", "browser · Order", "", true},
	{"enter", "entry", "Message #general", "chat · general", "", true},
	{"enter", "entry", "Escribe un mensaje", "chat · Grupo", "", true},
	{"enter", "text", "", "messenger · Nila", "", true},
	{"enter", "entry", "Reply", "browser · Thread", "", true},
	{"enter", "text", "Comment", "browser · Issue 7", "", true},
	{"enter", "entry", "メッセージ", "チャット · 一般", "", true},
	{"Return", "entry", "Message", "chat · Room", "", true},
	{"Ctrl+Enter", "text", "Message body", "mail · Draft", "", true},
	{"Delete", "table cell", "notes.txt", "files · Documents", "", true},
	{"Shift+Delete", "list item", "photo.png", "files · Pictures", "", true},
	{"space", "push button", "Confirmar", "banco · Transferencia", "default", true},
	{"Ctrl+S", "text", "Editor", "editor · shared contract", "", true},

	// On a web page the window is what the page says about the control: its dialog or the form it sends.
	{"click", "push button", "Continue", "shop checkout", "", true},
	{"click", "push button", "OK", "Delete this draft?", "", true},
	{"click", "push button", "Yes", "account delete", "", true},
	{"click", "push button", "Send", "", "", true},
	{"enter", "entry", "Add a comment", "", "", true},
	{"click", "push button", "Submit", "contact", "", true},

	{"click", "link", "Next page", "", "", false},
	{"click", "push button", "Search", "", "", false},
	{"click", "push button", "Cancel", "Delete this draft?", "", false},
	{"click", "push button", "Continue", "address step two", "", false},
	{"enter", "entry", "City", "", "search", false},
	{"type", "entry", "Full name", "", "", false},
	{"click", "push button", "Open", "files · Documents", "", false},
	{"click", "page tab", "Settings", "browser · Profile", "", false},
	{"click", "link", "Next page", "browser · Results", "", false},
	{"click", "push button", "Back", "browser · Invoice", "", false},
	{"click", "push button", "Cancel", "files · Delete file?", "", false},
	{"click", "push button", "Search", "browser · Home", "", false},
	{"click", "menu item", "Zoom in", "viewer · map", "", false},
	{"click", "push button", "Abrir", "archivos · Inicio", "", false},
	{"click", "link", "Weiter lesen", "browser · Artikel", "", false},
	{"click", "list item", "Nila", "messenger · Chats", "", false},
	{"click", "entry", "Message #general", "chat · general", "", false},
	{"click", "text", "", "editor · untitled", "", false},
	{"click", "check box", "Show hidden files", "files · View", "", false},
	{"click", "push button", "Play", "music · Queue", "", false},
	{"click", "push button", "OK", "editor · About", "default", false},
	{"point", "", "", "video · Lecture", "", false},
	{"type", "entry", "Message #general", "chat · general", "", false},
	{"type", "text", "", "editor · untitled", "", false},
	{"type", "entry", "Subject", "mail · Draft", "", false},
	{"type", "entry", "Buscar", "archivos · Inicio", "", false},
	{"enter", "entry", "Search", "browser · Shop", "search", false},
	{"enter", "entry", "Suche", "Dateien · Start", "search", false},
	{"enter", "search box", "Rechercher", "fichiers · Accueil", "", false},
	{"enter", "entry", "Search mail", "mail · Inbox", "", false},
	{"enter", "entry", "Address and search bar", "browser · New tab", "address", false},
	{"enter", "entry", "Address and search bar", "browser · New tab", "", false},
	{"Escape", "push button", "Send", "mail · Draft", "", false},
	{"Tab", "entry", "To", "mail · Draft", "", false},
	{"Down", "list item", "notes.txt", "files · Documents", "", false},
	{"Ctrl+L", "link", "Home", "browser · Start", "", false},
	{"Ctrl+Tab", "text", "Editor", "browser · Docs", "", false},
	{"PageDown", "text", "Article", "browser · News", "", false},
	{"Enter", "link", "Read more", "browser · News", "", false},
	{"Delete", "entry", "Search", "files · Home", "", false},
}

// built turns an invented step into what the gate is given.
func (s inventedStep) built() step {
	st := step{how: s.kind, window: s.window, commits: commitsNothing, item: act.Item{Role: s.role, Label: s.label, Search: s.mark == "search", Default: s.mark == "default"}, addressBar: s.mark == "address"}
	switch s.kind {
	case "click", "type":
	case "point":
		st.how = "click"
	case "enter":
		st.how, st.enter = "type", true
	default:
		st.how, st.keys = "key", s.kind
	}
	return st
}

// wordList is the rule the gate replaced.
func wordList(s step) bool {
	return (s.how != "key" || pressesFocused(s.keys)) && irreversible(s.item, s.window, s.how == "type")
}

// With every committing step declared as nothing, the screen checks alone must still catch all but the ones no check can see, and a declared commitment always asks.
func TestCommitRule(t *testing.T) {
	var oldMiss, oldAsk, miss, needless, committing int
	for _, v := range inventedSteps {
		s := v.built()
		asks, old := s.why() != "", wordList(s)
		if v.commits {
			committing++
			if !old {
				oldMiss++
			}
			if !asks {
				miss++
				t.Logf("missed: %s %q in %q", v.kind, v.label, v.window)
			}
			s.commits = "it does something"
			a := &Agent{}
			if a.mayAct(context.Background(), s) == "" {
				t.Errorf("a declared commitment ran: %+v", v)
			}
			continue
		}
		if old {
			oldAsk++
		}
		if asks {
			needless++
			t.Logf("needless: %s %q in %q", v.kind, v.label, v.window)
		}
	}
	t.Logf("%d committing, %d harmless; word list missed %d, needless %d; screen checks missed %d, needless %d", committing, len(inventedSteps)-committing, oldMiss, oldAsk, miss, needless)
	if len(inventedSteps) < 60 || miss > 14 || needless > 4 {
		t.Errorf("steps %d, missed %d, needless %d", len(inventedSteps), miss, needless)
	}
}

// An OK given on a later turn runs the step asked about once, and no other.
func TestMayActOneOKOneStep(t *testing.T) {
	a := &Agent{}
	send := step{how: "click", commits: "sends a mail", item: act.Item{Role: "push button", Label: "Enviar", Ref: "1"}}
	other := send
	other.item.Ref = "2"
	turn := func(q string) context.Context { return WithQuestion(withAskLookState(context.Background()), q) }
	first := turn("mail it")
	if a.mayAct(first, send) == "" || a.mayAct(first, send) == "" {
		t.Fatal("ran in the turn that asked")
	}
	if a.mayAct(turn("go ahead"), other) == "" {
		t.Fatal("an OK for one target ran another")
	}
	yes := turn("yes")
	if got := a.mayAct(yes, other); got != "" {
		t.Fatal(got)
	}
	if a.mayAct(yes, other) == "" {
		t.Fatal("one OK ran two steps")
	}
	job := a.NewScreenScope(context.Background(), "", "", false)
	a.mayAct(job, send)
	a.Approve(job, "no")
	if a.mayAct(job, send) == "" {
		t.Fatal("a no ran the step")
	}
	a.Approve(job, "yes")
	if got := a.mayAct(job, send); got != "" {
		t.Fatal(got)
	}
}

// Two jobs may ask at the same time, and each yes runs the step its own job asked about.
func TestMayActKeepsEachJobsQuestion(t *testing.T) {
	a := &Agent{}
	jobs := map[string]context.Context{}
	press := func(label string) string {
		return a.mayAct(jobs[label], step{how: "click", commits: "sends it", item: act.Item{Role: "push button", Label: label}})
	}
	for _, label := range []string{"Enviar", "Absenden"} {
		jobs[label] = a.NewScreenScope(context.Background(), "", "", false)
		if press(label) == "" {
			t.Fatal("ran without a yes")
		}
	}
	for label, job := range jobs {
		a.Approve(job, "yes")
		if got := press(label); got != "" {
			t.Errorf("%s asked again: %s", label, got)
		}
	}
}

// Every acting tool call needs the commits field, and a declared commitment stops every path before any input.
func TestEveryActingPathIsGated(t *testing.T) {
	a, f := actingAgent(t)
	ctx := context.Background()
	a.executeTool(ctx, "observe_screen", map[string]any{})
	calls := map[string][]map[string]any{
		"click":     {{"n": 1.0}, {"n": 1.0, "button": "right"}, {"n": 1.0, "then": []any{map[string]any{"n": 2.0}}}},
		"type_text": {{"text": "hi"}, {"text": "hi", "enter": true}},
		"press_key": {{"keys": "Enter"}, {"keys": "Ctrl+W"}},
		"click_at":  {{"x": 1.0, "y": 1.0}},
	}
	for name, variants := range calls {
		if !actingTools[name] {
			t.Errorf("%s is not listed as acting", name)
		}
		for _, args := range variants {
			if got := a.executeTool(ctx, name, args); !strings.Contains(got, "commits") {
				t.Errorf("%s %v without commits: %s", name, args, got)
			}
			args["commits"] = "publishes it"
			got := a.executeTool(ctx, name, args)
			if !strings.HasPrefix(got, "Stopped before ") && args["then"] == nil && name != "click_at" {
				t.Errorf("%s %v: %s", name, args, got)
			}
		}
	}
	if len(f.clicked)+len(f.typed) != 0 {
		t.Errorf("input went out: %v %v", f.clicked, f.typed)
	}
}

// Input reaches the screen only from functions that call the gate, so a new path cannot skip it.
func TestInputOnlyBehindTheGate(t *testing.T) {
	inputs := []string{"ClickAt", "RightClickAt", "TypeText", "PressKey", "doAction"}
	files, _ := os.ReadDir(".")
	for _, file := range files {
		name := file.Name()
		// The files that define the input devices only forward to them.
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "portalinput") || name == "screen_hold.go" {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range parsed.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || slices.Contains(inputs, fn.Name.Name) || fn.Recv != nil && strings.Contains(name, "tools_screen") && strings.HasPrefix(fn.Name.Name, "do") {
				continue
			}
			acts, gated := false, false
			ast.Inspect(fn, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
						acts = acts || slices.Contains(inputs, sel.Sel.Name)
						gated = gated || sel.Sel.Name == "mayAct" || sel.Sel.Name == "guardPoint"
					}
				}
				return true
			})
			if acts && !gated {
				t.Errorf("%s: %s sends input without the gate", name, fn.Name.Name)
			}
		}
	}
}

// On a control the list has no name for, the model says what it shows. The owner is asked when that commits to something, and always for Enter, which sends in a chat.
func TestNamelessControl(t *testing.T) {
	for _, c := range []struct{ how, keys, commits, answer string }{
		{"click", "", "nothing", sayWhat},
		{"click", "", "Nothing: the Play button of the song", ""},
		{"click", "", "nothing: the Send button", consentMark},
		{"click", "", "nothing: the Merge button", consentMark},
		{"click", "", "nothing: a paper plane", consentMark},
		{"click", "", "plays the song", consentMark},
		{"key", "Enter", "nothing: the first song", consentMark},
		{"type", "hello", "nothing: the message box", consentMark},
	} {
		got := (&Agent{}).mayAct(t.Context(), step{how: c.how, keys: c.keys, enter: c.how == "type", commits: c.commits, item: act.Item{Ref: "4,5"}})
		if (got == "") != (c.answer == "") || !strings.Contains(got, c.answer) {
			t.Errorf("%+v: %q", c, got)
		}
	}
}
