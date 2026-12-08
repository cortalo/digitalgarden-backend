// Package attachment validates and stores a single uploaded attachment
// file. It knows nothing about notes yet: linking a stored attachment to
// the note that embeds it happens at publish time, not here.
package attachment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"

	"github.com/Cortalo/digitalgarden-backend/internal/domain/attachment"
)

// Storage is the port this service needs from object storage.
// infra/supabasestorage.Client satisfies it implicitly.
type Storage interface {
	Put(ctx context.Context, path, contentType string, data []byte) error
	PublicURL(path string) string
}

type Service struct {
	storage Storage
}

func NewService(storage Storage) *Service {
	return &Service{storage: storage}
}

// Upload validates data and stores it under a content-addressed path in
// userID's namespace.
//
// The content type comes from sniffing the bytes themselves, never from
// the client's filename or Content-Type header — those are trivially
// spoofable, and the type decides both whether the file is accepted at
// all and what Content-Type storage will later serve it with.
func (s *Service) Upload(ctx context.Context, userID int64, data []byte) (attachment.Attachment, error) {
	if len(data) == 0 {
		return attachment.Attachment{}, attachment.ErrEmpty
	}
	if len(data) > attachment.MaxSize {
		return attachment.Attachment{}, attachment.ErrTooLarge
	}

	contentType := http.DetectContentType(data)
	ext, ok := attachment.ExtensionFor(contentType)
	if !ok {
		return attachment.Attachment{}, fmt.Errorf("%w: %s", attachment.ErrUnsupportedType, contentType)
	}

	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	path := attachment.ObjectPath(userID, hash, ext)

	if err := s.storage.Put(ctx, path, contentType, data); err != nil {
		return attachment.Attachment{}, err
	}

	return attachment.Attachment{
		SHA256:      hash,
		ContentType: contentType,
		Size:        int64(len(data)),
		Path:        path,
		URL:         s.storage.PublicURL(path),
	}, nil
}
