package storage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const maxAccountExportFileObjects = 10_000

// ObjectInfo describes a stored object for the account-export files manifest. It carries no bytes —
// the export lists a user's files and presigns them per-object rather than repackaging.
type ObjectInfo struct {
	Key          string    `json:"key"`
	Size         int64     `json:"size"`
	ETag         string    `json:"etag,omitempty"`
	ContentType  string    `json:"content_type,omitempty"`
	LastModified time.Time `json:"last_modified"`
}

// ObjectLister lists objects under a key prefix. Implemented by the S3 and local stores; consumers
// type-assert for it so the core FileStore interface (and its mocks) stay unchanged.
type ObjectLister interface {
	ListObjects(ctx context.Context, prefix string) ([]ObjectInfo, error)
}

// Presigner mints a time-limited GET URL for a single object.
type Presigner interface {
	PresignGetObject(ctx context.Context, key string, ttl time.Duration) (string, error)
}

// ── S3 implementation ──────────────────────────────────────────────────────────

// ListObjects enumerates objects under prefix using the V2 paginator. The account-export inventory is
// deliberately bounded so an unexpectedly large file collection cannot exhaust API-task memory.
// ETag is returned unquoted for stable manifest checksums.
func (s *s3FileStore) ListObjects(ctx context.Context, prefix string) ([]ObjectInfo, error) {
	var out []ObjectInfo
	paginator := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(s.bucketName),
		Prefix: aws.String(prefix),
	})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("s3 ListObjectsV2 s3://%s/%s: %w", s.bucketName, prefix, err)
		}
		for _, obj := range page.Contents {
			if len(out) >= maxAccountExportFileObjects {
				return nil, fmt.Errorf("s3 object listing s3://%s/%s exceeds %d objects", s.bucketName, prefix, maxAccountExportFileObjects)
			}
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
			out = append(out, info)
		}
	}
	return out, nil
}

// PresignGetObject returns a presigned GET URL for key valid for ttl.
func (s *s3FileStore) PresignGetObject(ctx context.Context, key string, ttl time.Duration) (string, error) {
	ps := s3.NewPresignClient(s.client)
	req, err := ps.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucketName),
		Key:    aws.String(key),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("s3 presign s3://%s/%s: %w", s.bucketName, key, err)
	}
	return req.URL, nil
}

// ── Local implementation (dev/test) ─────────────────────────────────────────────

// ListObjects walks the local data dir under prefix, returning file:// keys relative to the store.
func (l *localFileStore) ListObjects(_ context.Context, prefix string) ([]ObjectInfo, error) {
	root := filepath.Join(l.dataDir, filepath.FromSlash(prefix))
	var out []ObjectInfo
	err := filepath.Walk(root, func(path string, fi os.FileInfo, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil // nothing uploaded yet
			}
			return err
		}
		if fi.IsDir() {
			return nil
		}
		if len(out) >= maxAccountExportFileObjects {
			return fmt.Errorf("local object listing %s exceeds %d objects", prefix, maxAccountExportFileObjects)
		}
		rel, relErr := filepath.Rel(l.dataDir, path)
		if relErr != nil {
			return relErr
		}
		out = append(out, ObjectInfo{
			Key:          filepath.ToSlash(rel),
			Size:         fi.Size(),
			LastModified: fi.ModTime().UTC(),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// PresignGetObject returns a file:// URL for local dev — there is no signing, but it keeps the worker
// path working end-to-end without S3.
func (l *localFileStore) PresignGetObject(_ context.Context, key string, _ time.Duration) (string, error) {
	abs, err := filepath.Abs(filepath.Join(l.dataDir, filepath.FromSlash(key)))
	if err != nil {
		return "", err
	}
	return "file://" + filepath.ToSlash(abs), nil
}

// ObjectPageLister lists one page of the objects under prefix whose keys sort after startAfter, at
// most max of them, in key order. Account purges walk a prefix page by page with it, so deleting
// an account with any number of files holds one page of keys in memory, never the whole listing
// (ListObjects caps out at maxAccountExportFileObjects instead). Implemented by the S3 and local
// stores; ErrPagingUnsupported from a wrapper means the store underneath has no paging.
type ObjectPageLister interface {
	ListObjectPage(ctx context.Context, prefix, startAfter string, max int) ([]ObjectInfo, error)
}

// ErrPagingUnsupported is returned by ListObjectPage on a store that cannot page.
var ErrPagingUnsupported = errors.New("object store does not support paged listing")

// ListObjectPage returns up to max keys under prefix after startAfter, one ListObjectsV2 call.
func (s *s3FileStore) ListObjectPage(ctx context.Context, prefix, startAfter string, max int) ([]ObjectInfo, error) {
	in := &s3.ListObjectsV2Input{
		Bucket:  aws.String(s.bucketName),
		Prefix:  aws.String(prefix),
		MaxKeys: aws.Int32(int32(max)),
	}
	if startAfter != "" {
		in.StartAfter = aws.String(startAfter)
	}
	page, err := s.client.ListObjectsV2(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("s3 ListObjectsV2 s3://%s/%s: %w", s.bucketName, prefix, err)
	}
	out := make([]ObjectInfo, 0, len(page.Contents))
	for _, obj := range page.Contents {
		info := ObjectInfo{Key: aws.ToString(obj.Key)}
		if obj.Size != nil {
			info.Size = *obj.Size
		}
		out = append(out, info)
	}
	return out, nil
}

// ListObjectPage walks the local data dir under prefix and keeps only the first max keys after
// startAfter. The walk visits files in lexical order, so pages come back in key order.
func (l *localFileStore) ListObjectPage(_ context.Context, prefix, startAfter string, max int) ([]ObjectInfo, error) {
	root := filepath.Join(l.dataDir, filepath.FromSlash(prefix))
	var out []ObjectInfo
	errPageFull := errors.New("page full")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(l.dataDir, path)
		if relErr != nil {
			return relErr
		}
		key := filepath.ToSlash(rel)
		if key <= startAfter {
			return nil
		}
		out = append(out, ObjectInfo{Key: key})
		if len(out) >= max {
			return errPageFull
		}
		return nil
	})
	if err != nil && !errors.Is(err, errPageFull) {
		return nil, err
	}
	return out, nil
}
