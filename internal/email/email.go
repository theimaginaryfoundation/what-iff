// Package email delivers account notifications: "your export is ready", and the account-deletion
// messages (the verification code, the scheduled-deletion notice, the cancellation notice).
//
// This package is transport-agnostic: it defines the Sender interface plus a Noop
// implementation for the open-source/local build, where the export bundle is written
// to the configured file store and its link is logged rather than emailed. A real
// transport (e.g. Amazon SES) is provided privately by registering a constructor into
// the New factory var below via an init(), so linking that implementation swaps the
// concrete Sender with no changes to the account-export handler or server wiring.
package email

import (
	"context"
	"time"

	"go.uber.org/zap"
)

// ExportKind says which export an ExportReadyData announces.
type ExportKind string

const (
	// ExportKindAccount is the account export: conversations, personalities and memories, with a
	// files inventory. The zero value reads as this, so existing senders keep working.
	ExportKindAccount ExportKind = ""
	// ExportKindFiles is the files export: the bytes of the user's files, in one or more parts.
	ExportKindFiles ExportKind = "files"
)

// ExportPart is one downloadable part of a multi-part export. SizeBytes is the part's download
// (ZIP) size.
type ExportPart struct {
	Number    int
	URL       string
	SizeBytes int64
}

// ExportReadyData is the template data for the "your export is ready" email.
type ExportReadyData struct {
	Username   string
	BundleURL  string
	ExpiresAt  time.Time
	FilesCount int
	// Kind is which export this is; the account export leaves it empty.
	Kind ExportKind
	// Parts lists every part of a files export, in order; BundleURL is the first part's URL. A
	// sender that renders only BundleURL delivers just part 1, so a files-aware sender must list
	// all of them. Empty for the account export, which is a single archive.
	Parts []ExportPart
	// TotalBytes is the size of the exported files themselves (0 for the account export). Each
	// part's SizeBytes is its download size instead, which is smaller where text was compressed.
	TotalBytes int64
	// MissingCount is how many files of a files export had no stored object: listed in the
	// manifest as missing, with no bytes. 0 for the account export.
	MissingCount int
}

// AccountDeletionCodeData is the template data for the account-deletion verification code.
type AccountDeletionCodeData struct {
	Username  string
	Code      string
	ExpiresAt time.Time
	// GraceDays is how long the account stays restorable once the deletion is confirmed.
	GraceDays int
}

// AccountDeletionScheduledData is the template data for "your account will be deleted on ...".
type AccountDeletionScheduledData struct {
	Username     string
	ScheduledFor time.Time
}

// AccountDeletionCancelledData is the template data for "your account's deletion was cancelled".
type AccountDeletionCancelledData struct {
	Username string
}

// Sender delivers account notifications. Implementations: a private transport (e.g. SES)
// for hosted deployments, and NoopSender for the open-source/local build.
type Sender interface {
	SendExportReady(ctx context.Context, to string, data ExportReadyData) error
	// SendAccountDeletionCode sends the code that confirms an account deletion. The code is
	// the proof the requester controls the account's mailbox, so it is only ever emailed.
	SendAccountDeletionCode(ctx context.Context, to string, data AccountDeletionCodeData) error
	// SendAccountDeletionScheduled confirms a deletion was scheduled and says how to undo it.
	SendAccountDeletionScheduled(ctx context.Context, to string, data AccountDeletionScheduledData) error
	// SendAccountDeletionCancelled tells the owner a scheduled deletion was cancelled, so a
	// restore they did not make is noticed.
	SendAccountDeletionCancelled(ctx context.Context, to string, data AccountDeletionCancelledData) error
}

// New constructs the production Sender. It is nil in builds that do not link an email
// implementation (e.g. the open-source build), where callers fall back to NoopSender —
// the emailed link is a hosted-deployment feature, not a requirement to run the app.
// The implementation owns all of its own configuration (verified From identity, region),
// reading it from the environment at construction time, and returns nil when it is
// unconfigured or fails to initialize. The private implementation sets this in its init().
var New func(logger *zap.Logger) Sender

// NoopSender logs instead of sending — used when no email transport is linked/configured
// (open-source and local dev). The export bundle still lands in the file store; the logged
// link is how the operator retrieves it.
type NoopSender struct{ Logger *zap.Logger }

func (n NoopSender) SendExportReady(_ context.Context, to string, data ExportReadyData) error {
	if n.Logger == nil {
		return nil
	}
	if len(data.Parts) == 0 {
		n.Logger.Info("export-ready email (noop; no email transport configured)",
			zap.String("to", to), zap.String("kind", string(data.Kind)), zap.String("bundle_url", data.BundleURL))
		return nil
	}
	for _, p := range data.Parts {
		n.Logger.Info("export-ready email (noop; no email transport configured)",
			zap.String("to", to), zap.String("kind", string(data.Kind)),
			zap.Int("part", p.Number), zap.Int("parts", len(data.Parts)), zap.String("bundle_url", p.URL))
	}
	return nil
}

// SendAccountDeletionCode logs the code instead of emailing it. In a build without an email
// transport (open source, local dev) the server log is the only out-of-band channel there is, the
// same one the export link uses: whoever runs the server reads the code there and passes it on.
// It is logged at Warn so it shows under a default log level.
func (n NoopSender) SendAccountDeletionCode(_ context.Context, to string, data AccountDeletionCodeData) error {
	if n.Logger != nil {
		n.Logger.Warn("account-deletion code (noop; no email transport configured)",
			zap.String("to", to), zap.String("code", data.Code), zap.Time("expires_at", data.ExpiresAt))
	}
	return nil
}

func (n NoopSender) SendAccountDeletionScheduled(_ context.Context, to string, data AccountDeletionScheduledData) error {
	if n.Logger != nil {
		n.Logger.Info("account-deletion scheduled email (noop; no email transport configured)",
			zap.String("to", to), zap.Time("scheduled_for", data.ScheduledFor))
	}
	return nil
}

func (n NoopSender) SendAccountDeletionCancelled(_ context.Context, to string, _ AccountDeletionCancelledData) error {
	if n.Logger != nil {
		n.Logger.Info("account-deletion cancelled email (noop; no email transport configured)", zap.String("to", to))
	}
	return nil
}
