// Package filedelete deletes a user's file attachments and the stored objects they leave behind, so
// the single-file routes (DELETE /image-gallery/{id}, DELETE /file-attachment/{id}) and the
// gallery's bulk delete (POST /image-gallery/delete) share one implementation.
package filedelete

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"go.uber.org/zap"
)

var (
	// ErrNotFound means the id is not one of the caller's file attachments (or does not exist).
	ErrNotFound = errors.New("file not found")
	// ErrNotImage means DeleteImage was asked to delete something that is not an image.
	ErrNotImage = errors.New("not an image attachment")
)

// Stage names the step of a delete that failed, so a route can keep its own status and message.
type Stage string

const (
	// StageLookup is reading the row (any failure other than ErrNotFound).
	StageLookup Stage = "lookup"
	// StageRecord is deleting the row itself.
	StageRecord Stage = "record"
)

// StepError is a delete that failed partway, at Stage.
type StepError struct {
	Stage Stage
	Err   error
}

func (e *StepError) Error() string { return string(e.Stage) + ": " + e.Err.Error() }
func (e *StepError) Unwrap() error { return e.Err }

// StageOf returns the stage a delete error happened at, or "" when it is not a StepError.
func StageOf(err error) Stage {
	var step *StepError
	if errors.As(err, &step) {
		return step.Stage
	}
	return ""
}

// Store is the datastore surface deletes need; *datastore.Datastore satisfies it.
type Store interface {
	GetFileAttachment(ctx context.Context, userID, id uuid.UUID) (*models.FileAttachment, error)
	DeleteFileAttachment(ctx context.Context, userID, id uuid.UUID) error
	// Answers which object keys remaining rows still reference (storage.AttachmentKeyRefs).
	storage.AttachmentKeyRefs
}

// Service deletes file attachments. A nil file store skips object cleanup.
type Service struct {
	ds     Store
	files  storage.FileStore
	logger *zap.Logger
}

// New returns a Service. files may be nil (see Service).
func New(ds Store, files storage.FileStore, logger *zap.Logger) *Service {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &Service{ds: ds, files: files, logger: logger}
}

// DeleteImage is DeleteFile for a route that serves images only: anything else is ErrNotImage.
func (s *Service) DeleteImage(ctx context.Context, userID, id uuid.UUID) error {
	att, err := s.lookup(ctx, userID, id)
	if err != nil {
		return err
	}
	if !isImage(att) {
		return ErrNotImage
	}
	return s.delete(ctx, userID, att)
}

// DeleteFile deletes any attachment: the row, then the stored objects no remaining row references
// (a chat copy shares its original's object), and an image's thumbnail. The object cleanup is best
// effort and goes on if the caller hangs up: what it cannot delete is logged and left orphaned.
func (s *Service) DeleteFile(ctx context.Context, userID, id uuid.UUID) error {
	att, err := s.lookup(ctx, userID, id)
	if err != nil {
		return err
	}
	return s.delete(ctx, userID, att)
}

func (s *Service) lookup(ctx context.Context, userID, id uuid.UUID) (*models.FileAttachment, error) {
	att, err := s.ds.GetFileAttachment(ctx, userID, id)
	switch {
	case err == nil:
		return att, nil
	case errors.Is(err, datastore.ErrFileAttachmentNotFound):
		return nil, ErrNotFound
	default:
		return nil, &StepError{Stage: StageLookup, Err: err}
	}
}

func (s *Service) delete(ctx context.Context, userID uuid.UUID, att *models.FileAttachment) error {
	if err := s.ds.DeleteFileAttachment(ctx, userID, att.ID); err != nil {
		s.logger.Error("file delete: failed to delete the row", zap.String("id", att.ID.String()), zap.Error(err))
		return &StepError{Stage: StageRecord, Err: err}
	}
	// The row goes first because only then can the reference check tell whether another row still
	// needs the object.
	// WithoutCancel so a client hanging up does not abandon the cleanup halfway.
	storage.ReleaseAttachmentObjects(context.WithoutCancel(ctx), s.logger, s.files, s.ds, userID, []models.FileAttachment{*att})
	return nil
}

func isImage(att *models.FileAttachment) bool {
	return strings.HasPrefix(att.FileType, models.ImageMIMEPrefix)
}
