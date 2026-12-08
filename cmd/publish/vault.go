package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// findVaultRoot walks up from dir to the nearest directory containing an
// .obsidian folder — the vault root, the scope Obsidian itself resolves
// `![[name]]` against. ok is false if dir isn't inside a vault.
func findVaultRoot(dir string) (root string, ok bool) {
	for {
		if info, err := os.Stat(filepath.Join(dir, ".obsidian")); err == nil && info.IsDir() {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// indexFiles maps each file name under root to every path it occurs at.
// Hidden directories (.obsidian, .git, .trash) are skipped: nothing in
// them is a note's attachment.
func indexFiles(root string) (map[string][]string, error) {
	index := map[string][]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		index[d.Name()] = append(index[d.Name()], path)
		return nil
	})
	return index, err
}

// resolveImage finds the file an embedded image name refers to, the way
// Obsidian does for `![[name]]`: by file name anywhere in the vault. If
// several files share the name, the one next to the note wins; otherwise
// it's ambiguous and an error, rather than a guess that could publish the
// wrong picture. An exact name match is preferred over a case-insensitive
// one.
func resolveImage(index map[string][]string, name, noteDir string) (string, error) {
	candidates := index[name]
	if len(candidates) == 0 {
		for indexed, paths := range index {
			if strings.EqualFold(indexed, name) {
				candidates = append(candidates, paths...)
			}
		}
	}

	switch len(candidates) {
	case 0:
		return "", fmt.Errorf("%s: not found anywhere in the vault", name)
	case 1:
		return candidates[0], nil
	}
	for _, c := range candidates {
		if filepath.Dir(c) == noteDir {
			return c, nil
		}
	}
	sorted := append([]string(nil), candidates...)
	sort.Strings(sorted)
	return "", fmt.Errorf("%s: ambiguous, the vault has several files with this name:\n    %s",
		name, strings.Join(sorted, "\n    "))
}
