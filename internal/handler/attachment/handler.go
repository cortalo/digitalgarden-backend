// Package attachmenthandler is the HTTP adapter for uploading a single
// attachment file. It only depends on the Service interface defined here.
package attachmenthandler

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Cortalo/digitalgarden-backend/internal/domain/attachment"
	authhandler "github.com/Cortalo/digitalgarden-backend/internal/handler/auth"
)

// Service is defined here, by the consumer, so the concrete
// *attachmentservice.Service satisfies it implicitly.
type Service interface {
	Upload(ctx context.Context, userID int64, data []byte) (attachment.Attachment, error)
}

type Handler struct {
	svc Service
}

func NewHandler(svc Service) *Handler {
	return &Handler{svc: svc}
}

// multipartOverhead is how far past attachment.MaxSize the whole request
// body may go, to fit multipart boundaries and part headers.
const multipartOverhead = 64 << 10

type uploadResponse struct {
	SHA256      string `json:"sha256"`
	URL         string `json:"url"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
}

// Upload handles POST /api/attachments, behind authhandler.RequireAuth.
// The body is multipart/form-data with exactly one file, in field "file".
//
// Responds 200 rather than 201: uploads are content-addressed, so sending
// the same file again returns the same result instead of creating
// anything new.
func (h *Handler) Upload(c *gin.Context) {
	userID, ok := authhandler.UserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	// Cut the body off before it's buffered rather than after: without
	// this, multipart parsing would happily spool an arbitrarily large
	// upload to memory/disk before the service ever got to reject it.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, attachment.MaxSize+multipartOverhead)

	fh, err := c.FormFile("file")
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			respondError(c, attachment.ErrTooLarge)
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": `multipart field "file" is required`})
		return
	}

	f, err := fh.Open()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer f.Close()

	// Read one byte past MaxSize so an oversized file reaches the service
	// as oversized (and is rejected there) instead of silently truncated.
	data, err := io.ReadAll(io.LimitReader(f, attachment.MaxSize+1))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	a, err := h.svc.Upload(c.Request.Context(), userID, data)
	if err != nil {
		respondError(c, err)
		return
	}

	c.JSON(http.StatusOK, uploadResponse{
		SHA256:      a.SHA256,
		URL:         a.URL,
		ContentType: a.ContentType,
		Size:        a.Size,
	})
}

func respondError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, attachment.ErrEmpty):
		c.JSON(http.StatusBadRequest, gin.H{"error": "file is empty"})
	case errors.Is(err, attachment.ErrTooLarge):
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "file exceeds 4MB"})
	case errors.Is(err, attachment.ErrUnsupportedType):
		c.JSON(http.StatusUnsupportedMediaType, gin.H{"error": "only png, jpeg, gif and webp images are accepted"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
	}
}
