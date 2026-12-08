package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// makeVault creates files (paths relative to a new vault root, which gets
// an .obsidian folder) and returns the root.
func makeVault(t *testing.T, files ...string) string {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".obsidian"), 0o755))
	for _, f := range files {
		p := filepath.Join(root, f)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte("data:"+f), 0o644))
	}
	return root
}

func TestFindVaultRoot(t *testing.T) {
	root := makeVault(t, "a/b/note.md")

	got, ok := findVaultRoot(filepath.Join(root, "a", "b"))
	assert.True(t, ok)
	assert.Equal(t, root, got)

	_, ok = findVaultRoot(t.TempDir())
	assert.False(t, ok)
}

func TestResolveImage(t *testing.T) {
	root := makeVault(t,
		"notes/note.md",
		"notes/here.png",
		"attachments/elsewhere.jpg",
		"notes/dup.png", "other/dup.png",
		"x/twice.png", "y/twice.png",
		"Mixed Case.PNG",
		".trash/hidden.png",
	)
	index, err := indexFiles(root)
	require.NoError(t, err)
	noteDir := filepath.Join(root, "notes")

	cases := []struct {
		ref, want, wantErr string
	}{
		{ref: "here.png", want: "notes/here.png"},
		{ref: "elsewhere.jpg", want: "attachments/elsewhere.jpg"},
		// Same name twice: the copy next to the note wins...
		{ref: "dup.png", want: "notes/dup.png"},
		// ...and with no copy there, it's an error, not a guess.
		{ref: "twice.png", wantErr: "ambiguous"},
		{ref: "mixed case.png", want: "Mixed Case.PNG"},
		{ref: "hidden.png", wantErr: "not found"},
		{ref: "nope.png", wantErr: "not found"},
	}
	for _, tc := range cases {
		got, err := resolveImage(index, tc.ref, noteDir)
		if tc.wantErr != "" {
			assert.ErrorContains(t, err, tc.wantErr, tc.ref)
			continue
		}
		require.NoError(t, err, tc.ref)
		assert.Equal(t, filepath.Join(root, tc.want), got, tc.ref)
	}
}
