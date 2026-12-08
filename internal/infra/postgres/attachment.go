package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Cortalo/digitalgarden-backend/internal/domain/attachment"
)

// attachmentRow is the persistence object for a digitalgarden_attachment
// row. URL isn't stored: it's derived from storage_path by whoever owns
// the storage configuration (the attachment service), not persisted.
type attachmentRow struct {
	UserID      int64  `db:"user_id"`
	SHA256      string `db:"sha256"`
	ContentType string `db:"content_type"`
	Size        int64  `db:"size"`
	StoragePath string `db:"storage_path"`
}

func (r attachmentRow) toDomain() attachment.Attachment {
	return attachment.Attachment{
		UserID:      r.UserID,
		SHA256:      r.SHA256,
		ContentType: r.ContentType,
		Size:        r.Size,
		Path:        r.StoragePath,
	}
}

// SaveAttachment records an uploaded attachment. Uploads are content-
// addressed, so recording the same (user, hash) again is a no-op rather
// than an error.
func (s *Store) SaveAttachment(ctx context.Context, a attachment.Attachment) error {
	_, err := s.pool.Exec(ctx,
		"insert into digitalgarden.digitalgarden_attachment (user_id, sha256, content_type, size, storage_path) "+
			"values ($1, $2, $3, $4, $5) on conflict (user_id, sha256) do nothing",
		a.UserID, a.SHA256, a.ContentType, a.Size, a.Path,
	)
	if err != nil {
		return fmt.Errorf("save attachment: %w", err)
	}
	return nil
}

// FindAttachments returns userID's attachments among sha256s. A hash this
// user never uploaded is simply absent from the result, not an error.
func (s *Store) FindAttachments(ctx context.Context, userID int64, sha256s []string) ([]attachment.Attachment, error) {
	if len(sha256s) == 0 {
		return nil, nil
	}

	rows, err := s.pool.Query(ctx,
		"select user_id, sha256, content_type, size, storage_path from digitalgarden.digitalgarden_attachment "+
			"where user_id = $1 and sha256 = any($2::text[])",
		userID, sha256s,
	)
	if err != nil {
		return nil, fmt.Errorf("find attachments: %w", err)
	}

	found, err := pgx.CollectRows(rows, pgx.RowToStructByName[attachmentRow])
	if err != nil {
		return nil, fmt.Errorf("find attachments: %w", err)
	}

	result := make([]attachment.Attachment, len(found))
	for i, row := range found {
		result[i] = row.toDomain()
	}
	return result, nil
}
