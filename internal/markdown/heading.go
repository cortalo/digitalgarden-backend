package markdown

import (
	"strconv"
	"strings"
	"unicode"
)

// assignHeadingIDs gives every "heading" node under n an ID, unique within
// the note, that the page can use as the heading's anchor: a table of
// contents links to it and the URL fragment (/notes/x#some-heading) names
// it. Computed here rather than in the frontend so there is one definition
// of a heading's anchor, the same one a future `[[Note#Heading]]` link
// would be resolved against.
//
// The ID is the heading's text slugified (see headingSlug); a repeated
// heading gets "-1", "-2", … after the first, in document order, so links
// to earlier headings don't move when a later duplicate is added.
func assignHeadingIDs(n *Node) {
	used := map[string]bool{}
	var visit func(*Node)
	visit = func(n *Node) {
		if n.Type == "heading" {
			base := headingSlug(nodeText(*n))
			id := base
			for i := 1; used[id]; i++ {
				id = base + "-" + strconv.Itoa(i)
			}
			used[id] = true
			n.ID = id
		}
		for i := range n.Children {
			visit(&n.Children[i])
		}
	}
	visit(n)
}

// nodeText is the visible text under n: text, code and math source, with a
// line break read as a space.
func nodeText(n Node) string {
	var sb strings.Builder
	var visit func(Node)
	visit = func(n Node) {
		if n.Type == "lineBreak" {
			sb.WriteString(" ")
		}
		sb.WriteString(n.Text)
		for _, c := range n.Children {
			visit(c)
		}
	}
	visit(n)
	return sb.String()
}

// headingSlug lowercases s and keeps its letters and digits — in any
// script, so a Chinese heading keeps its characters rather than becoming
// empty — turning every run of anything else into one "-". A heading with
// no letters or digits at all becomes "section".
func headingSlug(s string) string {
	var sb strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if dash && sb.Len() > 0 {
				sb.WriteByte('-')
			}
			dash = false
			sb.WriteRune(r)
		} else {
			dash = true
		}
	}
	if sb.Len() == 0 {
		return "section"
	}
	return sb.String()
}
