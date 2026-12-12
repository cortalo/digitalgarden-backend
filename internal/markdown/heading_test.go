package markdown

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHeadingSlug(t *testing.T) {
	cases := map[string]string{
		"Channel Simulations":      "channel-simulations",
		"  1.2 S-Parameters (dB) ": "1-2-s-parameters-db",
		"信道 仿真":                    "信道-仿真",
		"C++ & Go!":                "c-go",
		"!!!":                      "section",
		"$\\alpha$ and `x_y`":      "alpha-and-x-y",
	}
	for in, want := range cases {
		assert.Equal(t, want, headingSlug(in), in)
	}
}

func TestParse_HeadingIDs(t *testing.T) {
	src := "# Intro\n\ntext\n\n## Setup *fast*\n\n## Setup fast\n\n- item\n\n### Intro\n\n## Intro\n"

	var ids []string
	walk(Parse([]byte(src)), func(n Node) {
		if n.Type == "heading" {
			ids = append(ids, n.ID)
		}
	})

	assert.Equal(t, []string{"intro", "setup-fast", "setup-fast-1", "intro-1", "intro-2"}, ids)
}
