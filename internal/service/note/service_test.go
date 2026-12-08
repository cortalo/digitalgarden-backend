package note

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/Cortalo/digitalgarden-backend/internal/domain/attachment"
	"github.com/Cortalo/digitalgarden-backend/internal/domain/note"
	"github.com/Cortalo/digitalgarden-backend/internal/markdown"
	userservice "github.com/Cortalo/digitalgarden-backend/internal/service/user"
)

// mockRepository implements Repository.
type mockRepository struct {
	mock.Mock
}

func (m *mockRepository) GetNoteBySlug(ctx context.Context, slug string) (note.Note, error) {
	args := m.Called(ctx, slug)
	n, _ := args.Get(0).(note.Note)
	return n, args.Error(1)
}

func (m *mockRepository) ListNotes(ctx context.Context, limit int32) ([]note.Note, error) {
	args := m.Called(ctx, limit)
	res, _ := args.Get(0).([]note.Note)
	return res, args.Error(1)
}

func (m *mockRepository) CreateNote(ctx context.Context, n note.Note) (note.Note, error) {
	args := m.Called(ctx, n)
	created, _ := args.Get(0).(note.Note)
	return created, args.Error(1)
}

func (m *mockRepository) UpdateNote(ctx context.Context, n note.Note) (note.Note, error) {
	args := m.Called(ctx, n)
	updated, _ := args.Get(0).(note.Note)
	return updated, args.Error(1)
}

func (m *mockRepository) DeleteNote(ctx context.Context, id int64) error {
	args := m.Called(ctx, id)
	return args.Error(0)
}

func (m *mockRepository) ListNoteAttachments(ctx context.Context, noteID int64) ([]note.Attachment, error) {
	args := m.Called(ctx, noteID)
	res, _ := args.Get(0).([]note.Attachment)
	return res, args.Error(1)
}

func (m *mockRepository) ListAllNoteSlugs(ctx context.Context) ([]string, error) {
	args := m.Called(ctx)
	res, _ := args.Get(0).([]string)
	return res, args.Error(1)
}

// mockAttachmentFinder implements AttachmentFinder.
type mockAttachmentFinder struct {
	mock.Mock
}

func (m *mockAttachmentFinder) Find(ctx context.Context, userID int64, sha256s []string) (map[string]attachment.Attachment, error) {
	args := m.Called(ctx, userID, sha256s)
	res, _ := args.Get(0).(map[string]attachment.Attachment)
	return res, args.Error(1)
}

// mockAuthorFinder implements AuthorFinder.
type mockAuthorFinder struct {
	mock.Mock
}

func (m *mockAuthorFinder) Get(ctx context.Context, id int64) (userservice.User, error) {
	args := m.Called(ctx, id)
	u, _ := args.Get(0).(userservice.User)
	return u, args.Error(1)
}

// mockSearchIndex implements Searcher (its Search method) and additionally
// provides IndexNote/DeleteNote so newTestService can pass them as the
// onNoteIndexed/onNoteDeleted callbacks — same mock, no separate fake
// needed for the callback side.
type mockSearchIndex struct {
	mock.Mock
}

func (m *mockSearchIndex) IndexNote(ctx context.Context, n note.Note) error {
	args := m.Called(ctx, n)
	return args.Error(0)
}

func (m *mockSearchIndex) DeleteNote(ctx context.Context, id int64) error {
	args := m.Called(ctx, id)
	return args.Error(0)
}

func (m *mockSearchIndex) Search(ctx context.Context, keyword string, limit int32) ([]note.SearchHit, error) {
	args := m.Called(ctx, keyword, limit)
	res, _ := args.Get(0).([]note.SearchHit)
	return res, args.Error(1)
}

func newTestService(repo *mockRepository, authors *mockAuthorFinder, search *mockSearchIndex) *Service {
	return NewService(repo, authors, new(mockAttachmentFinder), search, search.IndexNote, search.DeleteNote)
}

const testMarkdown = "# A Title\n\nSome content.\n"

func TestPublish_IndexesOnSuccess(t *testing.T) {
	repo := new(mockRepository)
	authors := new(mockAuthorFinder)
	search := new(mockSearchIndex)
	svc := newTestService(repo, authors, search)

	authors.On("Get", mock.Anything, int64(7)).Return(userservice.User{ID: 7, Name: "Long"}, nil)
	created := note.Note{ID: 42, Title: "A Title", Slug: "a-title", AuthorUserID: 7, AuthorName: "Long"}
	repo.On("CreateNote", mock.Anything, mock.Anything).Return(created, nil)
	search.On("IndexNote", mock.Anything, created).Return(nil)

	got, err := svc.Publish(context.Background(), 7, "A Title", testMarkdown, "", "", nil, nil)

	require.NoError(t, err)
	assert.Equal(t, created, got)
	search.AssertCalled(t, "IndexNote", mock.Anything, created)
}

// TestPublish_ReturnsNoteWhenIndexingFails is the core best-effort
// guarantee: Postgres is already the source of truth by the time
// IndexNote runs, so a search-index hiccup must never turn a successful
// publish into a failed one.
func TestPublish_ReturnsNoteWhenIndexingFails(t *testing.T) {
	repo := new(mockRepository)
	authors := new(mockAuthorFinder)
	search := new(mockSearchIndex)
	svc := newTestService(repo, authors, search)

	authors.On("Get", mock.Anything, int64(7)).Return(userservice.User{ID: 7, Name: "Long"}, nil)
	created := note.Note{ID: 42, Title: "A Title", Slug: "a-title", AuthorUserID: 7, AuthorName: "Long"}
	repo.On("CreateNote", mock.Anything, mock.Anything).Return(created, nil)
	search.On("IndexNote", mock.Anything, created).Return(errors.New("cluster unreachable"))

	got, err := svc.Publish(context.Background(), 7, "A Title", testMarkdown, "", "", nil, nil)

	require.NoError(t, err)
	assert.Equal(t, created, got)
}

// TestPublish_SkipsIndexingWhenCallbackNil locks in the nil-callback path:
// onNoteIndexed is optional, and a nil value must be skipped rather than
// invoked — invoking a nil func would panic, which would fail this test.
func TestPublish_SkipsIndexingWhenCallbackNil(t *testing.T) {
	repo := new(mockRepository)
	authors := new(mockAuthorFinder)
	svc := NewService(repo, authors, new(mockAttachmentFinder), new(mockSearchIndex), nil, nil)

	authors.On("Get", mock.Anything, int64(7)).Return(userservice.User{ID: 7, Name: "Long"}, nil)
	created := note.Note{ID: 42, Title: "A Title", Slug: "a-title", AuthorUserID: 7, AuthorName: "Long"}
	repo.On("CreateNote", mock.Anything, mock.Anything).Return(created, nil)

	got, err := svc.Publish(context.Background(), 7, "A Title", testMarkdown, "", "", nil, nil)

	require.NoError(t, err)
	assert.Equal(t, created, got)
}

func TestUpdate_ForbiddenWhenNotOwner(t *testing.T) {
	repo := new(mockRepository)
	svc := newTestService(repo, new(mockAuthorFinder), new(mockSearchIndex))

	existing := note.Note{ID: 42, Slug: "a-title", AuthorUserID: 7}
	repo.On("GetNoteBySlug", mock.Anything, "a-title").Return(existing, nil)

	_, err := svc.Update(context.Background(), 99, "a-title", "New Title", testMarkdown, "", "", nil, nil)

	assert.ErrorIs(t, err, note.ErrForbidden)
	repo.AssertNotCalled(t, "UpdateNote", mock.Anything, mock.Anything)
}

func TestUpdate_KeepsExistingSlugWhenNotOverridden(t *testing.T) {
	repo := new(mockRepository)
	search := new(mockSearchIndex)
	svc := newTestService(repo, new(mockAuthorFinder), search)

	existing := note.Note{ID: 42, Slug: "a-title", AuthorUserID: 7, AuthorName: "Long"}
	repo.On("GetNoteBySlug", mock.Anything, "a-title").Return(existing, nil)
	repo.On("ListNoteAttachments", mock.Anything, int64(42)).Return(nil, nil)
	updated := note.Note{ID: 42, Title: "New Title", Slug: "a-title", AuthorUserID: 7, AuthorName: "Long"}
	repo.On("UpdateNote", mock.Anything, mock.MatchedBy(func(n note.Note) bool {
		return n.Slug == "a-title" && n.Title == "New Title"
	})).Return(updated, nil)
	search.On("IndexNote", mock.Anything, updated).Return(nil)

	got, err := svc.Update(context.Background(), 7, "a-title", "New Title", testMarkdown, "", "", nil, nil)

	require.NoError(t, err)
	assert.Equal(t, updated, got)
}

func TestUpdate_SlugConflictPropagatesWithoutRetry(t *testing.T) {
	repo := new(mockRepository)
	svc := newTestService(repo, new(mockAuthorFinder), new(mockSearchIndex))

	existing := note.Note{ID: 42, Slug: "a-title", AuthorUserID: 7}
	repo.On("GetNoteBySlug", mock.Anything, "a-title").Return(existing, nil)
	repo.On("ListNoteAttachments", mock.Anything, int64(42)).Return(nil, nil)
	repo.On("UpdateNote", mock.Anything, mock.Anything).Return(note.Note{}, note.ErrSlugTaken)

	_, err := svc.Update(context.Background(), 7, "a-title", "New Title", testMarkdown, "taken-slug", "", nil, nil)

	assert.ErrorIs(t, err, note.ErrSlugTaken)
	repo.AssertNumberOfCalls(t, "UpdateNote", 1)
}

func TestUpdate_ReturnsNoteWhenIndexingFails(t *testing.T) {
	repo := new(mockRepository)
	search := new(mockSearchIndex)
	svc := newTestService(repo, new(mockAuthorFinder), search)

	existing := note.Note{ID: 42, Slug: "a-title", AuthorUserID: 7}
	repo.On("GetNoteBySlug", mock.Anything, "a-title").Return(existing, nil)
	repo.On("ListNoteAttachments", mock.Anything, int64(42)).Return(nil, nil)
	updated := note.Note{ID: 42, Slug: "a-title", AuthorUserID: 7}
	repo.On("UpdateNote", mock.Anything, mock.Anything).Return(updated, nil)
	search.On("IndexNote", mock.Anything, updated).Return(errors.New("cluster unreachable"))

	got, err := svc.Update(context.Background(), 7, "a-title", "New Title", testMarkdown, "", "", nil, nil)

	require.NoError(t, err)
	assert.Equal(t, updated, got)
}

func TestDelete_ForbiddenWhenNotOwner(t *testing.T) {
	repo := new(mockRepository)
	svc := newTestService(repo, new(mockAuthorFinder), new(mockSearchIndex))

	existing := note.Note{ID: 42, Slug: "a-title", AuthorUserID: 7}
	repo.On("GetNoteBySlug", mock.Anything, "a-title").Return(existing, nil)

	err := svc.Delete(context.Background(), 99, "a-title")

	assert.ErrorIs(t, err, note.ErrForbidden)
	repo.AssertNotCalled(t, "DeleteNote", mock.Anything, mock.Anything)
}

// TestDelete_SucceedsWhenSearchIndexDeleteFails is the delete-side
// counterpart of TestPublish_ReturnsNoteWhenIndexingFails: Postgres is
// already the source of truth by the time the index cleanup runs, so a
// search-index hiccup must not turn a successful delete into a failed one.
func TestDelete_SucceedsWhenSearchIndexDeleteFails(t *testing.T) {
	repo := new(mockRepository)
	search := new(mockSearchIndex)
	svc := newTestService(repo, new(mockAuthorFinder), search)

	existing := note.Note{ID: 42, Slug: "a-title", AuthorUserID: 7}
	repo.On("GetNoteBySlug", mock.Anything, "a-title").Return(existing, nil)
	repo.On("DeleteNote", mock.Anything, int64(42)).Return(nil)
	search.On("DeleteNote", mock.Anything, int64(42)).Return(errors.New("cluster unreachable"))

	err := svc.Delete(context.Background(), 7, "a-title")

	require.NoError(t, err)
}

func TestSearch_DelegatesToSearchIndex(t *testing.T) {
	search := new(mockSearchIndex)
	svc := newTestService(new(mockRepository), new(mockAuthorFinder), search)

	want := []note.SearchHit{{Note: note.Note{ID: 1, Title: "Widget"}, Snippets: []string{"a <em>widget</em>"}}}
	search.On("Search", mock.Anything, "widget", int32(10)).Return(want, nil)

	got, err := svc.Search(context.Background(), "widget", 10)

	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestSearch_NonPositiveLimitUsesDefault(t *testing.T) {
	search := new(mockSearchIndex)
	svc := newTestService(new(mockRepository), new(mockAuthorFinder), search)

	search.On("Search", mock.Anything, "widget", int32(defaultSearchLimit)).Return([]note.SearchHit{}, nil)

	_, err := svc.Search(context.Background(), "widget", 0)

	require.NoError(t, err)
	search.AssertCalled(t, "Search", mock.Anything, "widget", int32(defaultSearchLimit))
}

func TestSearch_SearchIndexErrorPropagates(t *testing.T) {
	search := new(mockSearchIndex)
	svc := newTestService(new(mockRepository), new(mockAuthorFinder), search)

	searchErr := errors.New("cluster unreachable")
	search.On("Search", mock.Anything, "widget", int32(10)).Return(nil, searchErr)

	_, err := svc.Search(context.Background(), "widget", 10)

	assert.ErrorIs(t, err, searchErr)
}

// Attachment resolution ---------------------------------------------------

const imageMarkdown = "# Pics\n\n![[a.png]]\n\n![[b.jpg|300]]\n"

func newImageTestService() (*Service, *mockRepository, *mockAttachmentFinder) {
	repo := new(mockRepository)
	authors := new(mockAuthorFinder)
	finder := new(mockAttachmentFinder)
	authors.On("Get", mock.Anything, int64(7)).Return(userservice.User{ID: 7, Name: "Long"}, nil)
	return NewService(repo, authors, finder, new(mockSearchIndex), nil, nil), repo, finder
}

func uploaded(hashes ...string) map[string]attachment.Attachment {
	m := map[string]attachment.Attachment{}
	for _, h := range hashes {
		m[h] = attachment.Attachment{UserID: 7, SHA256: h, URL: "https://cdn.example/" + h}
	}
	return m
}

// imagesIn returns the Src of every image node in tree, in order.
func imagesIn(tree markdown.Node) []string {
	var srcs []string
	var walk func(markdown.Node)
	walk = func(n markdown.Node) {
		if n.Type == "image" {
			srcs = append(srcs, n.Src)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(tree)
	return srcs
}

func TestPublish_ResolvesImagesToUploadedURLs(t *testing.T) {
	svc, repo, finder := newImageTestService()
	finder.On("Find", mock.Anything, int64(7), []string{"ha", "hb"}).Return(uploaded("ha", "hb"), nil)

	var stored note.Note
	repo.On("CreateNote", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		stored = args.Get(1).(note.Note)
	}).Return(note.Note{ID: 1}, nil)

	// A vault path in the supplied file name is reduced to the bare name,
	// which is all the markdown refers to images by.
	_, err := svc.Publish(context.Background(), 7, "Pics", imageMarkdown, "", "", nil, []note.Attachment{
		{Filename: "a.png", SHA256: "ha"},
		{Filename: "attachments/b.jpg", SHA256: "hb"},
		{Filename: "unused.png", SHA256: "hu"},
	})

	require.NoError(t, err)
	assert.Equal(t, []string{"https://cdn.example/ha", "https://cdn.example/hb"}, imagesIn(stored.ParsedTree))
	// Only links the markdown actually embeds are stored.
	assert.Equal(t, []note.Attachment{{Filename: "a.png", SHA256: "ha"}, {Filename: "b.jpg", SHA256: "hb"}}, stored.Attachments)
}

func TestPublish_MissingAttachmentsFailWithoutStoring(t *testing.T) {
	svc, repo, finder := newImageTestService()
	// b.jpg is supplied, but with a hash this user never uploaded; a.png
	// isn't supplied at all. Both count as missing.
	finder.On("Find", mock.Anything, int64(7), []string{"not-mine"}).Return(uploaded(), nil)

	_, err := svc.Publish(context.Background(), 7, "Pics", imageMarkdown, "", "", nil, []note.Attachment{
		{Filename: "b.jpg", SHA256: "not-mine"},
	})

	var missing *note.MissingAttachmentsError
	require.ErrorAs(t, err, &missing)
	assert.Equal(t, []string{"a.png", "b.jpg"}, missing.Filenames)
	repo.AssertNotCalled(t, "CreateNote", mock.Anything, mock.Anything)
}

func TestPublish_NoImagesNeedsNoLookup(t *testing.T) {
	svc, repo, finder := newImageTestService()
	repo.On("CreateNote", mock.Anything, mock.Anything).Return(note.Note{ID: 1}, nil)

	_, err := svc.Publish(context.Background(), 7, "A Title", testMarkdown, "", "", nil, nil)

	require.NoError(t, err)
	finder.AssertNotCalled(t, "Find", mock.Anything, mock.Anything, mock.Anything)
}

// Editing a note without re-sending its attachments (e.g. from the
// website) keeps each image resolving to what it did before; a supplied
// link still overrides a previous one.
func TestUpdate_FallsBackToPreviousAttachments(t *testing.T) {
	svc, repo, finder := newImageTestService()
	repo.On("GetNoteBySlug", mock.Anything, "pics").Return(note.Note{ID: 42, Slug: "pics", AuthorUserID: 7}, nil)
	repo.On("ListNoteAttachments", mock.Anything, int64(42)).Return([]note.Attachment{
		{Filename: "a.png", SHA256: "old-a"},
		{Filename: "b.jpg", SHA256: "old-b"},
	}, nil)
	finder.On("Find", mock.Anything, int64(7), []string{"old-a", "new-b"}).Return(uploaded("old-a", "new-b"), nil)

	var stored note.Note
	repo.On("UpdateNote", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		stored = args.Get(1).(note.Note)
	}).Return(note.Note{ID: 42}, nil)

	_, err := svc.Update(context.Background(), 7, "pics", "Pics", imageMarkdown, "", "", nil, []note.Attachment{
		{Filename: "b.jpg", SHA256: "new-b"},
	})

	require.NoError(t, err)
	assert.Equal(t, []string{"https://cdn.example/old-a", "https://cdn.example/new-b"}, imagesIn(stored.ParsedTree))
	assert.Equal(t, []note.Attachment{{Filename: "a.png", SHA256: "old-a"}, {Filename: "b.jpg", SHA256: "new-b"}}, stored.Attachments)
}

// Reparse -------------------------------------------------------------------

// storedNote is a note as it was published by an older parser: here, one
// that dropped the line break between "one" and "two".
func storedNote(excerpt string) note.Note {
	return note.Note{
		ID: 42, Slug: "old", AuthorUserID: 7, Title: "Old",
		RawMarkdown: "line one\nline two\n\n![[a.png]]\n",
		ParsedTree: markdown.Node{Type: "root", Children: []markdown.Node{
			{Type: "paragraph", Children: []markdown.Node{{Type: "text", Text: "line one"}, {Type: "text", Text: "line two"}}},
			{Type: "paragraph", Children: []markdown.Node{{Type: "text", Text: "![[a.png]]"}}},
		}},
		Excerpt: excerpt,
	}
}

func TestReparse_RegeneratesTreeAndDerivedExcerpt(t *testing.T) {
	svc, repo, finder := newImageTestService()
	repo.On("GetNoteBySlug", mock.Anything, "old").Return(storedNote("line oneline two"), nil)
	repo.On("ListNoteAttachments", mock.Anything, int64(42)).Return([]note.Attachment{{Filename: "a.png", SHA256: "ha"}}, nil)
	finder.On("Find", mock.Anything, int64(7), []string{"ha"}).Return(uploaded("ha"), nil)

	var stored note.Note
	repo.On("UpdateNote", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		stored = args.Get(1).(note.Note)
	}).Return(note.Note{ID: 42}, nil)

	changed, err := svc.Reparse(context.Background(), "old", true)

	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, "line one line two", stored.Excerpt)
	assert.Equal(t, []string{"https://cdn.example/ha"}, imagesIn(stored.ParsedTree))
	assert.Equal(t, []note.Attachment{{Filename: "a.png", SHA256: "ha"}}, stored.Attachments)
	assert.Equal(t, "Old", stored.Title)
}

func TestReparse_KeepsTypedExcerptAndUnlinkedImageAsText(t *testing.T) {
	svc, repo, finder := newImageTestService()
	repo.On("GetNoteBySlug", mock.Anything, "old").Return(storedNote("My own summary"), nil)
	// Published before image support: no links, so the image can't
	// resolve — that must not fail the reparse.
	repo.On("ListNoteAttachments", mock.Anything, int64(42)).Return(nil, nil)
	finder.On("Find", mock.Anything, int64(7), []string(nil)).Return(uploaded(), nil)

	var stored note.Note
	repo.On("UpdateNote", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		stored = args.Get(1).(note.Note)
	}).Return(note.Note{ID: 42}, nil)

	changed, err := svc.Reparse(context.Background(), "old", true)

	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, "My own summary", stored.Excerpt)
	assert.Empty(t, imagesIn(stored.ParsedTree))
	assert.Equal(t, "![[a.png]]", stored.ParsedTree.Children[1].Children[0].Text)
}

func TestReparse_DryRunWritesNothing(t *testing.T) {
	svc, repo, finder := newImageTestService()
	repo.On("GetNoteBySlug", mock.Anything, "old").Return(storedNote("x"), nil)
	repo.On("ListNoteAttachments", mock.Anything, int64(42)).Return(nil, nil)
	finder.On("Find", mock.Anything, mock.Anything, mock.Anything).Return(uploaded(), nil)

	changed, err := svc.Reparse(context.Background(), "old", false)

	require.NoError(t, err)
	assert.True(t, changed)
	repo.AssertNotCalled(t, "UpdateNote", mock.Anything, mock.Anything)
}

func TestReparse_UnchangedNoteIsNotWritten(t *testing.T) {
	svc, repo, _ := newImageTestService()
	md := "just one line\n"
	tree := markdown.Parse([]byte(md))
	repo.On("GetNoteBySlug", mock.Anything, "same").Return(note.Note{ID: 1, Slug: "same", RawMarkdown: md, ParsedTree: tree, Excerpt: note.ExcerptFrom(tree)}, nil)
	repo.On("ListNoteAttachments", mock.Anything, int64(1)).Return(nil, nil)

	changed, err := svc.Reparse(context.Background(), "same", true)

	require.NoError(t, err)
	assert.False(t, changed)
	repo.AssertNotCalled(t, "UpdateNote", mock.Anything, mock.Anything)
}
