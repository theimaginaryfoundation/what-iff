package relaykit

import (
	"errors"
	"fmt"
	"net"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// LogUnreadBinding logs that a finished reply was not posted because its binding could not be read
// (the database, or a token that no longer decrypts). Nothing else records that: the reply has no
// outbound link yet. A binding the owner removed (gone, the relay's not-found error) is no failure, and
// is not logged.
func LogUnreadBinding(logger *zap.Logger, err, gone error, bindingID, messageID uuid.UUID) {
	if errors.Is(err, gone) {
		return
	}
	logger.Error("relay: could not read the channel's connection; the reply was not posted",
		zap.String("binding_id", bindingID.String()), zap.String("message_id", messageID.String()), zap.Error(err))
}

// NeverSent reports whether err is a connection that could not be opened (no DNS answer, refused,
// no route). The request never left, so the other side cannot have acted on it.
func NeverSent(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// Unconfirmed is err as a post is recorded with it: marked models.ErrPostUnconfirmed when, on this
// attempt or an earlier one, the other side may have taken the message (unsure).
func Unconfirmed(err error, unsure bool) error {
	if err == nil || !unsure {
		return err
	}
	return fmt.Errorf("%w: %w", models.ErrPostUnconfirmed, err)
}
