package chat

import (
	"net/http"

	"github.com/google/uuid"
	"github.com/gorilla/mux"

	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
)

// expressionRunsLimit bounds how many of a chat's newest generate_expressions runs are listed.
const expressionRunsLimit = 20

// ListExpressionRuns returns the chat's newest generate_expressions runs that are generating or
// have candidates to keep, newest first. The web app shows a card for each run that no tool call in
// the thread already shows: a turn stopped mid-tool, or before its reply was saved, saves no tool
// call, but its run carries on (agent.ChatExpressionRuns).
func (h *Handler) ListExpressionRuns(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	chatID, err := uuid.Parse(mux.Vars(r)["chatId"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return
	}
	jobs, err := h.ds.ListChatExpressionCandidateJobs(r.Context(), userID, chatID, expressionRunsLimit)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "failed to list expression runs", err)
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, agent.ChatExpressionRuns(jobs))
}
