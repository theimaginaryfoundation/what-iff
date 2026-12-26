package relaykit

import (
	"errors"
	"fmt"
	"net"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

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
