package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// StreamDownloader opens a stored object for reading without loading it whole. It returns a nil
// reader and a nil error when key does not exist (as DownloadFile returns (nil, nil)), and the
// object's size, or -1 when the store cannot tell. The caller closes the reader. Implemented by
// the S3 and local stores; consumers go through OpenStream so the core FileStore interface (and its
// mocks) stay unchanged.
type StreamDownloader interface {
	OpenObject(ctx context.Context, key string) (io.ReadCloser, int64, error)
}

// ObjectWalker visits every object under a key prefix, one listing page at a time, without
// collecting them and without ListObjects' account-export object cap. fn returning an error stops
// the walk and is returned.
type ObjectWalker interface {
	WalkObjects(ctx context.Context, prefix string, fn func(ObjectInfo) error) error
}

var (
	_ StreamDownloader = (*s3FileStore)(nil)
	_ StreamDownloader = (*localFileStore)(nil)
	_ ObjectWalker     = (*s3FileStore)(nil)
	_ ObjectWalker     = (*localFileStore)(nil)
)

// ErrWalkUnsupported is WalkObjects' error for a store that can neither walk nor list.
var ErrWalkUnsupported = errors.New("file store cannot list objects")

// OpenStream opens key for streaming when fs implements StreamDownloader. Other stores (test
// doubles) get the object read whole by DownloadFile and served from memory. A missing object is
// (nil, 0, nil).
func OpenStream(ctx context.Context, fs FileStore, key string) (io.ReadCloser, int64, error) {
	if sd, ok := fs.(StreamDownloader); ok {
		return sd.OpenObject(ctx, key)
	}
	blob, err := fs.DownloadFile(ctx, key)
	if err != nil || blob == nil {
		return nil, 0, err
	}
	return io.NopCloser(bytes.NewReader(blob)), int64(len(blob)), nil
}

// WalkObjects visits the objects under prefix: page by page when fs implements ObjectWalker, else
// from ListObjects (capped) when it implements ObjectLister. ErrWalkUnsupported otherwise.
func WalkObjects(ctx context.Context, fs FileStore, prefix string, fn func(ObjectInfo) error) error {
	if w, ok := fs.(ObjectWalker); ok {
		return w.WalkObjects(ctx, prefix, fn)
	}
	lister, ok := fs.(ObjectLister)
	if !ok {
		return ErrWalkUnsupported
	}
	objs, err := lister.ListObjects(ctx, prefix)
	if err != nil {
		return err
	}
	for _, o := range objs {
		if err := fn(o); err != nil {
			return err
		}
	}
	return nil
}

// ── S3 implementation ──────────────────────────────────────────────────────────

// OpenObject returns the GetObject body, which streams from S3 as it is read.
func (s *s3FileStore) OpenObject(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	result, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucketName),
		Key:    aws.String(key),
	})
	if err != nil {
		if isS3ObjectMissing(err) {
			return nil, 0, nil
		}
		return nil, 0, fmt.Errorf("s3 GetObject s3://%s/%s: %w", s.bucketName, key, err)
	}
	size := int64(-1)
	if result.ContentLength != nil {
		size = *result.ContentLength
	}
	return result.Body, size, nil
}

// WalkObjects pages through ListObjectsV2, holding one page (at most 1,000 entries) at a time.
func (s *s3FileStore) WalkObjects(ctx context.Context, prefix string, fn func(ObjectInfo) error) error {
	paginator := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(s.bucketName),
		Prefix: aws.String(prefix),
	})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("s3 ListObjectsV2 s3://%s/%s: %w", s.bucketName, prefix, err)
		}
		for _, obj := range page.Contents {
			info := ObjectInfo{Key: aws.ToString(obj.Key)}
			if obj.Size != nil {
				info.Size = *obj.Size
			}
			if obj.ETag != nil {
				info.ETag = strings.Trim(*obj.ETag, "\"")
			}
			if obj.LastModified != nil {
				info.LastModified = *obj.LastModified
			}
			if err := fn(info); err != nil {
				return err
			}
		}
	}
	return nil
}

// ── Local implementation (dev/test) ─────────────────────────────────────────────

// OpenObject opens the stored file.
func (l *localFileStore) OpenObject(_ context.Context, key string) (io.ReadCloser, int64, error) {
	f, err := os.Open(filepath.Join(l.dataDir, filepath.FromSlash(key)))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0, nil
		}
		return nil, 0, fmt.Errorf("local file store open %s: %w", key, err)
	}
	size := int64(-1)
	if fi, err := f.Stat(); err == nil {
		size = fi.Size()
	}
	return f, size, nil
}

// WalkObjects walks the local data dir under prefix. Keys are store-relative, slash-separated.
func (l *localFileStore) WalkObjects(_ context.Context, prefix string, fn func(ObjectInfo) error) error {
	root := filepath.Join(l.dataDir, filepath.FromSlash(prefix))
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil // nothing stored yet
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		fi, err := d.Info()
		if os.IsNotExist(err) {
			return nil // deleted while the walk was going on
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(l.dataDir, p)
		if err != nil {
			return err
		}
		return fn(ObjectInfo{Key: filepath.ToSlash(rel), Size: fi.Size(), LastModified: fi.ModTime().UTC()})
	})
}
