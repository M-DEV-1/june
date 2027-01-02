package browser

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"june/internal/act"
)

const (
	// loadTimeout is how long a page may take to finish loading before June reads what is there.
	loadTimeout = 10 * time.Second
	// settle is the pause that lets a page react to an action before anything asks whether it is loading.
	settle = 250 * time.Millisecond
	// callTimeout bounds any one action or reading.
	callTimeout = 20 * time.Second
)

// Tab is one job's page. Its session, target and dialog are guarded by the browser's lock.
type Tab struct {
	b    *Browser
	task string

	run             *running
	session, target string
	address         string
	// links are the addresses the pages this tab has read link to, and lost is what was filled in when the page had to be closed.
	links        map[string]bool
	lost         string
	dialog       *dialog
	dialogOpened chan struct{}
}

// dialog is a JavaScript alert, confirm or prompt that holds the page until it is answered.
type dialog struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

// NewTab gives a job its own page. Nothing starts until the page is first opened. Input: the owner's words for the task, which may name a private address to allow it.
func (b *Browser) NewTab(task string) *Tab {
	return &Tab{b: b, task: task, links: map[string]bool{}, dialogOpened: make(chan struct{})}
}

// Check says why this tab may not open an address, or nil.
func (t *Tab) Check(ctx context.Context, address string) error {
	return CheckAddress(ctx, address, t.task)
}

// check is Check for anything a page asks for, where content carried inside the page itself is always fine.
func (t *Tab) check(ctx context.Context, address string) error {
	for _, inside := range []string{"data:", "blob:", "about:"} {
		if strings.HasPrefix(address, inside) {
			return nil
		}
	}
	return t.Check(ctx, address)
}

// Started reports whether this tab has ever opened a page.
func (t *Tab) Started() bool {
	t.b.mu.Lock()
	defer t.b.mu.Unlock()
	return t.address != ""
}

// Names reports whether the owner named this host in the task.
func (t *Tab) Names(host string) bool { return namesHost(t.task, host) }

// Task is the owner's own words for what this tab is for.
func (t *Tab) Task() string { return t.task }

// Knows reports whether an address came from the owner's own words or from a link on a page this tab has read.
func (t *Tab) Knows(address string) bool {
	address = strings.TrimSuffix(address, "/")
	t.b.mu.Lock()
	defer t.b.mu.Unlock()
	return t.links[address] || slices.ContainsFunc(addresses(t.task), func(u *url.URL) bool { return strings.TrimSuffix(u.String(), "/") == address })
}

// Gone reports whether the browser closed under a page this tab had open.
func (t *Tab) Gone() bool {
	t.b.mu.Lock()
	defer t.b.mu.Unlock()
	return t.address != "" && (t.b.run == nil || t.run != t.b.run)
}

// Lost hands over, once, what was filled in on the page when it had to be closed.
func (t *Tab) Lost() string {
	t.b.mu.Lock()
	defer t.b.mu.Unlock()
	lost := t.lost
	t.lost = ""
	return lost
}

// writeDown keeps what the page's fields hold, before the page is closed. A secret field's contents are never read.
func (t *Tab) writeDown() {
	page, err := t.Read(context.Background())
	if err != nil {
		return
	}
	var filled []string
	for _, n := range page.Nodes {
		if n.Value != "" && n.Role != "text" {
			filled = append(filled, n.Label+": "+n.Value)
		}
	}
	t.b.mu.Lock()
	defer t.b.mu.Unlock()
	t.lost = strings.Join(filled, "; ")
}

// Close closes the page and forgets it.
func (t *Tab) Close() {
	t.b.mu.Lock()
	run, target := t.run, t.target
	for session, owner := range t.b.tabs {
		if owner == t {
			delete(t.b.tabs, session)
		}
	}
	t.run, t.address = nil, ""
	t.b.mu.Unlock()
	if run != nil {
		ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
		defer cancel()
		_ = run.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": target}, nil)
	}
}

// ready makes sure the tab has a live page, opening its last address again when the browser has closed since.
func (t *Tab) ready(ctx context.Context) error {
	t.b.touch()
	t.b.mu.Lock()
	run, err := t.b.start(ctx)
	fresh := err == nil && t.run != run
	address := t.address
	t.b.mu.Unlock()
	if err != nil {
		return err
	}
	// Withdrawn logins go before any page can be asked for with them.
	if err := t.b.dropWithdrawn(ctx, run); err != nil || !fresh {
		return err
	}
	if err := t.newPage(ctx, run); err != nil {
		return err
	}
	if address != "" {
		return t.navigate(ctx, address)
	}
	return nil
}

func (t *Tab) newPage(ctx context.Context, run *running) error {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	var made struct {
		TargetID string `json:"targetId"`
	}
	if err := run.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank", "newWindow": true, "width": viewWidth, "height": viewHeight}, &made); err != nil {
		return err
	}
	for {
		t.b.mu.Lock()
		session := t.b.waiting[made.TargetID]
		if session != "" {
			delete(t.b.waiting, made.TargetID)
			t.b.tabs[session] = t
			t.run, t.session, t.target, t.dialog, t.dialogOpened = run, session, made.TargetID, nil, make(chan struct{})
		}
		t.b.mu.Unlock()
		if session != "" {
			return prepare(ctx, run, session)
		}
		select {
		case <-time.After(10 * time.Millisecond):
		case <-ctx.Done():
			return errors.New("June's browser did not open a page")
		}
	}
}

// call runs one method on the tab's page.
func (t *Tab) call(ctx context.Context, method string, params map[string]any, out any) error {
	t.b.mu.Lock()
	run, session := t.run, t.session
	t.b.mu.Unlock()
	if run == nil {
		return errClosed
	}
	return run.call(ctx, session, method, params, out)
}

// act runs one method that may raise a dialog, which would hold its answer back until the dialog is answered.
func (t *Tab) act(ctx context.Context, method string, params map[string]any, out any) error {
	t.b.mu.Lock()
	opened := t.dialogOpened
	t.b.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-opened:
			cancel()
		case <-ctx.Done():
		}
	}()
	err := t.call(ctx, method, params, out)
	select {
	case <-opened:
		return nil
	default:
		return err
	}
}

func (t *Tab) setDialog(d *dialog) {
	t.b.mu.Lock()
	defer t.b.mu.Unlock()
	if t.dialog == nil {
		close(t.dialogOpened)
	}
	t.dialog = d
}

func (t *Tab) openDialog() *dialog {
	t.b.mu.Lock()
	defer t.b.mu.Unlock()
	return t.dialog
}

// answerDialog presses OK or Cancel on the open dialog.
func (t *Tab) answerDialog(ctx context.Context, accept bool) error {
	t.b.mu.Lock()
	t.dialog, t.dialogOpened = nil, make(chan struct{})
	t.b.mu.Unlock()
	return t.act(ctx, "Page.handleJavaScriptDialog", map[string]any{"accept": accept}, nil)
}

// Open loads an address in the tab, starting the browser when it is not running.
func (t *Tab) Open(ctx context.Context, address string) error {
	if err := t.Check(ctx, address); err != nil {
		return err
	}
	t.b.mu.Lock()
	t.address = ""
	t.b.mu.Unlock()
	if err := t.ready(ctx); err != nil {
		return err
	}
	return t.navigate(ctx, address)
}

func (t *Tab) navigate(ctx context.Context, address string) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	refused, err := get[string](ctx, t, "Page.navigate", map[string]any{"url": address}, "errorText")
	if err != nil {
		return err
	}
	if refused != "" {
		return fmt.Errorf("the page did not load (%s)", refused)
	}
	t.b.mu.Lock()
	t.address = address
	t.b.mu.Unlock()
	t.loaded(ctx)
	return nil
}

// loaded waits until the page has finished loading, a dialog holds it, or loadTimeout has passed.
func (t *Tab) loaded(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()
	for wait := settle; ; wait = 100 * time.Millisecond {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}
		state, _ := get[string](ctx, t, "Runtime.evaluate", map[string]any{"expression": "document.readyState"}, "result", "value")
		if t.openDialog() != nil || state == "complete" {
			return
		}
	}
}

// Back goes to the page before this one.
func (t *Tab) Back(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if err := t.ready(ctx); err != nil {
		return err
	}
	err := t.act(ctx, "Runtime.evaluate", map[string]any{"expression": "history.back()"}, nil)
	t.loaded(ctx)
	return err
}

// clickPointJS brings an element into view and finds its middle. Something else lying over that point is reported, so a press never lands on what June did not name.
const clickPointJS = `function() {
	const e = this.nodeType === 1 ? this : this.parentElement;
	e.scrollIntoView({block: 'center', inline: 'center', behavior: 'instant'});
	const r = e.getClientRects()[0] || e.getBoundingClientRect();
	const x = r.x + r.width / 2, y = r.y + r.height / 2;
	const at = e.getRootNode().elementFromPoint(x, y);
	const mine = at && (e.contains(at) || [...(e.labels || [])].some(l => l.contains(at)));
	return {x, y, covered: !mine};
}`

// Click presses the middle of an element, or answers the open dialog. Input: the element's Ref from the last reading.
func (t *Tab) Click(ctx context.Context, ref string) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if ref == dialogOK || ref == dialogCancel {
		err := t.answerDialog(ctx, ref == dialogOK)
		t.loaded(ctx)
		return err
	}
	at, err := onElement[map[string]any](ctx, t, ref, clickPointJS)
	if err != nil {
		return err
	}
	if at["covered"] != false {
		return errors.New("something else on the page is covering it")
	}
	for _, kind := range []string{"mouseMoved", "mousePressed", "mouseReleased"} {
		if err := t.act(ctx, "Input.dispatchMouseEvent", map[string]any{"type": kind, "x": at["x"], "y": at["y"], "button": "left", "clickCount": 1}, nil); err != nil {
			return err
		}
	}
	t.loaded(ctx)
	return nil
}

// fillJS readies a field for typing. Lists, dates and sliders take no typing, so their value is set here and announced to the page as a person's choice would be.
const fillJS = `function(text, replace) {
	this.scrollIntoView({block: 'center', behavior: 'instant'});
	this.focus();
	const told = () => { for (const kind of ['input', 'change']) this.dispatchEvent(new Event(kind, {bubbles: true})); };
	if (this.tagName === 'SELECT') {
		const want = text.trim().toLowerCase(), all = [...this.options];
		const found = all.find(o => o.label.trim().toLowerCase() === want) || all.find(o => o.label.toLowerCase().includes(want));
		if (!found) return 'refused';
		found.selected = true;
		told();
		return 'set';
	}
	if (this.tagName === 'INPUT' && ['date', 'time', 'month', 'week', 'datetime-local', 'color', 'range'].includes(this.type)) {
		this.value = text;
		told();
		return this.value === text ? 'set' : 'refused';
	}
	if (replace && this.select) this.select();
	else if (replace) getSelection().selectAllChildren(this);
	return 'type';
}`

// Type puts text into a field. Input: the field's Ref, the text, and whether it replaces what the field holds.
func (t *Tab) Type(ctx context.Context, ref, text string, replace bool) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	how, err := onElement[string](ctx, t, ref, fillJS, text, replace)
	if err != nil {
		return err
	}
	switch how {
	case "refused":
		return errors.New("the field does not take that value; a list takes one of its choices and a date is written like 2030-01-31")
	case "type":
		return t.act(ctx, "Input.insertText", map[string]any{"text": text}, nil)
	case "set":
		return nil
	}
	return errors.New("the page would not let it be used")
}

// Scroll turns the wheel over the middle of the page. Input: how many screens to move, where a positive number is down.
func (t *Tab) Scroll(ctx context.Context, screens float64) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	err := t.act(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseWheel", "x": viewWidth / 2, "y": viewHeight / 2, "deltaX": 0, "deltaY": screens * viewHeight * 0.8}, nil)
	t.loaded(ctx)
	return err
}

// Picture takes a PNG of what the page shows.
func (t *Tab) Picture(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	shot, err := get[string](ctx, t, "Page.captureScreenshot", nil, "data")
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(shot)
}

// get runs one method on the page and picks one value out of its answer. Input: the names that lead to the value. Output: the value, or its zero when the answer has none.
func get[T any](ctx context.Context, t *Tab, method string, params map[string]any, path ...string) (value T, err error) {
	var answer any
	if err := t.act(ctx, method, params, &answer); err != nil {
		return value, err
	}
	for _, name := range path {
		inside, _ := answer.(map[string]any)
		answer = inside[name]
	}
	value, _ = answer.(T)
	return value, nil
}

// world opens a JavaScript world on the page that the page's own scripts cannot reach.
func (t *Tab) world(ctx context.Context) (float64, error) {
	frame, err := get[string](ctx, t, "Page.getFrameTree", nil, "frameTree", "frame", "id")
	if err != nil {
		return 0, err
	}
	return get[float64](ctx, t, "Page.createIsolatedWorld", map[string]any{"frameId": frame, "worldName": "june"}, "executionContextId")
}

// holder is the id of the element that has the keyboard, or 0.
func (t *Tab) holder(ctx context.Context) int {
	world, err := t.world(ctx)
	if err != nil {
		return 0
	}
	active, err := get[string](ctx, t, "Runtime.evaluate", map[string]any{"expression": "document.activeElement", "contextId": world}, "result", "objectId")
	if err != nil || active == "" {
		return 0
	}
	id, _ := get[float64](ctx, t, "DOM.describeNode", map[string]any{"objectId": active}, "node", "backendNodeId")
	return int(id)
}

// onElement calls a function on one element and returns what it answers.
func onElement[T any](ctx context.Context, t *Tab, ref, function string, args ...any) (answer T, err error) {
	world, err := t.world(ctx)
	if err != nil {
		return answer, err
	}
	id, err := strconv.Atoi(ref)
	if err != nil {
		return answer, errors.New("that is not an element of this page")
	}
	object, err := get[string](ctx, t, "DOM.resolveNode", map[string]any{"backendNodeId": id, "executionContextId": world}, "object", "objectId")
	if err != nil {
		return answer, errors.New("it is no longer on the page")
	}
	values := make([]map[string]any, len(args))
	for i, a := range args {
		values[i] = map[string]any{"value": a}
	}
	return get[T](ctx, t, "Runtime.callFunctionOn", map[string]any{"objectId": object, "functionDeclaration": function, "arguments": values, "returnByValue": true}, "result", "value")
}

// dialogOK and dialogCancel stand for the two buttons of a JavaScript dialog, which are not elements of the page.
const dialogOK, dialogCancel = "dialog ok", "dialog cancel"

// dialogNodes lists an open dialog the way a page's elements are listed.
func dialogNodes(d *dialog) []act.Node {
	node := func(role, label, ref string) act.Node {
		return act.Node{Role: role, Label: label, W: 1, H: 1, Showing: true, Ref: ref}
	}
	nodes := []act.Node{node("text", d.Message, ""), node("push button", "OK", dialogOK)}
	if d.Type != "alert" {
		nodes = append(nodes, node("push button", "Cancel", dialogCancel))
	}
	return nodes
}
