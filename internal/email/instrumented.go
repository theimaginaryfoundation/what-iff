package email

import (
	"context"

	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// opSendExportReady is the operation attribute for export-ready notifications.
const opSendExportReady = "send_export_ready"

// Operation attributes for the account-deletion messages.
const (
	opSendAccountDeletionCode      = "send_account_deletion_code"
	opSendAccountDeletionScheduled = "send_account_deletion_scheduled"
	opSendAccountDeletionCancelled = "send_account_deletion_cancelled"
)

// Instrument wraps s so each send records telemetry.DependencyDuration (through
// telemetry.Global()) with the given dependency (e.g. telemetry.DependencySES) and the send's
// operation (send_export_ready, send_account_deletion_*). Wrap only real transports: NoopSender makes no call worth timing.
func Instrument(s Sender, dependency string) Sender {
	if s == nil {
		return nil
	}
	return instrumentedSender{inner: s, dependency: dependency}
}

type instrumentedSender struct {
	inner      Sender
	dependency string
}

func (s instrumentedSender) SendExportReady(ctx context.Context, to string, data ExportReadyData) error {
	done := telemetry.Global().TimeDependency(ctx, s.dependency, opSendExportReady)
	err := s.inner.SendExportReady(ctx, to, data)
	done(err)
	return err
}

func (s instrumentedSender) SendAccountDeletionCode(ctx context.Context, to string, data AccountDeletionCodeData) error {
	done := telemetry.Global().TimeDependency(ctx, s.dependency, opSendAccountDeletionCode)
	err := s.inner.SendAccountDeletionCode(ctx, to, data)
	done(err)
	return err
}

func (s instrumentedSender) SendAccountDeletionScheduled(ctx context.Context, to string, data AccountDeletionScheduledData) error {
	done := telemetry.Global().TimeDependency(ctx, s.dependency, opSendAccountDeletionScheduled)
	err := s.inner.SendAccountDeletionScheduled(ctx, to, data)
	done(err)
	return err
}

func (s instrumentedSender) SendAccountDeletionCancelled(ctx context.Context, to string, data AccountDeletionCancelledData) error {
	done := telemetry.Global().TimeDependency(ctx, s.dependency, opSendAccountDeletionCancelled)
	err := s.inner.SendAccountDeletionCancelled(ctx, to, data)
	done(err)
	return err
}
