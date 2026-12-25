package browser

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"june/internal/act"
)

// Page is one reading of a tab: what it is called, where it is, its elements in reading order, the one holding the keyboard, whether more lies below, and how many frames show something June cannot read.
type Page struct {
	Title, URL string
	Nodes      []act.Node
	Focused    act.Node
	More       bool
	Frames     int
	dialog     string
	forms      map[string]string
	links      []string
}

// Evidence is what the page says about pressing one element, apart from its own label: the words of the open dialog, or those naming the form it sends.
func (p Page) Evidence(ref string) string { return p.dialog + p.forms[ref] }

// smallFrame is the area in pixels below which a frame holds nothing a person would read.
const smallFrame = 5000

// roles turns the browser's names for elements into the ones the screen tools use.
var roles = map[string]string{
	"button": "push button", "link": "link", "textbox": "entry", "searchbox": "entry", "spinbutton": "entry", "Date": "entry", "DateTime": "entry", "InputTime": "entry",
	"combobox": "combo box", "listbox": "combo box", "checkbox": "check box", "radio": "radio button", "switch": "toggle button", "slider": "slider",
	"menuitem": "menu item", "menuitemcheckbox": "check menu item", "menuitemradio": "radio menu item", "tab": "page tab", "option": "list item", "treeitem": "tree item",
	"StaticText": "text",
}

// axValue is a value as the accessibility tree wraps it.
type axValue struct {
	Value any `json:"value"`
}

func (v axValue) text() string {
	if v.Value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v.Value))
}

type axNode struct {
	ID         string   `json:"nodeId"`
	Ignored    bool     `json:"ignored"`
	Role       axValue  `json:"role"`
	Name       axValue  `json:"name"`
	Value      axValue  `json:"value"`
	Children   []string `json:"childIds"`
	Backend    int      `json:"backendDOMNodeId"`
	Properties []struct {
		Name  string  `json:"name"`
		Value axValue `json:"value"`
	} `json:"properties"`
}

func (n axNode) property(name string) string {
	for _, p := range n.Properties {
		if p.Name == name {
			return p.Value.text()
		}
	}
	return ""
}

// place is where an element sits in the part of the page that shows, whether it takes a secret, whether it only looks something up, and the words naming the form it sends.
type place struct {
	x, y, w, h     float64
	secret, search bool
	form           string
}

// inView reports whether any of it is on the part of the page that shows.
func (p place) inView() bool {
	return p.x < viewWidth && p.x+p.w > 0 && p.y < viewHeight && p.y+p.h > 0
}

// Read takes one reading of the page, or of the dialog that holds it.
func (t *Tab) Read(ctx context.Context) (Page, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if err := t.ready(ctx); err != nil {
		return Page{}, err
	}
	if d := t.openDialog(); d != nil {
		return Page{Title: "Dialog: " + d.Message, Nodes: dialogNodes(d), dialog: d.Message}, nil
	}
	var tree struct {
		Nodes []axNode `json:"nodes"`
	}
	if err := t.call(ctx, "Accessibility.getFullAXTree", nil, &tree); err != nil {
		return Page{}, err
	}
	page, places, err := t.places(ctx)
	if err != nil {
		return Page{}, err
	}
	t.b.mu.Lock()
	for _, link := range page.links {
		t.links[strings.TrimSuffix(link, "/")] = true
	}
	t.b.mu.Unlock()
	w := walker{holder: t.holder(ctx), nodes: map[string]axNode{}, places: places, page: &page}
	for _, n := range tree.Nodes {
		w.nodes[n.ID] = n
	}
	if len(tree.Nodes) > 0 {
		w.walk(tree.Nodes[0], false)
	}
	return page, nil
}

// places reads every laid-out element's rectangle and attributes in one call, keyed by the id the accessibility tree uses too.
func (t *Tab) places(ctx context.Context) (Page, map[int]place, error) {
	var snap struct {
		Documents []struct {
			URL     int     `json:"documentURL"`
			Base    int     `json:"baseURL"`
			Title   int     `json:"title"`
			ScrollX float64 `json:"scrollOffsetX"`
			ScrollY float64 `json:"scrollOffsetY"`
			Height  float64 `json:"contentHeight"`
			Nodes   struct {
				Backend    []int   `json:"backendNodeId"`
				Parent     []int   `json:"parentIndex"`
				Name       []int   `json:"nodeName"`
				Attributes [][]int `json:"attributes"`
			} `json:"nodes"`
			Layout struct {
				Node   []int       `json:"nodeIndex"`
				Bounds [][]float64 `json:"bounds"`
			} `json:"layout"`
		} `json:"documents"`
		Strings []string `json:"strings"`
	}
	if err := t.call(ctx, "DOMSnapshot.captureSnapshot", map[string]any{"computedStyles": []string{}}, &snap); err != nil {
		return Page{}, nil, err
	}
	if len(snap.Documents) == 0 {
		return Page{}, nil, errClosed
	}
	word := func(i int) string {
		if i < 0 || i >= len(snap.Strings) {
			return ""
		}
		return snap.Strings[i]
	}
	doc := snap.Documents[0]
	page := Page{Title: word(doc.Title), URL: word(doc.URL), forms: map[string]string{}, More: doc.ScrollY+viewHeight < doc.Height}
	attributes := func(n int) map[string]string {
		found := map[string]string{}
		for j := 0; j+1 < len(doc.Nodes.Attributes[n]); j += 2 {
			found[word(doc.Nodes.Attributes[n][j])] = word(doc.Nodes.Attributes[n][j+1])
		}
		return found
	}
	base, _ := url.Parse(word(doc.Base))
	// A node comes after its parent, so one pass finds the form around each.
	forms := make([]map[string]string, len(doc.Nodes.Parent))
	for n, parent := range doc.Nodes.Parent {
		if parent >= 0 {
			forms[n] = forms[parent]
		}
		switch word(doc.Nodes.Name[n]) {
		case "FORM":
			forms[n] = attributes(n)
		case "A":
			if link, err := url.Parse(attributes(n)["href"]); err == nil && base != nil {
				page.links = append(page.links, base.ResolveReference(link).String())
			}
		}
	}
	places := make(map[int]place, len(doc.Layout.Node))
	for i, n := range doc.Layout.Node {
		b, own := doc.Layout.Bounds[i], attributes(n)
		p := place{x: b[0] - doc.ScrollX, y: b[1] - doc.ScrollY, w: b[2], h: b[3], secret: takesSecret(own)}
		p.search, p.form = formSays(forms[n], word(doc.Nodes.Name[n]), strings.ToLower(own["type"]))
		places[doc.Nodes.Backend[n]] = p
	}
	return page, places, nil
}

// formSays reads what a form's markup says about one of its controls. Output: whether its fields only look something up, and, for a button that sends a form which changes things, the words naming the form.
func formSays(form map[string]string, name, kind string) (search bool, words string) {
	if form == nil {
		return false, ""
	}
	if !strings.EqualFold(form["method"], "post") {
		return strings.EqualFold(form["role"], "search") || strings.Trim(form["action"], "#") != "", ""
	}
	if (name == "BUTTON" || name == "INPUT") && (kind == "" && name == "BUTTON" || kind == "submit" || kind == "image") {
		words = strings.Join(strings.FieldsFunc(form["name"]+" "+form["id"]+" "+form["aria-label"]+" "+form["action"], func(r rune) bool { return !unicode.IsLetter(r) }), " ")
	}
	return false, words
}

// takesSecret reports whether a field's own markup says it is for a password, a card or a one-time code.
func takesSecret(attributes map[string]string) bool {
	fills := strings.ToLower(attributes["autocomplete"])
	return strings.EqualFold(attributes["type"], "password") || strings.Contains(fills, "password") || strings.Contains(fills, "one-time-code") || strings.Contains(fills, "cc-")
}

// walker turns the accessibility tree into the screen tools' nodes, in reading order.
type walker struct {
	nodes  map[string]axNode
	places map[int]place
	page   *Page
	// holder is the element that has the keyboard.
	holder int
}

// walk adds a node and those under it. Input: the node, and whether it sits inside a control whose name already carries its text.
func (w walker) walk(n axNode, named bool) {
	role := roles[n.Role.text()]
	if p := w.places[n.Backend]; n.Role.text() == "Iframe" && p.w*p.h > smallFrame && p.inView() {
		w.page.Frames++
	}
	if role == "" && n.property("editable") != "" && n.property("focusable") == "true" {
		role = "entry"
	}
	if !n.Ignored && role != "" && !(role == "text" && named) {
		node := w.node(n, role)
		w.page.Nodes = append(w.page.Nodes, node)
		if n.Backend == w.holder {
			w.page.Focused = node
		}
		named = true
	}
	for _, id := range n.Children {
		w.walk(w.nodes[id], named)
	}
}

func (w walker) node(n axNode, role string) act.Node {
	p := w.places[n.Backend]
	node := act.Node{Role: role, Label: n.Name.text(), Value: n.Value.text(), X: int(p.x), Y: int(p.y), W: int(p.w + 0.99), H: int(p.h + 0.99),
		Showing: p.inView(), Ref: fmt.Sprint(n.Backend), Search: n.Role.text() == "searchbox" || p.search}
	if p.form != "" {
		w.page.forms[node.Ref] = p.form
	}
	if p.secret {
		node.Role, node.Value = "password text", ""
	}
	switch {
	case role == "combo box":
		if choices := w.choices(n); len(choices) > 0 {
			node.Value += " (choices: " + strings.Join(choices, ", ") + ")"
		}
	case n.property("checked") == "true":
		node.Value = "checked"
	case role == "text":
		// A long run of text is carried whole as contents, since the listing cuts labels short.
		if node.Value = ""; len([]rune(node.Label)) > act.LabelRunes {
			node.Value = node.Label
		}
	}
	return node
}

// choices names what a closed list offers.
func (w walker) choices(n axNode) []string {
	var names []string
	for _, id := range n.Children {
		child := w.nodes[id]
		if child.Role.text() == "option" {
			names = append(names, child.Name.text())
		} else {
			names = append(names, w.choices(child)...)
		}
	}
	return slices.DeleteFunc(names, func(s string) bool { return s == "" })
}
