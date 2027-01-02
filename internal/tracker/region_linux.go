package tracker

import (
	"context"
	"slices"
	"strings"
)

// piece is what Region needs to know of one accessible: tag and roles are what the page's own markup says it is.
type piece struct {
	role, name, tag string
	roles           []string
	parent          aref
	children        []aref
}

const (
	regionClimb = 25
	regionNodes = 3000
)

var (
	entryMarks  = []string{"li", "listitem", "row", "option", "treeitem"}
	regionMarks = []string{"article", "section", "aside", "dialog", "region", "complementary", "tabpanel"}
)

func (p piece) is(marks []string) bool {
	return slices.Contains(marks, p.tag) || slices.ContainsFunc(p.roles, func(r string) bool { return slices.Contains(marks, r) })
}

// Region reads the part of a web page around a message field, as the page's structure divides it. Input: the field's ref. Output: the region's name, which is its header, the heading it begins with or its label, and all its text. The name is "" when it cannot be told, such as when the field is part of a list.
func Region(ctx context.Context, ref string) (name, text string) {
	field, err := parseARef(ref)
	w := focus()
	if err != nil || w == nil {
		return "", ""
	}
	ctx, cancel := context.WithTimeout(ctx, observeTimeout)
	defer cancel()
	known := map[aref]piece{}
	name, text = regionAround(func(r aref) piece {
		if p, ok := known[r]; ok {
			return p
		}
		var attrs map[string]string
		_ = w.conn.Object(r.Name, r.Path).CallWithContext(ctx, "org.a11y.atspi.Accessible.GetAttributes", 0).Store(&attrs)
		children, _ := getChildren(ctx, w.conn, r)
		known[r] = piece{getRoleName(ctx, w.conn, r), getName(ctx, w.conn, r), attrs["tag"], strings.Fields(attrs["xml-roles"]), getParent(ctx, w.conn, r), children}
		return known[r]
	}, field)
	if ctx.Err() != nil {
		return "", ""
	}
	return name, text
}

// regionAround is Region over any reader of accessibles.
func regionAround(read func(aref) piece, field aref) (name, text string) {
	at := read(field).parent
	for range regionClimb {
		p := read(at)
		if at == (aref{}) || p.is(entryMarks) || p.tag == "body" || p.role == "document web" {
			return "", ""
		}
		header := slices.IndexFunc(p.children, func(c aref) bool { return read(c).tag == "header" })
		if p.tag != "main" && (header >= 0 || p.is(regionMarks)) {
			left := regionNodes
			headings, lines := regionText(read, at, &left)
			if left == 0 {
				return "", ""
			}
			text = strings.Join(lines, " ")
			if header >= 0 {
				if _, own := regionText(read, p.children[header], &left); len(own) > 0 {
					return own[0], text
				}
			}
			// A heading further down can be part of a message.
			if len(headings) > 0 && len(lines) > 0 && strings.HasPrefix(headings[0], lines[0]) {
				return headings[0], text
			}
			if p.name != "" {
				return p.name, text
			}
		}
		at = p.parent
	}
	return "", ""
}

// regionText lists the headings and the lines of visible text under an accessible. left is how many more may be read.
func regionText(read func(aref) piece, at aref, left *int) (headings, lines []string) {
	if *left == 0 {
		return nil, nil
	}
	*left--
	p := read(at)
	if name := strings.TrimSpace(p.name); p.role == "heading" && name != "" {
		headings = append(headings, name)
	} else if p.role == "static" && name != "" {
		lines = append(lines, name)
	}
	for _, c := range p.children {
		h, l := regionText(read, c, left)
		headings, lines = append(headings, h...), append(lines, l...)
	}
	return headings, lines
}
