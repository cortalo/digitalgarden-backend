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

// Repository is the port this service needs from persistence: a record of
// which files each user has uploaded. infra/postgres.Store satisfies it
// implicitly.
type Repository interface {
	SaveAttachment(ctx context.Context, a attachment.Attachment) error
	FindAttachments(ctx context.Context, userID int64, sha256s []string) ([]attachment.Attachment, error)
}

type Service struct {
	storage Storage
	repo    Repository
}

func NewService(storage Storage, repo Repository) *Service {
	return &Service{storage: storage, repo: repo}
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

	a := attachment.Attachment{
		UserID:      userID,
		SHA256:      hash,
		ContentType: contentType,
		Size:        int64(len(data)),
		Path:        path,
		URL:         s.storage.PublicURL(path),
	}

	// Stored first, recorded second: a recorded attachment is one whose
	// object is known to exist, which is what publish relies on. A failure
	// in between leaves an unrecorded object, harmless — re-uploading the
	// same file overwrites it and records it.
	if err := s.storage.Put(ctx, path, contentType, data); err != nil {
		return attachment.Attachment{}, err
	}
	if err := s.repo.SaveAttachment(ctx, a); err != nil {
		return attachment.Attachment{}, err
	}

	return a, nil
}

// Find returns userID's uploaded attachments among sha256s, keyed by hash,
// with their public URLs filled in. A hash this user never uploaded is
// absent from the map.
func (s *Service) Find(ctx context.Context, userID int64, sha256s []string) (map[string]attachment.Attachment, error) {
	found, err := s.repo.FindAttachments(ctx, userID, sha256s)
	if err != nil {
		return nil, err
	}

	result := make(map[string]attachment.Attachment, len(found))
	for _, a := range found {
		a.URL = s.storage.PublicURL(a.Path)
		result[a.SHA256] = a
	}
	return result, nil
}
