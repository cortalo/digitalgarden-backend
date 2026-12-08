// Package supabasestorage is a thin adapter over Supabase Storage's REST
// API, scoped to the one bucket this project uses. Plain HTTP, no client
// SDK — same approach as infra/elasticsearch.
package supabasestorage

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// bucket is the only bucket this project uses. Not configurable, for the
// same reason elasticsearch.noteIndex isn't: uploads and the public URLs
// handed out for them must never silently disagree. It must exist and be
// marked public in the Supabase dashboard — notes are public, so their
// images are too, and the parsed tree links straight to the public URL.
// Its own bucket also keeps it apart from onlineshopping-backend, which
// shares the Supabase project.
const bucket = "digitalgarden"

// cacheMaxAge is sent with every upload. Objects are content-addressed
// (see attachment.ObjectPath), so a given path's bytes never change and
// can be cached for as long as browsers and the CDN are willing to.
const cacheMaxAge = 365 * 24 * 60 * 60

// Client uploads objects using the project's service key, which bypasses
// Storage's row-level security policies. It's only ever used server-side;
// the key never leaves this process.
type Client struct {
	baseURL    string
	serviceKey string
	http       *http.Client
}

// New builds a Client. projectURL is the Supabase project URL
// (https://<project-ref>.supabase.co).
func New(projectURL, serviceKey string) *Client {
	return &Client{
		baseURL:    strings.TrimSuffix(projectURL, "/"),
		serviceKey: serviceKey,
		http:       &http.Client{},
	}
}

// Put stores data at path, overwriting whatever is already there. Since
// paths are content-addressed, an overwrite only ever replaces an object
// with identical bytes, which makes re-uploading safe and idempotent.
func (c *Client) Put(ctx context.Context, path, contentType string, data []byte) error {
	url := c.baseURL + "/storage/v1/object/" + bucket + "/" + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("supabasestorage: build upload request: %w", err)
	}
	// Both headers carry the same key, matching what supabase-js sends:
	// the API gateway reads apikey, Storage itself reads Authorization.
	req.Header.Set("apikey", c.serviceKey)
	req.Header.Set("Authorization", "Bearer "+c.serviceKey)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Cache-Control", fmt.Sprintf("max-age=%d", cacheMaxAge))
	req.Header.Set("x-upsert", "true")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("supabasestorage: upload %s: %w", path, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode/100 != 2 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("supabasestorage: upload %s: status %d: %s", path, resp.StatusCode, body)
	}
	return nil
}

// PublicURL is the URL an object at path is served from. Only valid
// because the bucket is public; it isn't fetched or checked here.
func (c *Client) PublicURL(path string) string {
	return c.baseURL + "/storage/v1/object/public/" + bucket + "/" + path
}
