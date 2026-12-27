package storage

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// newRow is one attachment row that, like the database, does nothing on a cancelled context.
type newRow struct {
	key       string
	deleted   bool
	keyErr    error
	deleteErr error
}

func (r *newRow) SetFileAttachmentS3Key(ctx context.Context, _, _ uuid.UUID, key string) error {
	if err := errors.Join(ctx.Err(), r.keyErr); err != nil {
		return err
	}
	r.key = key
	return nil
}

func (r *newRow) DeleteFileAttachment(ctx context.Context, _, _ uuid.UUID) error {
	if err := errors.Join(ctx.Err(), r.deleteErr); err != nil {
		return err
	}
	r.deleted = true
	return nil
}

type saveStore struct{ objects map[string]bool }

func (s saveStore) UploadFile(_ context.Context, key string, _ []byte, _ string) error {
	s.objects[key] = true
	return nil
}
func (s saveStore) DownloadFile(context.Context, string) ([]byte, error) { return nil, nil }
func (s saveStore) DeleteFile(ctx context.Context, key string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	delete(s.objects, key)
	return nil
}

func TestSaveAttachmentObject(t *testing.T) {
	boom := errors.New("boom")
	for name, tc := range map[string]struct {
		row       newRow
		uploadErr error
		cancelled bool // the request goes away during the upload
		wantErr   error
		deleted   bool
		object    bool
	}{
		"stored":                       {object: true},
		"upload fails":                 {uploadErr: boom, wantErr: boom, deleted: true},
		"client leaves during upload":  {uploadErr: context.Canceled, cancelled: true, wantErr: context.Canceled, deleted: true},
		"client leaves before the key": {cancelled: true, wantErr: context.Canceled, deleted: true},
		"key cannot be recorded":       {row: newRow{keyErr: boom}, wantErr: boom, deleted: true},
		// The surviving row still leads to the object, so it must stay.
		"record cannot be removed": {row: newRow{keyErr: boom, deleteErr: errors.New("db down")}, wantErr: boom, object: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			store, row := saveStore{objects: map[string]bool{}}, tc.row

			err := SaveAttachmentObject(ctx, zap.NewNop(), store, &row, uuid.New(), uuid.New(), "k", func() error {
				if tc.cancelled {
					cancel()
				}
				if tc.uploadErr != nil {
					return tc.uploadErr
				}
				return store.UploadFile(ctx, "k", nil, "")
			})

			require.ErrorIs(t, err, tc.wantErr)
			require.Equal(t, tc.deleted, row.deleted)
			require.Equal(t, tc.object, store.objects["k"])
			require.Equal(t, tc.wantErr == nil, row.key == "k")
		})
	}
}

func TestSaveAttachmentObject_WithoutAStore(t *testing.T) {
	row := newRow{keyErr: errors.New("boom")}
	require.Error(t, SaveAttachmentObject(context.Background(), zap.NewNop(), nil, &row, uuid.New(), uuid.New(), "k", func() error { return nil }))
	require.True(t, row.deleted)
}
