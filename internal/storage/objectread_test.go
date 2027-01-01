package storage

import (
	"context"
	"errors"
	"io"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestLocalStoreOpenObjectStreamsAndReportsMissing(t *testing.T) {
	ctx := context.Background()
	store := &localFileStore{dataDir: t.TempDir(), logger: zap.NewNop()}
	require.NoError(t, store.UploadFile(ctx, "users/u/files/a.txt", []byte("hello"), "text/plain"))

	rc, size, err := OpenStream(ctx, Instrument(store), "users/u/files/a.txt")
	require.NoError(t, err)
	require.NotNil(t, rc)
	assert.Equal(t, int64(5), size)
	b, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, "hello", string(b))

	rc, _, err = OpenStream(ctx, store, "users/u/files/missing.txt")
	require.NoError(t, err)
	assert.Nil(t, rc, "a missing object is nil, not an error")
}

func TestWalkObjectsVisitsEveryObject(t *testing.T) {
	ctx := context.Background()
	store := &localFileStore{dataDir: t.TempDir(), logger: zap.NewNop()}
	for _, k := range []string{"users/u/images/a.png", "users/u/images/thumbs/a.jpg", "users/u/chats/c/b.txt", "users/v/x.txt"} {
		require.NoError(t, store.UploadFile(ctx, k, []byte("x"), ""))
	}
	var keys []string
	require.NoError(t, WalkObjects(ctx, Instrument(store), "users/u/", func(o ObjectInfo) error {
		keys = append(keys, o.Key)
		return nil
	}))
	sort.Strings(keys)
	assert.Equal(t, []string{"users/u/chats/c/b.txt", "users/u/images/a.png", "users/u/images/thumbs/a.jpg"}, keys)

	stop := errors.New("stop")
	assert.ErrorIs(t, WalkObjects(ctx, store, "users/u/", func(ObjectInfo) error { return stop }), stop)
	assert.NoError(t, WalkObjects(ctx, store, "users/nobody/", func(ObjectInfo) error { return nil }))
}

// A file deleted while the walk is going on is passed over, as an object gone between two pages of an
// S3 listing is. (Windows still lists it: a directory entry there carries its own details.)
func TestLocalWalkObjectsSkipsAFileDeletedMeanwhile(t *testing.T) {
	ctx := context.Background()
	store := &localFileStore{dataDir: t.TempDir(), logger: zap.NewNop()}
	for _, k := range []string{"users/u/a.txt", "users/u/b.txt", "users/u/c.txt"} {
		require.NoError(t, store.UploadFile(ctx, k, []byte("x"), ""))
	}
	var last string
	require.NoError(t, store.WalkObjects(ctx, "users/u/", func(o ObjectInfo) error {
		last = o.Key
		return store.DeleteFile(ctx, "users/u/b.txt")
	}))
	assert.Equal(t, "users/u/c.txt", last)
}

// bareStore is a FileStore with none of the optional interfaces.
type bareStore struct{ data map[string][]byte }

func (b bareStore) UploadFile(context.Context, string, []byte, string) error { return nil }
func (b bareStore) DownloadFile(_ context.Context, key string) ([]byte, error) {
	return b.data[key], nil
}
func (b bareStore) DeleteFile(context.Context, string) error { return nil }

func TestOpenStreamFallsBackToDownloadAndWalkReportsUnsupported(t *testing.T) {
	ctx := context.Background()
	store := bareStore{data: map[string][]byte{"k": []byte("abc")}}
	rc, size, err := OpenStream(ctx, store, "k")
	require.NoError(t, err)
	assert.Equal(t, int64(3), size)
	b, _ := io.ReadAll(rc)
	assert.Equal(t, "abc", string(b))

	rc, _, err = OpenStream(ctx, store, "nope")
	require.NoError(t, err)
	assert.Nil(t, rc)

	assert.ErrorIs(t, WalkObjects(ctx, store, "", func(ObjectInfo) error { return nil }), ErrWalkUnsupported)
}
