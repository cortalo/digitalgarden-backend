package attachmenthandler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cortalo/digitalgarden-backend/internal/domain/attachment"
	authhandler "github.com/Cortalo/digitalgarden-backend/internal/handler/auth"
)

// stubVerifier accepts the token "good" as user 42, rejects anything else.
type stubVerifier struct{}

func (stubVerifier) Verify(token string) (int64, error) {
	if token == "good" {
		return 42, nil
	}
	return 0, fmt.Errorf("bad token")
}

// fakeService records what it was called with and returns a canned result.
type fakeService struct {
	gotUserID int64
	gotData   []byte
	err       error
}

func (f *fakeService) Upload(_ context.Context, userID int64, data []byte) (attachment.Attachment, error) {
	f.gotUserID, f.gotData = userID, data
	if f.err != nil {
		return attachment.Attachment{}, f.err
	}
	return attachment.Attachment{SHA256: "abc", URL: "https://cdn.example/42/abc.png", ContentType: "image/png", Size: int64(len(data))}, nil
}

func newRouter(svc Service) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/api/attachments", authhandler.RequireAuth(stubVerifier{}), NewHandler(svc).Upload)
	return r
}

func multipartBody(t *testing.T, field string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile(field, "x.png")
	require.NoError(t, err)
	_, err = part.Write(data)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return &buf, w.FormDataContentType()
}

func do(r *gin.Engine, body *bytes.Buffer, contentType, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/attachments", body)
	req.Header.Set("Content-Type", contentType)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestUpload_OK(t *testing.T) {
	svc := &fakeService{}
	body, ct := multipartBody(t, "file", []byte("image bytes"))

	rec := do(newRouter(svc), body, ct, "good")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, int64(42), svc.gotUserID)
	assert.Equal(t, []byte("image bytes"), svc.gotData)

	var resp map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, map[string]any{
		"sha256":       "abc",
		"url":          "https://cdn.example/42/abc.png",
		"content_type": "image/png",
		"size":         float64(len("image bytes")),
	}, resp)
}

func TestUpload_RequiresAuth(t *testing.T) {
	svc := &fakeService{}
	body, ct := multipartBody(t, "file", []byte("image bytes"))

	rec := do(newRouter(svc), body, ct, "")

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Nil(t, svc.gotData)
}

func TestUpload_MissingFileField(t *testing.T) {
	svc := &fakeService{}
	body, ct := multipartBody(t, "wrong", []byte("image bytes"))

	rec := do(newRouter(svc), body, ct, "good")

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Nil(t, svc.gotData)
}

// An oversized body must be cut off by MaxBytesReader during multipart
// parsing and reported as 413, never reaching the service.
func TestUpload_OversizedBodyIs413(t *testing.T) {
	svc := &fakeService{}
	body, ct := multipartBody(t, "file", bytes.Repeat([]byte{0}, attachment.MaxSize+multipartOverhead+1))

	rec := do(newRouter(svc), body, ct, "good")

	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
	assert.Nil(t, svc.gotData)
}

func TestUpload_ServiceErrorsMapToStatus(t *testing.T) {
	cases := map[string]struct {
		err  error
		want int
	}{
		"empty":       {err: attachment.ErrEmpty, want: http.StatusBadRequest},
		"too large":   {err: attachment.ErrTooLarge, want: http.StatusRequestEntityTooLarge},
		"unsupported": {err: fmt.Errorf("%w: text/plain", attachment.ErrUnsupportedType), want: http.StatusUnsupportedMediaType},
		"storage":     {err: fmt.Errorf("storage down"), want: http.StatusInternalServerError},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			body, ct := multipartBody(t, "file", []byte("image bytes"))

			rec := do(newRouter(&fakeService{err: tc.err}), body, ct, "good")

			assert.Equal(t, tc.want, rec.Code)
		})
	}
}
