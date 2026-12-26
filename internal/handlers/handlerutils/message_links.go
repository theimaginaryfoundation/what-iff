package handlerutils

import (
	"errors"
	"net/http"

	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
)

// RespondIfMessageLinkMissing answers 400 when a message names a file or skill the account does
// not have, and reports whether it did.
func RespondIfMessageLinkMissing(w http.ResponseWriter, logger *zap.Logger, err error) bool {
	switch {
	case errors.Is(err, datastore.ErrFileAttachmentNotFound):
		RespondWithError(w, logger, http.StatusBadRequest, CodeNotSet, "An attached file is not available", err)
	case errors.Is(err, datastore.ErrInvalidRequestBody):
		RespondWithError(w, logger, http.StatusBadRequest, CodeNotSet, "A skill on this message is not available", err)
	default:
		return false
	}
	return true
}
