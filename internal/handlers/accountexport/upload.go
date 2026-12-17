package accountexport

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/theimaginaryfoundation/what-iff/internal/storage"
)

// errExportUploadStopped is what the archive writer sees when the upload stops reading early (it
// failed); the upload's own error is the one reported.
var errExportUploadStopped = errors.New("export upload stopped")

// errExportBuildAborted ends the stream when the build exits without finishing it (a panic).
var errExportBuildAborted = errors.New("export build aborted")

// pipedUpload streams what is written to it into storage.UploadStream of one key: the writer feeds
// one end of a pipe and the upload reads the other, so memory stays at about one upload part
// whatever the archive's size. Write to it, then call finish exactly once (abort is a safe extra
// call on any exit path).
type pipedUpload struct {
	pw       *io.PipeWriter
	n        int64
	uploaded chan error
	closed   bool
}

// startPipedUpload begins uploading key from the returned writer.
func startPipedUpload(ctx context.Context, store storage.FileStore, key, contentType string) *pipedUpload {
	pr, pw := io.Pipe()
	u := &pipedUpload{pw: pw, uploaded: make(chan error, 1)}
	go func() {
		var err error
		defer func() {
			if v := recover(); v != nil {
				err = fmt.Errorf("upload panicked: %v", v)
			}
			// Unblocks the writer if the upload stopped before EOF; a no-op after it.
			pr.CloseWithError(errExportUploadStopped)
			u.uploaded <- err
		}()
		err = storage.UploadStream(ctx, store, key, pr, contentType)
	}()
	return u
}

// Write sends p to the upload, counting the bytes.
func (u *pipedUpload) Write(p []byte) (int, error) {
	n, err := u.pw.Write(p)
	u.n += int64(n)
	return n, err
}

// Size is the number of bytes written so far.
func (u *pipedUpload) Size() int64 { return u.n }

// finish ends the stream and waits for the upload. A nil buildErr ends it at EOF, so the upload
// completes; otherwise the upload reads buildErr and aborts, leaving nothing at the key. It returns
// which side failed: a build that fails first reaches the upload through the pipe (so its error is
// wrapped in the upload's), and is reported as the build error; an upload that fails first is
// reported as the upload error.
func (u *pipedUpload) finish(buildErr error) (buildFailure, uploadFailure error) {
	u.closed = true
	u.pw.CloseWithError(buildErr)
	uploadErr := <-u.uploaded
	switch {
	case buildErr == nil:
		return nil, uploadErr
	case uploadErr != nil && !errors.Is(uploadErr, buildErr):
		return nil, uploadErr
	default:
		return buildErr, nil
	}
}

// abort ends an unfinished stream with errExportBuildAborted and waits for the upload to give up,
// so a panicking build never leaves the upload goroutine waiting forever. A no-op after finish.
func (u *pipedUpload) abort() {
	if u.closed {
		return
	}
	u.closed = true
	u.pw.CloseWithError(errExportBuildAborted)
	<-u.uploaded
}
