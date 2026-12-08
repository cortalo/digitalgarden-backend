package markdown

import (
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/yuin/goldmark/ast"
	"go.abhg.dev/goldmark/wikilink"
)

// imageExtensions are the file types an embed is treated as an image for.
// It matches what the attachment upload accepts (see
// domain/attachment.extensions): an embed of anything else couldn't be
// uploaded, so it isn't asked for. SVG files are left out for the same
// reason the upload rejects them.
var imageExtensions = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".gif":  true,
	".webp": true,
}

func isImageFile(name string) bool {
	return imageExtensions[strings.ToLower(path.Ext(name))]
}

// imageSize matches Obsidian's image-size suffix: `300` or `300x200`.
// Only the width is kept; the browser derives the height from the image's
// own aspect ratio.
var imageSize = regexp.MustCompile(`^\s*(\d+)(?:x\d+)?\s*$`)

// splitImageLabel splits the text after an image's file name — the
// `|...` part of `![[x.png|...]]`, or the alt text of `![...](x.png)` —
// into alt text and width. Obsidian treats a trailing `|300` or
// `|300x200` as a size in both syntaxes, and anything else as alt text:
// `![[x.png|300]]`, `![[x.png|a chart]]`, `![[x.png|a chart|300]]`,
// `![a chart|300](x.png)`.
func splitImageLabel(label string) (alt string, width int) {
	parts := strings.Split(label, "|")
	if m := imageSize.FindStringSubmatch(parts[len(parts)-1]); m != nil {
		width, _ = strconv.Atoi(m[1])
		parts = parts[:len(parts)-1]
	}
	return strings.TrimSpace(strings.Join(parts, "|")), width
}

// wikilinkNode converts Obsidian's `[[...]]` / `![[...]]`.
//
// Only an embed of an image file becomes its own node. Everything else —
// a plain `[[note]]` link, an embed of another note or a PDF — is not
// supported yet and stays exactly as visible as before the wikilink
// parser existed: its original syntax, as a single text node. ("unknown"
// would be the usual fallback, but the frontend renders an unknown node as
// an "[unsupported node]" marker, which would replace prose that used to
// read fine with an error.)
func wikilinkNode(w *wikilink.Node, source []byte) Node {
	target := string(w.Target)
	full := target
	if len(w.Fragment) > 0 {
		full += "#" + string(w.Fragment)
	}
	// The parser stores the text after `|` as the node's child; with no
	// `|`, that child is the whole inner text again.
	label := inlineText(w, source)
	hasLabel := label != full

	raw := "[[" + full
	if hasLabel {
		raw += "|" + label
	}
	raw += "]]"

	if !w.Embed {
		return Node{Type: "text", Text: raw}
	}
	raw = "!" + raw
	if !isImageFile(target) {
		return Node{Type: "text", Text: raw}
	}

	n := Node{Type: "image", imageRef: path.Base(target), imageRaw: raw}
	if hasLabel {
		n.Alt, n.Width = splitImageLabel(label)
	}
	return n
}

// imageNode converts a standard markdown image, `![alt](destination)`.
// An http(s) destination is external and kept as the Src as-is. Anything
// else is a local file, resolved by its file name alone (see
// resolveImages) — Obsidian writes these as paths relative to the note or
// the vault, URL-encoded when they contain spaces.
func imageNode(img *ast.Image, source []byte) Node {
	label := plainText(img, source)
	alt, width := splitImageLabel(label)
	dest := string(img.Destination)

	if lower := strings.ToLower(dest); strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return Node{Type: "image", Src: dest, Alt: alt, Width: width}
	}

	raw := "![" + label + "](" + dest + ")"
	name := dest
	if unescaped, err := url.PathUnescape(dest); err == nil {
		name = unescaped
	}
	// Another scheme (data:, file:, obsidian:, ...) or a non-image file
	// isn't something an uploaded attachment can stand in for.
	if u, err := url.Parse(name); err != nil || u.Scheme != "" || !isImageFile(name) {
		return Node{Type: "text", Text: raw}
	}

	return Node{Type: "image", Alt: alt, Width: width, imageRef: path.Base(name), imageRaw: raw}
}

// plainText concatenates all text under n, at any depth — an image's alt
// text can itself contain inline markup (`![**bold** alt](x.png)`), which
// has no meaning as alt text, so only its words are kept.
func plainText(n ast.Node, source []byte) string {
	var sb strings.Builder
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if t, ok := c.(*ast.Text); ok && entering {
			sb.Write(t.Segment.Value(source))
		}
		return ast.WalkContinue, nil
	})
	return sb.String()
}

// resolveImages points every local "image" node under n at its URL from
// images, or turns it back into its original syntax as plain text if its
// file name isn't there.
func resolveImages(n *Node, images map[string]string) {
	for i := range n.Children {
		c := &n.Children[i]
		if c.Type == "image" && c.imageRef != "" {
			if src, ok := images[c.imageRef]; ok {
				c.Src = src
				c.imageRef, c.imageRaw = "", ""
			} else {
				*c = Node{Type: "text", Text: c.imageRaw}
			}
		}
		resolveImages(c, images)
	}
}
