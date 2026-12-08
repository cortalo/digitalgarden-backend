package attachment

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/Cortalo/digitalgarden-backend/internal/domain/attachment"
)

// mockStorage implements Storage.
type mockStorage struct {
	mock.Mock
}

func (m *mockStorage) Put(ctx context.Context, path, contentType string, data []byte) error {
	args := m.Called(ctx, path, contentType, data)
	return args.Error(0)
}

func (m *mockStorage) PublicURL(path string) string {
	return "https://cdn.example/" + path
}

// pngBytes is just enough of a PNG for content sniffing: the 8-byte
// signature followed by arbitrary data.
var pngBytes = append([]byte("\x89PNG\r\n\x1a\n"), []byte("not really pixels")...)

func sha(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestUpload_StoresPNGUnderContentAddressedPath(t *testing.T) {
	storage := new(mockStorage)
	wantPath := "42/" + sha(pngBytes) + ".png"
	storage.On("Put", mock.Anything, wantPath, "image/png", pngBytes).Return(nil)

	a, err := NewService(storage).Upload(context.Background(), 42, pngBytes)

	require.NoError(t, err)
	assert.Equal(t, attachment.Attachment{
		SHA256:      sha(pngBytes),
		ContentType: "image/png",
		Size:        int64(len(pngBytes)),
		Path:        wantPath,
		URL:         "https://cdn.example/" + wantPath,
	}, a)
	storage.AssertExpectations(t)
}

func TestUpload_SniffedTypePicksExtension(t *testing.T) {
	cases := map[string]struct {
		data []byte
		ext  string
	}{
		"jpeg": {data: []byte("\xFF\xD8\xFFrest"), ext: "jpg"},
		"gif":  {data: []byte("GIF89arest"), ext: "gif"},
		"webp": {data: []byte("RIFF\x00\x00\x00\x00WEBPVP8 rest"), ext: "webp"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			storage := new(mockStorage)
			storage.On("Put", mock.Anything, "1/"+sha(tc.data)+"."+tc.ext, mock.Anything, tc.data).Return(nil)

			_, err := NewService(storage).Upload(context.Background(), 1, tc.data)

			require.NoError(t, err)
			storage.AssertExpectations(t)
		})
	}
}

func TestUpload_RejectsWithoutStoring(t *testing.T) {
	cases := map[string]struct {
		data []byte
		want error
	}{
		"empty":     {data: nil, want: attachment.ErrEmpty},
		"too large": {data: append(pngBytes, bytes.Repeat([]byte{0}, attachment.MaxSize)...), want: attachment.ErrTooLarge},
		"text":      {data: []byte("hello, not an image"), want: attachment.ErrUnsupportedType},
		// An SVG is a valid image to a browser, but can carry script —
		// see attachment.extensions.
		"svg": {data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), want: attachment.ErrUnsupportedType},
		// A PDF named x.png is still a PDF: the filename never matters.
		"pdf": {data: []byte("%PDF-1.7 rest"), want: attachment.ErrUnsupportedType},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			storage := new(mockStorage)

			_, err := NewService(storage).Upload(context.Background(), 1, tc.data)

			assert.ErrorIs(t, err, tc.want)
			storage.AssertNotCalled(t, "Put")
		})
	}
}

func TestUpload_PropagatesStorageError(t *testing.T) {
	storage := new(mockStorage)
	boom := errors.New("storage down")
	storage.On("Put", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(boom)

	_, err := NewService(storage).Upload(context.Background(), 1, pngBytes)

	assert.ErrorIs(t, err, boom)
}
