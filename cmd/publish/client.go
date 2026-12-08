package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// client talks to the backend API (and, for cache refresh, the frontend)
// as the user whose token it holds.
type client struct {
	api   string // backend base URL
	site  string // frontend base URL
	token string
	http  *http.Client
}

// apiError is a non-2xx response from the backend, with its JSON body's
// "error" message and, for a publish missing attachments, the "missing"
// file names.
type apiError struct {
	Status  int
	Message string   `json:"error"`
	Missing []string `json:"missing"`
}

func (e *apiError) Error() string {
	if e.Status == http.StatusUnauthorized {
		return fmt.Sprintf("401 %s — the token was rejected; it has likely expired (see -help for getting a fresh one)", e.Message)
	}
	return fmt.Sprintf("%d %s", e.Status, e.Message)
}

func (c *client) do(req *http.Request, out any) error {
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	if resp.StatusCode/100 != 2 {
		e := &apiError{Status: resp.StatusCode}
		if json.Unmarshal(body, e) != nil || e.Message == "" {
			e.Message = strings.TrimSpace(string(body))
		}
		return e
	}
	if out != nil {
		return json.Unmarshal(body, out)
	}
	return nil
}

// upload sends one image to POST /api/attachments and returns its sha256.
func (c *client) upload(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", filepath.Base(path))
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(part, f); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequest(http.MethodPost, c.api+"/api/attachments", &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())

	var resp struct {
		SHA256 string `json:"sha256"`
	}
	if err := c.do(req, &resp); err != nil {
		return "", err
	}
	return resp.SHA256, nil
}

type remoteNote struct {
	Slug         string   `json:"slug"`
	AuthorUserID int64    `json:"author_user_id"`
	Tags         []string `json:"tags"`
}

// getNote fetches the published note at slug, or nil if there's none.
func (c *client) getNote(slug string) (*remoteNote, error) {
	req, err := http.NewRequest(http.MethodGet, c.api+"/api/notes/"+slug, nil)
	if err != nil {
		return nil, err
	}
	var n remoteNote
	if err := c.do(req, &n); err != nil {
		var e *apiError
		if errors.As(err, &e) && e.Status == http.StatusNotFound {
			return nil, nil
		}
		return nil, err
	}
	return &n, nil
}

type attachmentRef struct {
	Filename string `json:"filename"`
	SHA256   string `json:"sha256"`
}

type notePayload struct {
	Title       string          `json:"title"`
	Markdown    string          `json:"markdown"`
	Slug        string          `json:"slug,omitempty"`
	Excerpt     string          `json:"excerpt,omitempty"`
	Tags        []string        `json:"tags"`
	Attachments []attachmentRef `json:"attachments"`
}

// save publishes payload as a new note (POST) or, when updateSlug is set,
// replaces that existing note (PUT). Returns the slug it ended up at.
func (c *client) save(payload notePayload, updateSlug string) (string, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	method, url := http.MethodPost, c.api+"/api/notes"
	if updateSlug != "" {
		method, url = http.MethodPut, c.api+"/api/notes/"+updateSlug
	}
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	var saved remoteNote
	if err := c.do(req, &saved); err != nil {
		return "", err
	}
	return saved.Slug, nil
}

// refreshPage asks the frontend to drop its cached copy of the note, so
// the published page shows the new version right away. The frontend
// caches each note indefinitely and only its author can clear it — the
// same thing as the note page's Refresh button.
func (c *client) refreshPage(slug string) error {
	req, err := http.NewRequest(http.MethodPost, c.site+"/api/notes/"+slug+"/revalidate", nil)
	if err != nil {
		return err
	}
	return c.do(req, nil)
}

// tokenUserID reads the user ID and expiry out of a backend-issued JWT,
// without verifying it — only so the script can fail early with a clear
// message, and know which notes are the user's own. The backend still
// verifies the token on every request.
func tokenUserID(token string) (userID int64, expires time.Time, err error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return 0, time.Time{}, errors.New("not a JWT")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("not a JWT: %w", err)
	}
	var claims struct {
		Sub string `json:"sub"`
		Exp int64  `json:"exp"`
	}
	if err := json.Unmarshal(raw, &claims); err != nil {
		return 0, time.Time{}, fmt.Errorf("not a JWT: %w", err)
	}
	if _, err := fmt.Sscan(claims.Sub, &userID); err != nil {
		return 0, time.Time{}, fmt.Errorf("token has no user id")
	}
	return userID, time.Unix(claims.Exp, 0), nil
}
