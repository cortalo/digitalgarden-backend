package supabasestorage

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPut_SendsUpsertWithServiceKey(t *testing.T) {
	var got *http.Request
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	err := New(srv.URL+"/", "secret").Put(context.Background(), "7/abc.png", "image/png", []byte("bytes"))

	require.NoError(t, err)
	assert.Equal(t, http.MethodPost, got.Method)
	assert.Equal(t, "/storage/v1/object/digitalgarden/7/abc.png", got.URL.Path)
	assert.Equal(t, "secret", got.Header.Get("apikey"))
	assert.Equal(t, "Bearer secret", got.Header.Get("Authorization"))
	assert.Equal(t, "image/png", got.Header.Get("Content-Type"))
	assert.Equal(t, "true", got.Header.Get("x-upsert"))
	assert.Equal(t, "max-age=31536000", got.Header.Get("Cache-Control"))
	assert.Equal(t, []byte("bytes"), gotBody)
}

func TestPut_NonSuccessStatusIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"Bucket not found"}`, http.StatusBadRequest)
	}))
	defer srv.Close()

	err := New(srv.URL, "secret").Put(context.Background(), "7/abc.png", "image/png", []byte("bytes"))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "status 400")
	assert.Contains(t, err.Error(), "Bucket not found")
}

func TestPublicURL(t *testing.T) {
	c := New("https://ref.supabase.co/", "secret")

	assert.Equal(t, "https://ref.supabase.co/storage/v1/object/public/digitalgarden/7/abc.png", c.PublicURL("7/abc.png"))
}
