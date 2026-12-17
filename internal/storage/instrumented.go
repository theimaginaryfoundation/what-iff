package storage

import (
	"context"
	"io"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// Operation names for the operation attribute on telemetry.DependencyDuration.
const (
	opPutObject    = "put_object"
	opGetObject    = "get_object"
	opDeleteObject = "delete_object"
	opListObjects  = "list_objects"
)

// Instrument wraps fs so every call records telemetry.DependencyDuration (through
// telemetry.Global()), with dependency "s3" or "local_fs" and operation put_object, get_object,
// delete_object or list_objects. Behaviour is unchanged: a missing object is still (nil, nil)
// from DownloadFile and counts as a successful call.
//
// The optional ObjectLister and Presigner interfaces are preserved, so callers' type
// assertions keep working. Presigning is local signing with no network call, so it is passed
// through untimed. The wrapper is always a StreamUploader (UploadStream, timed as put_object) and a
// StreamDownloader (OpenObject, timed as get_object up to the open); a lister is also an
// ObjectWalker.
func Instrument(fs FileStore) FileStore {
	if fs == nil {
		return nil
	}
	if _, already := fs.(interface{ instrumented() }); already {
		return fs
	}
	base := instrumentedStore{inner: fs, dependency: dependencyOf(fs)}
	lister, isLister := fs.(ObjectLister)
	signer, isSigner := fs.(Presigner)
	switch {
	case isLister && isSigner:
		return instrumentedListerPresigner{instrumentedLister{base, lister}, signer}
	case isLister:
		return instrumentedLister{base, lister}
	case isSigner:
		return instrumentedPresigner{base, signer}
	default:
		return base
	}
}

func dependencyOf(fs FileStore) string {
	switch fs.(type) {
	case *s3FileStore:
		return telemetry.DependencyS3
	case *localFileStore:
		return telemetry.DependencyLocalFS
	default:
		return telemetry.DependencyOther
	}
}

type instrumentedStore struct {
	inner      FileStore
	dependency string
}

func (s instrumentedStore) instrumented() {}

func (s instrumentedStore) time(ctx context.Context, op string) func(error) {
	return telemetry.Global().TimeDependency(ctx, s.dependency, op)
}

func (s instrumentedStore) UploadFile(ctx context.Context, key string, content []byte, contentType string) error {
	done := s.time(ctx, opPutObject)
	err := s.inner.UploadFile(ctx, key, content, contentType)
	done(err)
	return err
}

// UploadStream is timed as put_object. It streams when the wrapped store does and otherwise falls
// back to UploadFile, so every instrumented store is a StreamUploader.
func (s instrumentedStore) UploadStream(ctx context.Context, key string, r io.Reader, contentType string) error {
	done := s.time(ctx, opPutObject)
	err := UploadStream(ctx, s.inner, key, r, contentType)
	done(err)
	return err
}

func (s instrumentedStore) DownloadFile(ctx context.Context, key string) ([]byte, error) {
	done := s.time(ctx, opGetObject)
	data, err := s.inner.DownloadFile(ctx, key)
	done(err)
	return data, err
}

// OpenObject is timed as get_object up to the open (the body streams afterwards). It streams when
// the wrapped store does, so every instrumented store is a StreamDownloader.
func (s instrumentedStore) OpenObject(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	done := s.time(ctx, opGetObject)
	rc, size, err := OpenStream(ctx, s.inner, key)
	done(err)
	return rc, size, err
}

func (s instrumentedStore) DeleteFile(ctx context.Context, key string) error {
	done := s.time(ctx, opDeleteObject)
	err := s.inner.DeleteFile(ctx, key)
	done(err)
	return err
}

type instrumentedLister struct {
	instrumentedStore
	lister ObjectLister
}

func (s instrumentedLister) ListObjects(ctx context.Context, prefix string) ([]ObjectInfo, error) {
	done := s.time(ctx, opListObjects)
	out, err := s.lister.ListObjects(ctx, prefix)
	done(err)
	return out, err
}

// ListObjectPage is timed as list_objects. It pages when the wrapped store does.
func (s instrumentedLister) ListObjectPage(ctx context.Context, prefix, startAfter string, max int) ([]ObjectInfo, error) {
	pager, ok := s.lister.(ObjectPageLister)
	if !ok {
		return nil, ErrPagingUnsupported
	}
	done := s.time(ctx, opListObjects)
	out, err := pager.ListObjectPage(ctx, prefix, startAfter, max)
	done(err)
	return out, err
}

var (
	_ StreamUploader   = instrumentedStore{}
	_ StreamDownloader = instrumentedStore{}
	_ ObjectWalker     = instrumentedLister{}
)

// WalkObjects is timed as list_objects over the whole walk.
func (s instrumentedLister) WalkObjects(ctx context.Context, prefix string, fn func(ObjectInfo) error) error {
	done := s.time(ctx, opListObjects)
	err := WalkObjects(ctx, s.inner, prefix, fn)
	done(err)
	return err
}

type instrumentedPresigner struct {
	instrumentedStore
	signer Presigner
}

func (s instrumentedPresigner) PresignGetObject(ctx context.Context, key string, ttl time.Duration) (string, error) {
	return s.signer.PresignGetObject(ctx, key, ttl)
}

type instrumentedListerPresigner struct {
	instrumentedLister
	signer Presigner
}

func (s instrumentedListerPresigner) PresignGetObject(ctx context.Context, key string, ttl time.Duration) (string, error) {
	return s.signer.PresignGetObject(ctx, key, ttl)
}
