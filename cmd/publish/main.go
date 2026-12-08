// Command publish publishes one Obsidian note, with the images it
// embeds, to digitalgarden — the whole flow the website's upload form
// can't do, since a browser can't read the vault around the note.
//
//	go run ./cmd/publish "/path/to/vault/Some Folder/My Note.md"
//
// It finds the vault (the nearest folder above the note containing
// .obsidian), finds every local image the note embeds the same way the
// server will (`![[x.png]]`, `![[x.png|300]]`, `![alt](x.png)`, matched by
// file name anywhere in the vault, like Obsidian), uploads each one, and
// publishes the note with them. If you've already published a note at
// the same slug, it's updated in place instead; its tags are kept.
//
// The title is the file name without .md, and the slug is derived from
// it — both the same as the website's upload form; -title and -slug
// override them. The excerpt is derived from the first paragraph unless
// -excerpt is given (on every run: an update re-derives it too).
//
// Authentication uses the same token the website uses. While logged in
// on the site, open <site>/api/auth/session and copy "backendToken", then
// either export it as GARDEN_TOKEN or save it to ~/.config/garden/token.
// It's valid for 7 days from when you logged in on the site.
package main

import (
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Cortalo/digitalgarden-backend/internal/domain/note"
	"github.com/Cortalo/digitalgarden-backend/internal/markdown"
)

const (
	defaultAPI  = "https://digitalgarden-backend.vercel.app"
	defaultSite = "https://digitalgarden-frontend.vercel.app"
)

func main() {
	title := flag.String("title", "", "note title (default: the file name without .md)")
	slug := flag.String("slug", "", "note slug (default: derived from the title)")
	excerpt := flag.String("excerpt", "", "feed preview text (default: derived from the first paragraph)")
	dryRun := flag.Bool("dry-run", false, "show what would be uploaded and published, without doing it")
	api := flag.String("api", envOr("GARDEN_API", defaultAPI), "backend base URL (env GARDEN_API)")
	site := flag.String("site", envOr("GARDEN_SITE", defaultSite), "frontend base URL (env GARDEN_SITE)")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: publish [flags] <note.md>\n\n")
		fmt.Fprintf(os.Stderr, "Token: export GARDEN_TOKEN, or save it to ~/.config/garden/token. Get it by\n")
		fmt.Fprintf(os.Stderr, "opening %s/api/auth/session while logged in and copying \"backendToken\".\n\n", *site)
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}

	if err := run(flag.Arg(0), *title, *slug, *excerpt, *dryRun, strings.TrimSuffix(*api, "/"), strings.TrimSuffix(*site, "/")); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(notePath, title, slug, excerpt string, dryRun bool, api, site string) error {
	notePath, err := filepath.Abs(notePath)
	if err != nil {
		return err
	}
	source, err := os.ReadFile(notePath)
	if err != nil {
		return err
	}
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(notePath), filepath.Ext(notePath))
	}
	if slug == "" {
		slug = title
	}
	slug = note.Slugify(slug)
	if slug == "" {
		return fmt.Errorf("can't derive a slug from %q; pass -slug", title)
	}

	token, err := loadToken()
	if err != nil {
		return err
	}
	me, expires, err := tokenUserID(token)
	if err != nil {
		return fmt.Errorf("token: %w", err)
	}
	if time.Now().After(expires) {
		return fmt.Errorf("token expired on %s; log in on the site again and copy a fresh backendToken from %s/api/auth/session",
			expires.Format("Jan 2 15:04"), site)
	}
	c := &client{api: api, site: site, token: token, http: &http.Client{Timeout: 60 * time.Second}}

	// Images: the same file names the server will ask for.
	refs := markdown.ImageRefs(source)
	images := map[string]string{} // ref -> path on disk
	if len(refs) > 0 {
		root, ok := findVaultRoot(filepath.Dir(notePath))
		if !ok {
			return fmt.Errorf("the note embeds images but isn't inside an Obsidian vault (no .obsidian folder above it)")
		}
		index, err := indexFiles(root)
		if err != nil {
			return fmt.Errorf("scan vault: %w", err)
		}
		var problems []string
		for _, ref := range refs {
			path, err := resolveImage(index, ref, filepath.Dir(notePath))
			if err != nil {
				problems = append(problems, err.Error())
				continue
			}
			images[ref] = path
		}
		if len(problems) > 0 {
			return fmt.Errorf("can't find every embedded image:\n  %s", strings.Join(problems, "\n  "))
		}
		fmt.Printf("vault: %s\n", root)
	}

	existing, err := c.getNote(slug)
	if err != nil {
		return fmt.Errorf("check for an existing note: %w", err)
	}
	if existing != nil && existing.AuthorUserID != me {
		return fmt.Errorf("the slug %q is already taken by another author's note; pass a different -slug", slug)
	}
	action := "publish new note"
	if existing != nil {
		action = "update existing note"
	}
	fmt.Printf("%s %q at /notes/%s\n", action, title, slug)

	var attachments []attachmentRef
	for _, ref := range refs {
		rel, _ := filepath.Rel(filepath.Dir(notePath), images[ref])
		if dryRun {
			fmt.Printf("  would upload %s  (%s)\n", ref, rel)
			continue
		}
		sha, err := c.upload(images[ref])
		if err != nil {
			return fmt.Errorf("upload %s: %w", rel, err)
		}
		fmt.Printf("  uploaded %s  (%s)\n", ref, rel)
		attachments = append(attachments, attachmentRef{Filename: ref, SHA256: sha})
	}
	if dryRun {
		fmt.Println("dry run: nothing uploaded or published")
		return nil
	}

	payload := notePayload{
		Title:       title,
		Markdown:    string(source),
		Excerpt:     excerpt,
		Tags:        []string{},
		Attachments: attachments,
	}
	updateSlug := ""
	if existing != nil {
		updateSlug = existing.Slug
		payload.Tags = existing.Tags
	} else {
		payload.Slug = slug
	}
	saved, err := c.save(payload, updateSlug)
	if err != nil {
		var e *apiError
		if errors.As(err, &e) && len(e.Missing) > 0 {
			return fmt.Errorf("the server is missing images: %s", strings.Join(e.Missing, ", "))
		}
		return err
	}

	url := site + "/notes/" + saved
	if err := c.refreshPage(saved); err != nil {
		fmt.Printf("done: %s\n(couldn't refresh the page's cache: %v — click Refresh on the page if it shows the old version)\n", url, err)
		return nil
	}
	fmt.Printf("done: %s\n", url)
	return nil
}

// loadToken reads the backend token from GARDEN_TOKEN, falling back to
// ~/.config/garden/token.
func loadToken() (string, error) {
	if t := strings.TrimSpace(os.Getenv("GARDEN_TOKEN")); t != "" {
		return t, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(home, ".config", "garden", "token")
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("no token: set GARDEN_TOKEN or save one to %s (see -help)", path)
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
