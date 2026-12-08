package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeToken is a JWT-shaped token for user 5. The script only decodes it;
// the fake server below checks it verbatim.
func fakeToken(t *testing.T, exp time.Time) string {
	t.Helper()
	claims, err := json.Marshal(map[string]any{"sub": "5", "exp": exp.Unix()})
	require.NoError(t, err)
	return "e30." + base64.RawURLEncoding.EncodeToString(claims) + ".sig"
}

// fakeServer stands in for both the backend and the frontend, recording
// what the script sent.
type fakeServer struct {
	t        *testing.T
	token    string
	existing map[string]any // GET /api/notes/<slug> response; nil = 404

	mu          sync.Mutex
	uploads     []string // sha256 of each uploaded file
	saveMethod  string
	savePath    string
	saved       notePayload
	revalidated string
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/api/attachments":
		file, _, err := r.FormFile("file")
		require.NoError(f.t, err)
		data, _ := io.ReadAll(file)
		sum := sha256.Sum256(data)
		h := hex.EncodeToString(sum[:])
		f.uploads = append(f.uploads, h)
		_ = json.NewEncoder(w).Encode(map[string]string{"sha256": h})
	case r.Method == http.MethodGet && r.URL.Path == "/api/notes/image-test":
		if f.existing == nil {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(f.existing)
	case r.URL.Path == "/api/notes" || r.URL.Path == "/api/notes/image-test":
		f.saveMethod, f.savePath = r.Method, r.URL.Path
		require.NoError(f.t, json.NewDecoder(r.Body).Decode(&f.saved))
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"slug": "image-test"})
	case r.Method == http.MethodPost && r.URL.Path == "/api/notes/image-test/revalidate":
		f.revalidated = "image-test"
		_, _ = w.Write([]byte(`{"revalidated":true}`))
	default:
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}
}

const fixtureNote = "# Image Test\n\n![[test-gradient.png]]\n\n![[test-checker.jpg|300]]\n\n![x](test-gradient.png)\n"

func sha(t *testing.T, path string) string {
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func runFixture(t *testing.T, existing map[string]any) (*fakeServer, string) {
	root := makeVault(t, "Image Test/Image Test.md", "Image Test/test-gradient.png", "Image Test/attachments/test-checker.jpg")
	notePath := filepath.Join(root, "Image Test", "Image Test.md")
	require.NoError(t, os.WriteFile(notePath, []byte(fixtureNote), 0o644))

	f := &fakeServer{t: t, token: fakeToken(t, time.Now().Add(time.Hour)), existing: existing}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	t.Setenv("GARDEN_TOKEN", f.token)

	require.NoError(t, run(notePath, "", "", "", false, srv.URL, srv.URL))
	return f, root
}

func TestRun_PublishesNewNoteWithItsImages(t *testing.T) {
	f, root := runFixture(t, nil)

	grad := sha(t, filepath.Join(root, "Image Test", "test-gradient.png"))
	check := sha(t, filepath.Join(root, "Image Test", "attachments", "test-checker.jpg"))
	// Each distinct image once, even though the gradient is embedded twice.
	assert.Equal(t, []string{grad, check}, f.uploads)
	assert.Equal(t, http.MethodPost, f.saveMethod)
	assert.Equal(t, notePayload{
		Title:    "Image Test",
		Markdown: fixtureNote,
		Slug:     "image-test",
		Tags:     []string{},
		Attachments: []attachmentRef{
			{Filename: "test-gradient.png", SHA256: grad},
			{Filename: "test-checker.jpg", SHA256: check},
		},
	}, f.saved)
	assert.Equal(t, "image-test", f.revalidated)
}

func TestRun_UpdatesOwnExistingNoteKeepingTags(t *testing.T) {
	f, _ := runFixture(t, map[string]any{"slug": "image-test", "author_user_id": 5, "tags": []string{"keep"}})

	assert.Equal(t, http.MethodPut, f.saveMethod)
	assert.Equal(t, "/api/notes/image-test", f.savePath)
	assert.Equal(t, []string{"keep"}, f.saved.Tags)
	assert.Empty(t, f.saved.Slug)
	assert.Len(t, f.saved.Attachments, 2)
}

func TestRun_RefusesSomeoneElsesSlug(t *testing.T) {
	root := makeVault(t, "n.md")
	notePath := filepath.Join(root, "n.md")
	require.NoError(t, os.WriteFile(notePath, []byte("hi\n"), 0o644))
	f := &fakeServer{t: t, token: fakeToken(t, time.Now().Add(time.Hour)),
		existing: map[string]any{"slug": "image-test", "author_user_id": 6}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	t.Setenv("GARDEN_TOKEN", f.token)

	err := run(notePath, "Image Test", "", "", false, srv.URL, srv.URL)

	assert.ErrorContains(t, err, "another author")
	assert.Empty(t, f.saveMethod)
}

func TestRun_FailsBeforeUploadingWhenAnImageIsMissing(t *testing.T) {
	root := makeVault(t, "n.md", "present.png")
	notePath := filepath.Join(root, "n.md")
	require.NoError(t, os.WriteFile(notePath, []byte("![[present.png]] ![[gone.png]]\n"), 0o644))
	f := &fakeServer{t: t, token: fakeToken(t, time.Now().Add(time.Hour))}
	srv := httptest.NewServer(f)
	defer srv.Close()
	t.Setenv("GARDEN_TOKEN", f.token)

	err := run(notePath, "", "", "", false, srv.URL, srv.URL)

	assert.ErrorContains(t, err, "gone.png: not found")
	assert.Empty(t, f.uploads)
}

func TestRun_ExpiredTokenFailsEarly(t *testing.T) {
	root := makeVault(t, "n.md")
	notePath := filepath.Join(root, "n.md")
	require.NoError(t, os.WriteFile(notePath, []byte("hi\n"), 0o644))
	t.Setenv("GARDEN_TOKEN", fakeToken(t, time.Now().Add(-time.Hour)))

	err := run(notePath, "", "", "", false, "http://127.0.0.1:1", "http://127.0.0.1:1")

	assert.ErrorContains(t, err, "token expired")
}

func TestAPIErrorParsesMissing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":"note: missing attachments: a.png","missing":["a.png"]}`)
	}))
	defer srv.Close()
	c := &client{api: srv.URL, token: "t", http: srv.Client()}

	_, err := c.save(notePayload{Title: "x"}, "")

	var e *apiError
	require.ErrorAs(t, err, &e)
	assert.Equal(t, []string{"a.png"}, e.Missing)
}
