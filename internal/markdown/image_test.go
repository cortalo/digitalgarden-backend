package markdown

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// imageMarkdown mirrors the fixture note "Image Test/Image Test.md" in the
// vault: every embed syntax the feature supports, plus the near-misses
// that must stay plain text.
const imageMarkdown = `![[test-gradient.png]]

![[attachments/test-checker.jpg|300]]

![A gradient|120](test%20gradient.png)

![remote](https://example.com/pic.png)

Text before ![[test-gradient.png|a gradient|80x40]] and after.

[[Some Note]] and [[Some Note#Heading|alias]] and ![[Other Note]] and ![[paper.pdf]] and ![[missing.png]].
`

var imageURLs = map[string]string{
	"test-gradient.png": "https://cdn.example/gradient.png",
	"test-checker.jpg":  "https://cdn.example/checker.jpg",
	"test gradient.png": "https://cdn.example/gradient-spaced.png",
}

func TestImageRefs(t *testing.T) {
	// Deduplicated, in order of first appearance, by file name only
	// (a vault path is dropped), URL-decoded; external images, non-image
	// embeds and plain wikilinks aren't refs.
	assert.Equal(t,
		[]string{"test-gradient.png", "test-checker.jpg", "test gradient.png", "missing.png"},
		ImageRefs([]byte(imageMarkdown)))
}

func TestParseWithImages(t *testing.T) {
	got := ParseWithImages([]byte(imageMarkdown), imageURLs)

	require.Len(t, got.Children, 6)
	para := func(i int) []Node {
		require.Equal(t, "paragraph", got.Children[i].Type)
		return got.Children[i].Children
	}

	assert.Equal(t, []Node{{Type: "image", Src: "https://cdn.example/gradient.png"}}, para(0))
	assert.Equal(t, []Node{{Type: "image", Src: "https://cdn.example/checker.jpg", Width: 300}}, para(1))
	assert.Equal(t, []Node{{Type: "image", Src: "https://cdn.example/gradient-spaced.png", Alt: "A gradient", Width: 120}}, para(2))
	assert.Equal(t, []Node{{Type: "image", Src: "https://example.com/pic.png", Alt: "remote"}}, para(3))
	assert.Equal(t, []Node{
		{Type: "text", Text: "Text before "},
		{Type: "image", Src: "https://cdn.example/gradient.png", Alt: "a gradient", Width: 80},
		{Type: "text", Text: " and after."},
	}, para(4))

	// Everything unsupported stays visible as its original syntax.
	var sb []string
	for _, n := range para(5) {
		require.Equal(t, "text", n.Type, "unexpected node %+v", n)
		sb = append(sb, n.Text)
	}
	assert.Equal(t,
		"[[Some Note]] and [[Some Note#Heading|alias]] and ![[Other Note]] and ![[paper.pdf]] and ![[missing.png]].",
		strings.Join(sb, ""))

	out, err := json.MarshalIndent(got, "", "  ")
	require.NoError(t, err)
	t.Logf("parsed tree:\n%s", out)
}

// With no URLs at all, every local image falls back to its original
// syntax, and the internal resolution fields never reach the JSON.
func TestParse_LocalImagesWithoutURLsStayText(t *testing.T) {
	got := Parse([]byte("![[test-gradient.png|300]]\n\n![alt](x.png)\n"))

	assert.Equal(t, []Node{{Type: "text", Text: "![[test-gradient.png|300]]"}}, got.Children[0].Children)
	assert.Equal(t, []Node{{Type: "text", Text: "![alt](x.png)"}}, got.Children[1].Children)

	out, err := json.Marshal(got)
	require.NoError(t, err)
	assert.NotContains(t, string(out), "imageRef")
}

func TestSplitImageLabel(t *testing.T) {
	cases := []struct {
		label string
		alt   string
		width int
	}{
		{"300", "", 300},
		{"300x200", "", 300},
		{"a chart", "a chart", 0},
		{"a chart|300", "a chart", 300},
		{"a|b", "a|b", 0},
		{"", "", 0},
	}
	for _, tc := range cases {
		alt, width := splitImageLabel(tc.label)
		assert.Equal(t, tc.alt, alt, tc.label)
		assert.Equal(t, tc.width, width, tc.label)
	}
}
