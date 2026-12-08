// Package attachment is the business object for a binary file a note
// embeds (v1: images only). The bytes live in object storage, never in
// Postgres — see CLAUDE.md's "Data storage".
package attachment

import (
	"errors"
	"fmt"
)

// ErrEmpty is returned when an upload carries no bytes at all.
var ErrEmpty = errors.New("attachment: empty file")

// ErrTooLarge is returned when an upload exceeds MaxSize.
var ErrTooLarge = errors.New("attachment: file too large")

// ErrUnsupportedType is returned when an upload's sniffed content type
// isn't one of the image formats in extensions.
var ErrUnsupportedType = errors.New("attachment: unsupported file type")

// MaxSize is the largest single attachment accepted, in bytes. Vercel caps
// a serverless function's whole request body at ~4.5MB, so one file per
// request at up to 4MB leaves room for multipart overhead. That cap is
// why uploads are one file per request rather than all of a note's
// images in one go.
const MaxSize = 4 << 20

// extensions maps each accepted content type to the file extension its
// object is stored under. SVG is deliberately absent: an uploaded SVG file
// can carry script, unlike the raster formats here. (A ```svg fence in a
// note is a different path entirely — see markdown.svgBlock.)
var extensions = map[string]string{
	"image/png":  "png",
	"image/jpeg": "jpg",
	"image/gif":  "gif",
	"image/webp": "webp",
}

// ExtensionFor returns the stored file extension for contentType, or
// false if that type isn't accepted.
func ExtensionFor(contentType string) (string, bool) {
	ext, ok := extensions[contentType]
	return ext, ok
}

// Attachment is one stored file. Objects are content-addressed: the same
// bytes uploaded twice by the same user land at the same Path, so a
// re-upload (e.g. republishing an edited note whose images didn't change)
// is idempotent rather than a duplicate.
type Attachment struct {
	UserID      int64
	SHA256      string // hex-encoded
	ContentType string
	Size        int64
	Path        string // object path within the bucket
	URL         string // public URL the parsed tree will point at
}

// ObjectPath is where an attachment's bytes are stored within the bucket:
// namespaced per user, so one user can never overwrite (or collide with)
// another user's object even with identical bytes.
func ObjectPath(userID int64, sha256Hex, ext string) string {
	return fmt.Sprintf("%d/%s.%s", userID, sha256Hex, ext)
}
