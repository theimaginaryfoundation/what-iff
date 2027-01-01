package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/filecomments"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"
)

type createChatMessageRequest struct {
	Message        string                   `json:"message"`
	Origin         models.MessageOrigin     `json:"origin"`
	ResponseID     *string                  `json:"response_id,omitempty"`
	Attachments    []*models.FileAttachment `json:"attachments,omitempty"`
	Rituals        []*models.Ritual         `json:"rituals,omitempty"`
	ClientTimezone string                   `json:"client_timezone,omitempty"`
	// Steer: sent while a turn in the chat is still running, for that turn to take in at its next
	// step (ADR 0x042); it runs as its own turn if the running one finishes first.
	Steer bool `json:"steer,omitempty"`
	// Comment: the message is a document comment that mentioned the agent (ADR 0x046); Message
	// is the comment's text.
	Comment *commentMessageRequest `json:"comment,omitempty"`
}

// commentMessageRequest is the document comment a message was sent from: where it is, and the
// thread before it as the comments panel shows it.
type commentMessageRequest struct {
	FileID    uuid.UUID                     `json:"file_id"`
	ThreadID  string                        `json:"thread_id"`
	CommentID string                        `json:"comment_id"`
	Quote     string                        `json:"quote"`
	Earlier   []filecomments.MentionComment `json:"earlier"`
	// ProjectFolder is the gallery folder of the page a comment on a page's element is about (ADR
	// 0x050 §5), and PageFiles the files the page loaded: mentioning the agent lets it change those
	// of them in the folder, as the element may be made by any of them.
	ProjectFolder string      `json:"project_folder,omitempty"`
	PageFiles     []uuid.UUID `json:"page_files,omitempty"`
}

// CreateChatMessage creates a new chat message from the user and initiates the agent processing
func (h *Handler) CreateChatMessage(w http.ResponseWriter, r *http.Request) {
	if _, ok := middleware.GetUserIDFromContext(r.Context()); !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	vars := mux.Vars(r)
	chatIDStr := vars["chatId"]

	chatID, err := uuid.Parse(chatIDStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return
	}

	// Parse request body
	var req createChatMessageRequest
	if err := json.NewDecoder(handlerutils.JSONBody(w, r)).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}
	if handlerutils.RespondIfMessageTooLong(w, h.logger, req.Message) {
		return
	}

	// Usage limits are enforced end-to-end by the agent's metered path (the meter's
	// gate → usage accounting), which returns agent.ErrQuotaExceeded below when a
	// limit is reached. Imported conversations write message rows but are never
	// metered, so they do not affect usage limits.

	msg := models.ChatMessage{
		ChatID:      chatID,
		Message:     req.Message,
		Origin:      req.Origin,
		ResponseID:  req.ResponseID,
		Attachments: req.Attachments,
		Rituals:     req.Rituals,
		Steer:       req.Steer,
	}
	undoComment := func() {}
	if req.Comment != nil {
		undo, status, err := h.attachComment(r.Context(), &msg, req.Comment)
		if err != nil {
			handlerutils.RespondWithError(w, h.logger, status, handlerutils.CodeNotSet, err.Error(), nil)
			return
		}
		undoComment = undo
	}

	// Call the agent to handle the message. Prefer client timezone when provided.
	// The authenticated user's saved timezone (if any) is injected into context by AuthMiddleware.
	ctx := r.Context()
	if req.ClientTimezone != "" {
		ctx = context.WithValue(ctx, middleware.ClientTimezoneKey, req.ClientTimezone)
	}
	if h.messageAgent == nil {
		undoComment()
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Message agent not configured", nil)
		return
	}

	response, err := h.messageAgent.HandleUserMessage(metering.WithTurnSource(ctx, metering.TurnSourceApp), msg)
	if err != nil {
		// The comment was not sent, so the agent was not asked to change its file.
		undoComment()
		if errors.Is(err, datastore.ErrChatNotFound) {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat not found", err)
			return
		}
		if errors.Is(err, agent.ErrQuotaExceeded) {
			handlerutils.RespondWithError(w, h.logger, http.StatusTooManyRequests, models.ErrCodeQuotaExceeded,
				"You're out of credits.", nil)
			return
		}
		if handlerutils.RespondIfAccountRefused(w, h.logger, err) {
			return
		}
		if handlerutils.RespondIfPlanLimited(w, h.logger, err) {
			return
		}
		if handlerutils.RespondIfMessageLinkMissing(w, h.logger, err) {
			return
		}
		if handlerutils.RespondIfModerationRefused(w, h.logger, err) {
			return
		}
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to process message", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusAccepted, response)
}

// RetryChatMessage POST /chat/{chatId}/chat-message/{messageId}/retry — re-run generation for an existing user turn.
func (h *Handler) RetryChatMessage(w http.ResponseWriter, r *http.Request) {
	if _, ok := middleware.GetUserIDFromContext(r.Context()); !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	vars := mux.Vars(r)
	chatID, err := uuid.Parse(vars["chatId"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return
	}
	messageID, err := uuid.Parse(vars["messageId"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid message ID", err)
		return
	}
	if h.messageAgent == nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Message agent not configured", nil)
		return
	}
	resp, err := h.messageAgent.RetryUserChatMessage(metering.WithTurnSource(r.Context(), metering.TurnSourceApp), chatID, messageID)
	if err != nil {
		if errors.Is(err, datastore.ErrChatMessageNotFound) {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat message not found", err)
			return
		}
		if errors.Is(err, agent.ErrRetryChatMismatch) {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat message not found in this chat", err)
			return
		}
		if errors.Is(err, agent.ErrRetryNotUserOrigin) {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Only user messages can be retried", err)
			return
		}
		if handlerutils.RespondIfAccountRefused(w, h.logger, err) {
			return
		}
		if handlerutils.RespondIfPlanLimited(w, h.logger, err) {
			return
		}
		if handlerutils.RespondIfModerationRefused(w, h.logger, err) {
			return
		}
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to retry message", err)
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusAccepted, resp)
}

// RegenerateChatMessage POST /chat/{chatId}/chat-message/{messageId}/regenerate — answer the chat's
// latest turn again. messageId is its user message; the reply it had is superseded (kept, but out of
// the thread) and a new run is started.
func (h *Handler) RegenerateChatMessage(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	vars := mux.Vars(r)
	chatID, err := uuid.Parse(vars["chatId"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return
	}
	messageID, err := uuid.Parse(vars["messageId"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid message ID", err)
		return
	}
	if h.messageAgent == nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Message agent not configured", nil)
		return
	}
	// RegenerateTurn finds the chat from the message, so the path's chat is checked here.
	msg, err := h.ds.GetChatMessage(r.Context(), userID, messageID)
	if err == nil && msg.ChatID != chatID {
		err = datastore.ErrChatMessageNotFound
	}
	var resp *models.ChatMessageResponse
	if err == nil {
		resp, err = h.messageAgent.RegenerateTurn(metering.WithTurnSource(r.Context(), metering.TurnSourceApp), messageID, nil)
	}
	if err != nil {
		h.respondRegenerateError(w, err)
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusAccepted, resp)
}

func (h *Handler) respondRegenerateError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, datastore.ErrChatMessageNotFound):
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat message not found in this chat", err)
	case errors.Is(err, agent.ErrTurnNotUserMessage):
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Only a user message's reply can be re-run", err)
	case errors.Is(err, agent.ErrTurnNotLatest), errors.Is(err, agent.ErrTurnSuperseded):
		handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, "Only the latest reply in a thread can be re-run", err)
	case errors.Is(err, agent.ErrTurnRunning):
		handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, "This thread is still working on a reply", err)
	case handlerutils.RespondIfAccountRefused(w, h.logger, err),
		handlerutils.RespondIfPlanLimited(w, h.logger, err),
		handlerutils.RespondIfModerationRefused(w, h.logger, err):
	default:
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to re-run the reply", err)
	}
}

// GetActiveChatMessageJob GET /chat/{chatId}/chat-message/{messageId}/active-job — non-terminal job for resume after refresh.
func (h *Handler) GetActiveChatMessageJob(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	vars := mux.Vars(r)
	chatID, err := uuid.Parse(vars["chatId"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return
	}
	messageID, err := uuid.Parse(vars["messageId"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid message ID", err)
		return
	}
	msg, err := h.ds.GetChatMessage(r.Context(), userID, messageID)
	if err != nil {
		if errors.Is(err, datastore.ErrChatMessageNotFound) {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat message not found", err)
			return
		}
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to load chat message", err)
		return
	}
	if msg.ChatID != chatID {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat message not found in this chat", nil)
		return
	}
	j, err := h.ds.FindLatestActiveChatMessageJob(r.Context(), userID, messageID)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to look up job", err)
		return
	}
	if j == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, models.ActiveChatMessageJobResponse{
		JobID:  j.ID,
		Status: j.Status,
	})
}

// GetActiveChatJob GET /chat/{chatId}/active-job — the turn job to follow in this chat
// (datastore.FindActiveTurnJobForChat): a user's turn, or a scheduled job's or webhook's run. Lets
// a client that returns to or watches a thread pick a running turn up without guessing which user
// message is still unanswered. 204 when nothing is in flight.
func (h *Handler) GetActiveChatJob(w http.ResponseWriter, r *http.Request) {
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
	j, err := h.ds.FindActiveTurnJobForChat(r.Context(), userID, chatID)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to look up job", err)
		return
	}
	if j == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	resp := models.ActiveChatMessageJobResponse{JobID: j.ID, Status: j.Status, JobType: j.JobType, JobRun: j.JobRun}
	// A scheduled or webhook background run is keyed by the chat itself: it answers no saved message.
	// This checks the reference, not the job type: a sync webhook run is an agent_job_run too, but
	// keyed by the user message it answers, and the client follows it as a plain turn.
	if messageID, err := uuid.Parse(j.Reference); err == nil && messageID != chatID {
		resp.MessageID = &messageID
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, resp)
}

// GetChatMessage handler function for GET /chat-message/{id}
func (h *Handler) GetChatMessage(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	id := mux.Vars(r)["id"]

	messageID, err := uuid.Parse(id)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat message ID", err)
		return
	}

	respMessage, err := h.ds.GetChatMessage(r.Context(), userID, messageID)
	if errors.Is(err, datastore.ErrChatMessageNotFound) {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat message not found", err)
		return
	} else if err != nil {
		h.logger.Error("failed to get chat message", zap.String("user_id", userID.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "failed to get chat message", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, respMessage)
}

// SetChatMessageBookmark toggles the bookmark flag on a message (PATCH
// /chat/{chatId}/chat-message/{messageId}/bookmark, body {"bookmarked": bool}) and returns
// the updated message. Ownership is enforced in the datastore via the chat→owner edge.
func (h *Handler) SetChatMessageBookmark(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	messageID, err := uuid.Parse(mux.Vars(r)["messageId"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat message ID", err)
		return
	}

	var req models.ChatMessageBookmarkRequest
	if err := json.NewDecoder(handlerutils.JSONBody(w, r)).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}

	updated, err := h.ds.SetChatMessageBookmarked(r.Context(), userID, messageID, req.Bookmarked)
	if errors.Is(err, datastore.ErrChatMessageNotFound) || ent.IsNotFound(err) {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat message not found", err)
		return
	} else if err != nil {
		h.logger.Error("failed to set message bookmark", zap.String("user_id", userID.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "failed to update bookmark", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, updated)
}

// GetChatMessageBookmarks returns every bookmarked message in a chat as lightweight snippets
// (GET /chat/{chatId}/bookmarks), in thread order. The complete set is returned regardless of
// message-list pagination so the navigator can jump to bookmarks not yet loaded in the client.
func (h *Handler) GetChatMessageBookmarks(w http.ResponseWriter, r *http.Request) {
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

	messages, err := h.ds.ListChatMessageBookmarks(r.Context(), userID, chatID)
	if err != nil {
		h.logger.Error("failed to list message bookmarks", zap.String("user_id", userID.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "failed to list bookmarks", err)
		return
	}

	bookmarks := make([]models.ChatMessageBookmark, 0, len(messages))
	for _, m := range messages {
		bookmarks = append(bookmarks, models.ChatMessageBookmark{
			ID:      m.ID,
			Origin:  m.Origin,
			Snippet: models.BookmarkSnippet(m.Message),
			SentAt:  m.SentAt,
		})
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, bookmarks)
}

// GetChatMessages handler function for GET /chat-message
func (h *Handler) GetChatMessages(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	vars := mux.Vars(r)
	chatIDStr := vars["chatId"]

	chatID, err := uuid.Parse(chatIDStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return
	}

	queryParams := r.URL.Query()

	page := handlerutils.ParseIntParam(queryParams.Get("page"), 1)
	pageSize := handlerutils.ParseIntParam(queryParams.Get("limit"), 10)

	origin := queryParams.Get("origin")
	searchQuery := queryParams.Get("search")
	minDateStr := queryParams.Get("min_date")
	maxDateStr := queryParams.Get("max_date")

	// include_total=false skips counting every message in the chat; the client pages on
	// next_cursor (empty when nothing older remains) instead. Omitted, total_count is returned
	// as before.
	filters := models.ChatMessageFilters{SkipTotal: queryParams.Get("include_total") == "false"}

	if origin != "" {
		msgOrigin := models.MessageOrigin(origin)
		filters.Origin = &msgOrigin
	}

	if searchQuery != "" {
		filters.Query = &searchQuery
	}

	if minDateStr != "" {
		minDate, err := time.Parse(time.RFC3339, minDateStr)
		if err == nil {
			filters.MinDate = &minDate
		}
	}

	if maxDateStr != "" {
		maxDate, err := time.Parse(time.RFC3339, maxDateStr)
		if err == nil {
			filters.MaxDate = &maxDate
		}
	}

	// A cursor requests keyset ("before") pagination — the batch strictly older than the token,
	// decoupled from page/limit offset math. Used by scroll-back and jump-to-bookmark so large
	// batches stay correct. When absent, fall back to page-number offset pagination.
	var messagePage *models.PaginatedResponse
	if cursor := queryParams.Get("cursor"); cursor != "" {
		beforeSentAt, beforeID, decodeErr := models.DecodeMessageCursor(cursor)
		if decodeErr != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid cursor", decodeErr)
			return
		}
		messagePage, err = h.ds.ListChatMessagesBefore(r.Context(), userID, chatID, beforeSentAt, beforeID, pageSize, filters)
	} else {
		messagePage, err = h.ds.ListChatMessages(r.Context(), userID, chatID, page, pageSize, filters)
	}
	if errors.Is(err, datastore.ErrChatNotFound) {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat not found", err)
		return
	}
	if err != nil {
		h.logger.Error("failed to list chat messages", zap.String("user_id", userID.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "failed to list chat messages", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, messagePage)
}
