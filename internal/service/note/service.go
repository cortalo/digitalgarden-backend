package note

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path"
	"strings"

	"github.com/Cortalo/digitalgarden-backend/internal/domain/attachment"
	"github.com/Cortalo/digitalgarden-backend/internal/domain/note"
	"github.com/Cortalo/digitalgarden-backend/internal/markdown"
	userservice "github.com/Cortalo/digitalgarden-backend/internal/service/user"
)

// Repository is the port this service needs from persistence. infra/
// postgres.Store satisfies it implicitly — nothing there imports this
// package.
type Repository interface {
	GetNoteBySlug(ctx context.Context, slug string) (note.Note, error)
	ListNotes(ctx context.Context, limit int32) ([]note.Note, error)
	CreateNote(ctx context.Context, n note.Note) (note.Note, error)
	UpdateNote(ctx context.Context, n note.Note) (note.Note, error)
	DeleteNote(ctx context.Context, id int64) error
	ListNoteAttachments(ctx context.Context, noteID int64) ([]note.Attachment, error)
	ListAllNoteSlugs(ctx context.Context) ([]string, error)
}

// AttachmentFinder looks up which files a user has actually uploaded —
// the check that a note's embedded images point at real objects before
// it's published. *attachmentservice.Service satisfies this implicitly.
type AttachmentFinder interface {
	Find(ctx context.Context, userID int64, sha256s []string) (map[string]attachment.Attachment, error)
}

// AuthorFinder resolves the display name to snapshot onto a note at
// publish time — see note.Note.AuthorName. *userservice.Service satisfies
// this implicitly.
type AuthorFinder interface {
	Get(ctx context.Context, id int64) (userservice.User, error)
}

// Searcher is a second, independent port — a keyword-searchable index that
// mirrors a subset of what's in Postgres (title, author name, excerpt, raw
// content). Postgres remains the sole source of truth (see Repository);
// this index only exists to answer "find by keyword" queries.
type Searcher interface {
	Search(ctx context.Context, keyword string, limit int32) ([]note.SearchHit, error)
}

type Service struct {
	repo        Repository
	authors     AuthorFinder
	attachments AttachmentFinder
	search      Searcher

	// onNoteIndexed and onNoteDeleted are optional side effects fired
	// after a successful write — kept in sync from Publish/Update/Delete,
	// not treated as authoritative. A failed callback is logged and
	// swallowed, never turned into a failed publish/update/delete: the
	// backing index is a derived, rebuildable cache (see CLAUDE.md). Nil
	// is valid and simply means "no such side effect wired up".
	onNoteIndexed func(ctx context.Context, n note.Note) error
	onNoteDeleted func(ctx context.Context, id int64) error
}

func NewService(repo Repository, authors AuthorFinder, attachments AttachmentFinder, search Searcher, onNoteIndexed func(ctx context.Context, n note.Note) error, onNoteDeleted func(ctx context.Context, id int64) error) *Service {
	return &Service{repo: repo, authors: authors, attachments: attachments, search: search, onNoteIndexed: onNoteIndexed, onNoteDeleted: onNoteDeleted}
}

// parse turns markdownSource into its tree with every embedded local image
// resolved to its uploaded file's URL, and returns the attachment links
// that resolution used, to be stored alongside the note.
//
// supplied is what the caller sent, by file name; previous is what the
// note's images resolved to last time (nil for a new note). A supplied
// link wins over a previous one for the same file name. Falling back to
// previous is what lets a note be edited without re-sending its images —
// e.g. fixing a typo from the website, which knows nothing about
// attachments. Links the markdown no longer embeds are dropped.
//
// When strict, any embedded image that can't be resolved — never
// supplied, or supplied with a hash this user never uploaded — fails the
// whole call with a *note.MissingAttachmentsError naming every such file,
// rather than publishing the note with a broken or text-only image. When
// not strict (Reparse), such an image just stays its original text, as it
// was before image support existed.
func (s *Service) parse(ctx context.Context, authorUserID int64, markdownSource string, supplied, previous []note.Attachment, strict bool) (markdown.Node, []note.Attachment, error) {
	source := []byte(markdownSource)
	refs := markdown.ImageRefs(source)
	if len(refs) == 0 {
		return markdown.Parse(source), nil, nil
	}

	byName := map[string]string{}
	for _, a := range previous {
		byName[a.Filename] = a.SHA256
	}
	for _, a := range supplied {
		// The markdown refers to images by file name alone (see
		// markdown.ImageRefs), so a caller's vault path is dropped too.
		byName[path.Base(a.Filename)] = a.SHA256
	}

	var hashes []string
	for _, ref := range refs {
		if h, ok := byName[ref]; ok {
			hashes = append(hashes, h)
		}
	}
	uploaded, err := s.attachments.Find(ctx, authorUserID, hashes)
	if err != nil {
		return markdown.Node{}, nil, fmt.Errorf("find attachments: %w", err)
	}

	images := map[string]string{}
	var links []note.Attachment
	var missing []string
	for _, ref := range refs {
		a, ok := uploaded[byName[ref]]
		if !ok {
			missing = append(missing, ref)
			continue
		}
		images[ref] = a.URL
		links = append(links, note.Attachment{Filename: ref, SHA256: a.SHA256})
	}
	if strict && len(missing) > 0 {
		return markdown.Node{}, nil, &note.MissingAttachmentsError{Filenames: missing}
	}

	return markdown.ParseWithImages(source, images), links, nil
}

// Get returns a single published note by slug.
func (s *Service) Get(ctx context.Context, slug string) (note.Note, error) {
	return s.repo.GetNoteBySlug(ctx, slug)
}

// defaultFeedLimit is how many notes the public feed returns when the
// caller doesn't ask for a specific amount.
const defaultFeedLimit = 20

// List returns the most recently published notes for the public feed. A
// non-positive limit falls back to defaultFeedLimit rather than being
// treated as an error — unlike the repository's own limit check, "no
// preference" is a normal, expected caller state here (e.g. an
// unparsed/absent query param), not a bug.
func (s *Service) List(ctx context.Context, limit int32) ([]note.Note, error) {
	if limit <= 0 {
		limit = defaultFeedLimit
	}
	return s.repo.ListNotes(ctx, limit)
}

// maxSlugAttempts bounds how many suffixed candidates Publish tries
// before giving up — a handful of published notes sharing the same title
// is expected; hundreds sharing one is almost certainly a caller bug, not
// a case worth looping over indefinitely for.
const maxSlugAttempts = 20

// Publish parses markdownSource into a tree, snapshots the author's
// current display name, and stores the result. Each local image the
// markdown embeds must be covered by attachments (file name -> uploaded
// file's hash) — see parse.
//
// slugOverride and excerptOverride are the caller's (optional) explicit
// choices — an empty string means "derive it" for each independently:
// slug falls back to Slugify(title), excerpt to ExcerptFrom(tree). A
// non-empty slugOverride is still re-run through Slugify (never trust
// client input to already be URL-safe) and still goes through the same
// collision-retry loop as a derived slug — a user-chosen slug that
// collides gets the same "-2" suffix treatment, not a hard error.
func (s *Service) Publish(ctx context.Context, authorUserID int64, title, markdownSource, slugOverride, excerptOverride string, tags []string, attachments []note.Attachment) (note.Note, error) {
	author, err := s.authors.Get(ctx, authorUserID)
	if err != nil {
		return note.Note{}, fmt.Errorf("get author: %w", err)
	}

	tree, links, err := s.parse(ctx, authorUserID, markdownSource, attachments, nil, true)
	if err != nil {
		return note.Note{}, err
	}
	if tags == nil {
		tags = []string{}
	}

	excerpt := strings.TrimSpace(excerptOverride)
	if excerpt == "" {
		excerpt = note.ExcerptFrom(tree)
	}

	n := note.Note{
		Title:        title,
		AuthorUserID: authorUserID,
		AuthorName:   author.Name,
		RawMarkdown:  markdownSource,
		ParsedTree:   tree,
		Excerpt:      excerpt,
		Tags:         tags,
		Attachments:  links,
	}

	base := note.Slugify(title)
	if override := strings.TrimSpace(slugOverride); override != "" {
		base = note.Slugify(override)
	}
	for attempt := 0; attempt < maxSlugAttempts; attempt++ {
		n.Slug = base
		if attempt > 0 {
			n.Slug = fmt.Sprintf("%s-%d", base, attempt+1)
		}

		created, err := s.repo.CreateNote(ctx, n)
		if err == nil {
			if s.onNoteIndexed != nil {
				if err := s.onNoteIndexed(ctx, created); err != nil {
					log.Printf("note: index note %d: %v", created.ID, err)
				}
			}
			return created, nil
		}
		if !errors.Is(err, note.ErrSlugTaken) {
			return note.Note{}, err
		}
	}

	return note.Note{}, fmt.Errorf("publish: no unique slug found for %q after %d attempts", title, maxSlugAttempts)
}

// Update overwrites an existing note in place — no version history (see
// CLAUDE.md's scope for this feature). currentSlug identifies which note
// to edit; only its author (authorUserID) may do so, checked via
// IsOwnedBy before any write.
//
// Unlike Publish, slugOverride only changes the slug if explicitly
// non-empty — omitting it keeps the existing slug, so editing a note's
// title never silently breaks a link to it. A non-empty slugOverride is
// still re-run through Slugify, but unlike Publish, a collision is
// surfaced immediately as note.ErrSlugTaken rather than retried with a
// suffix: this slug is an explicit caller choice, not an auto-derived
// one, so silently renaming it out from under the caller would be
// surprising.
//
// attachments covers the markdown's embedded local images the same way as
// in Publish, except that an image omitted from it keeps resolving to
// whatever it resolved to before (see parse).
func (s *Service) Update(ctx context.Context, authorUserID int64, currentSlug, title, markdownSource, slugOverride, excerptOverride string, tags []string, attachments []note.Attachment) (note.Note, error) {
	existing, err := s.repo.GetNoteBySlug(ctx, currentSlug)
	if err != nil {
		return note.Note{}, err
	}
	if !existing.IsOwnedBy(authorUserID) {
		return note.Note{}, note.ErrForbidden
	}

	previous, err := s.repo.ListNoteAttachments(ctx, existing.ID)
	if err != nil {
		return note.Note{}, err
	}
	tree, links, err := s.parse(ctx, authorUserID, markdownSource, attachments, previous, true)
	if err != nil {
		return note.Note{}, err
	}
	if tags == nil {
		tags = []string{}
	}

	excerpt := strings.TrimSpace(excerptOverride)
	if excerpt == "" {
		excerpt = note.ExcerptFrom(tree)
	}

	slug := existing.Slug
	if override := strings.TrimSpace(slugOverride); override != "" {
		slug = note.Slugify(override)
	}

	n := note.Note{
		ID:           existing.ID,
		Title:        title,
		Slug:         slug,
		AuthorUserID: existing.AuthorUserID,
		AuthorName:   existing.AuthorName,
		RawMarkdown:  markdownSource,
		ParsedTree:   tree,
		Excerpt:      excerpt,
		Tags:         tags,
		PublishedAt:  existing.PublishedAt,
		Attachments:  links,
	}

	updated, err := s.repo.UpdateNote(ctx, n)
	if err != nil {
		return note.Note{}, err
	}

	if s.onNoteIndexed != nil {
		if err := s.onNoteIndexed(ctx, updated); err != nil {
			log.Printf("note: index note %d: %v", updated.ID, err)
		}
	}

	return updated, nil
}

// ListAllSlugs returns every note's slug — for maintenance jobs like
// cmd/reparse that have to visit every note, not for serving requests.
func (s *Service) ListAllSlugs(ctx context.Context) ([]string, error) {
	return s.repo.ListAllNoteSlugs(ctx)
}

// Reparse regenerates a stored note's parsed tree from its raw markdown
// with the current parser, reporting whether anything changed. Nothing is
// written unless apply is set.
//
// parsed_tree is a cache computed at publish time (see CLAUDE.md), so
// every parser change leaves already-published notes rendering the old
// way until they're republished; this is the fix, run over every note by
// cmd/reparse. Images resolve the way they did when the note was last
// written (its stored attachment links). An image with no link stays its
// original text instead of failing, since such a note was published
// before it could have had one.
//
// The excerpt is regenerated only if it was derived in the first place
// (it still equals what ExcerptFrom gives for the stored tree); one the
// author typed in is kept. Title, slug, tags and published_at are never
// touched.
func (s *Service) Reparse(ctx context.Context, slug string, apply bool) (bool, error) {
	existing, err := s.repo.GetNoteBySlug(ctx, slug)
	if err != nil {
		return false, err
	}
	previous, err := s.repo.ListNoteAttachments(ctx, existing.ID)
	if err != nil {
		return false, err
	}
	tree, links, err := s.parse(ctx, existing.AuthorUserID, existing.RawMarkdown, nil, previous, false)
	if err != nil {
		return false, err
	}

	excerpt := existing.Excerpt
	if excerpt == note.ExcerptFrom(existing.ParsedTree) {
		excerpt = note.ExcerptFrom(tree)
	}

	// Compared as JSON, since that's what's stored and served: two trees
	// that serialize the same are the same to every reader.
	oldJSON, err := json.Marshal(existing.ParsedTree)
	if err != nil {
		return false, err
	}
	newJSON, err := json.Marshal(tree)
	if err != nil {
		return false, err
	}
	if bytes.Equal(oldJSON, newJSON) && excerpt == existing.Excerpt {
		return false, nil
	}
	if !apply {
		return true, nil
	}

	n := existing
	n.ParsedTree = tree
	n.Excerpt = excerpt
	n.Attachments = links
	updated, err := s.repo.UpdateNote(ctx, n)
	if err != nil {
		return false, err
	}
	if s.onNoteIndexed != nil {
		if err := s.onNoteIndexed(ctx, updated); err != nil {
			log.Printf("note: index note %d: %v", updated.ID, err)
		}
	}
	return true, nil
}

// Delete removes a note outright — no soft-delete flag (see CLAUDE.md's
// scope). Only the note's author may delete it, checked the same way as
// Update.
func (s *Service) Delete(ctx context.Context, authorUserID int64, slug string) error {
	existing, err := s.repo.GetNoteBySlug(ctx, slug)
	if err != nil {
		return err
	}
	if !existing.IsOwnedBy(authorUserID) {
		return note.ErrForbidden
	}

	if err := s.repo.DeleteNote(ctx, existing.ID); err != nil {
		return err
	}

	if s.onNoteDeleted != nil {
		if err := s.onNoteDeleted(ctx, existing.ID); err != nil {
			log.Printf("note: delete note %d from index: %v", existing.ID, err)
		}
	}

	return nil
}

// defaultSearchLimit is how many search hits are returned when the caller
// doesn't ask for a specific amount — mirrors List's defaultFeedLimit.
const defaultSearchLimit = 20

// Search returns up to limit notes matching keyword, most relevant first,
// each with the snippets showing where it matched.
func (s *Service) Search(ctx context.Context, keyword string, limit int32) ([]note.SearchHit, error) {
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	return s.search.Search(ctx, keyword, limit)
}
