package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/featuregate"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"
)

// chatNameTooLong is the answer to a name over models.MaxChatNameRunes.
const chatNameTooLong = "Chat name must be at most 200 characters"

const firstChatGreetingPromptLogContext = "first_chat_auto_greeting"

type chatUpdateRequest struct {
	Name            string     `json:"name"`
	LastMessageTime *time.Time `json:"last_message_time,omitempty"`
	ModelID         *uuid.UUID `json:"model_id,omitempty"`
	PersonalityID   *uuid.UUID `json:"personality_id,omitempty"`
	// DisabledTools, when set, replaces the chat's disabled-tools list.
	// Pass an empty array to re-enable all tools (use defaults).
	// Omit the field entirely to leave existing disabled-tools unchanged.
	DisabledTools *[]string `json:"disabled_tools,omitempty"`
	Tags          *[]string `json:"tags,omitempty"`
	IsFavorite    *bool     `json:"is_favorite,omitempty"`
	// ContextScope, when set, changes the chat's context scope. Omit to keep it. Only "account" is
	// accepted on an existing chat: a chat is sandboxed when it is created, never later.
	ContextScope *string `json:"context_scope,omitempty"`
	// ReasoningEffort / AgentLoop change the thread's turn settings (ADR 0x026). Omit to keep;
	// "" clears back to "not set".
	ReasoningEffort *string `json:"reasoning_effort,omitempty"`
	AgentLoop       *string `json:"agent_loop,omitempty"`
	// ContextDepth changes the thread's context depth (ADR 0x056). Omit to keep; "" clears it so
	// the thread follows its personality.
	ContextDepth *string `json:"context_depth,omitempty"`
	// GroupID moves the chat into that folder; "" takes it out of the one it is in. Omit to keep it.
	// A shared sandbox can't be moved into, and is left only with context_scope "account" (ADR 0x069).
	GroupID *string `json:"group_id,omitempty"`
}

type chatPatchRequest struct {
	Name            *string    `json:"name,omitempty"`
	LastMessageTime *time.Time `json:"last_message_time,omitempty"`
	ModelID         *uuid.UUID `json:"model_id,omitempty"`
	PersonalityID   *uuid.UUID `json:"personality_id,omitempty"`
	DisabledTools   *[]string  `json:"disabled_tools,omitempty"`
	Tags            *[]string  `json:"tags,omitempty"`
	IsFavorite      *bool      `json:"is_favorite,omitempty"`
	// ActiveMoodID updates the effective active mood used for generation.
	ActiveMoodID *uuid.UUID `json:"active_mood_id,omitempty"`
	// IsAutoMood controls mood policy: true=auto, false=manual.
	IsAutoMood *bool `json:"is_auto_mood,omitempty"`
	// ClearActiveMood, when true, explicitly clears the active mood (needed to distinguish
	// "omitted" from "clear" since ActiveMoodID is a pointer).
	ClearActiveMood bool `json:"clear_active_mood,omitempty"`
	// Archived hides the thread from default lists or restores it when set to false.
	Archived *bool `json:"archived,omitempty"`
	// ContextScope changes the chat's context scope. Only "account" is accepted on an existing
	// chat (leaving the sandbox takes effect on the next turn): a chat is sandboxed when it is
	// created, never later.
	ContextScope *string `json:"context_scope,omitempty"`
	// ReasoningEffort / AgentLoop change the thread's turn settings (ADR 0x026). Omit to keep;
	// "" clears back to "not set".
	ReasoningEffort *string `json:"reasoning_effort,omitempty"`
	AgentLoop       *string `json:"agent_loop,omitempty"`
	// ContextDepth changes the thread's context depth (ADR 0x056). Omit to keep; "" clears it so
	// the thread follows its personality.
	ContextDepth *string `json:"context_depth,omitempty"`
	// GroupID moves the chat into that folder; "" takes it out of the one it is in. Omit to keep it.
	// A shared sandbox can't be moved into, and is left only with context_scope "account" (ADR 0x069).
	GroupID *string `json:"group_id,omitempty"`
}

type markChatReadResponse struct {
	UpdatedCount int `json:"updated_count"`
}

// patchChatContextRequest carries the new scratchpad text and, optionally, the personality and scope
// of the scratchpad it was edited from (as GET answered them) and what that said.
type patchChatContextRequest struct {
	ActiveScratchpad *string              `json:"active_scratchpad"`
	EditedFrom       *string              `json:"edited_from"`
	PersonalityID    *uuid.UUID           `json:"personality_id"`
	ContextScope     *models.ContextScope `json:"context_scope"`
}

// editsScratchpadOf reports whether the text was edited from the scratchpad chat uses. A request
// that does not say where its text came from is taken at its word.
func (r patchChatContextRequest) editsScratchpadOf(chat *models.Chat) bool {
	if r.PersonalityID != nil && *r.PersonalityID != chat.PersonalityID {
		return false
	}
	return r.ContextScope == nil || r.ContextScope.OrDefault() == chat.ContextScope.OrDefault()
}

// CreateChat creates a new chat session
func (h *Handler) CreateChat(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	// Parse request body
	var req models.Chat
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}

	// Validate required fields
	if req.Name == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Chat name is required", nil)
		return
	}
	if utf8.RuneCountInString(req.Name) > models.MaxChatNameRunes {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, chatNameTooLong, nil)
		return
	}
	normalizedTags, err := modeltypes.NormalizeAndValidateChatTags(req.Tags)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), nil)
		return
	}
	req.Tags = normalizedTags
	if req.ContextScope != "" {
		scope, ok := models.ParseContextScope(string(req.ContextScope))
		if !ok {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "context_scope must be account or sandbox", nil)
			return
		}
		req.ContextScope = scope
	}
	if err := req.TurnSettingValues.Validate(); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), nil)
		return
	}
	req.TurnSettingValues = req.TurnSettingValues.Normalized()
	if err := models.ValidateContextDepth(req.ContextDepth); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), nil)
		return
	}
	// disabled_tools is not part of the create API (set it with PATCH); the datastore honours it
	// only for threads the server creates itself, and gives a new sandbox its own defaults.
	req.DisabledTools = nil

	// Create chat
	chat, err := h.ds.CreateChat(r.Context(), userID, req)
	if h.respondToGroupError(w, err) {
		return
	} else if err == datastore.ErrPersonalityNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Personality not found", nil)
		return
	} else if err == datastore.ErrModelNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Model not found", nil)
		return
	} else if err == datastore.ErrExperimentalModelNotAllowed {
		handlerutils.RespondWithError(w, h.logger, http.StatusForbidden, handlerutils.CodeNotSet, "Experimental models are not enabled for this account", nil)
		return
	} else if err != nil {
		h.logger.Error("failed to create chat",
			zap.String("user_id", userID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to create chat", err)
		return
	}
	// A sandbox starts with no connectors: the owner's default-enabled MCP servers would run with
	// the owner's credentials for whoever can talk in the sandbox. The owner attaches one on purpose.
	if featuregate.IsEntitled(r.Context(), userID) && !chat.IsSandboxed() {
		defaultServers, err := h.ds.ListDefaultEnabledMCPServers(r.Context(), userID)
		if err != nil {
			h.logger.Warn("failed to list default-enabled mcp servers",
				zap.String("user_id", userID.String()),
				zap.Error(err))
		} else {
			for _, server := range defaultServers {
				if server == nil {
					continue
				}
				if err := h.ds.AddMCPServerToChat(r.Context(), userID, chat.ID, server.ID); err != nil {
					h.logger.Warn("failed to auto-associate mcp server to new chat",
						zap.String("user_id", userID.String()),
						zap.String("chat_id", chat.ID.String()),
						zap.String("mcp_server_id", server.ID.String()),
						zap.Error(err))
				}
			}
		}
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusCreated, chat)
}

func (h *Handler) resolveFirstChatGreetingModelID(ctx context.Context, userID uuid.UUID) *uuid.UUID {
	model, err := h.ds.GetModelByName(ctx, agent.FirstChatGreetingModelName)
	if err != nil {
		if err != datastore.ErrModelNotFound {
			h.logger.Warn("failed to resolve preferred model for first chat greeting; using chat default model",
				zap.String("context", firstChatGreetingPromptLogContext),
				zap.String("user_id", userID.String()),
				zap.String("model_name", agent.FirstChatGreetingModelName),
				zap.Error(err))
		}
		return nil
	}
	if model == nil {
		return nil
	}
	return &model.ID
}

// ListChats returns a paginated list of chats for the authenticated user
func (h *Handler) ListChats(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	queryParams := r.URL.Query()

	// Parse pagination parameters
	page := handlerutils.ParseIntParam(queryParams.Get("page"), 1)
	pageSize := handlerutils.ParseIntParam(queryParams.Get("limit"), 10)

	// Parse filter parameters
	name := queryParams.Get("name")
	searchQuery := queryParams.Get("search")
	tagFilter := queryParams.Get("tag")
	personalityIDRaw := queryParams.Get("personality_id")
	isFavoriteRaw := queryParams.Get("is_favorite")
	archivedRaw := queryParams.Get("archived")
	hasMessagesRaw := queryParams.Get("has_messages")
	minDateStr := queryParams.Get("min_date")
	maxDateStr := queryParams.Get("max_date")
	sourceFilter := queryParams.Get("source")
	idsRaw := queryParams.Get("ids")
	groupIDRaw := strings.TrimSpace(queryParams.Get("group_id"))
	// has_hotkeys handled in GetAvailableRituals parsing below per-endpoint

	filters := models.ChatFilters{}

	if sourceFilter = strings.TrimSpace(sourceFilter); sourceFilter != "" {
		filters.Source = &sourceFilter
	}

	if name = strings.TrimSpace(name); name != "" {
		filters.Name = &name
	}

	if searchQuery = strings.TrimSpace(searchQuery); searchQuery != "" {
		filters.Query = &searchQuery
	}

	if tagFilter = strings.TrimSpace(tagFilter); tagFilter != "" {
		filters.Tag = &tagFilter
	}

	if personalityIDRaw = strings.TrimSpace(personalityIDRaw); personalityIDRaw != "" {
		personalityID, err := uuid.Parse(personalityIDRaw)
		if err != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid personality_id", err)
			return
		}
		filters.PersonalityID = &personalityID
	}

	if isFavoriteRaw = strings.TrimSpace(isFavoriteRaw); isFavoriteRaw != "" {
		isFavorite, err := strconv.ParseBool(isFavoriteRaw)
		if err != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid is_favorite", err)
			return
		}
		filters.IsFavorite = &isFavorite
	}

	if archivedRaw = strings.TrimSpace(archivedRaw); archivedRaw != "" {
		archived, err := strconv.ParseBool(archivedRaw)
		if err != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid archived", err)
			return
		}
		filters.Archived = &archived
	}

	if hasMessagesRaw = strings.TrimSpace(hasMessagesRaw); hasMessagesRaw != "" {
		hasMessages, err := strconv.ParseBool(hasMessagesRaw)
		if err != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid has_messages", err)
			return
		}
		filters.HasMessages = &hasMessages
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

	if idsRaw = strings.TrimSpace(idsRaw); idsRaw != "" {
		const maxListChatIDs = 200
		parts := strings.Split(idsRaw, ",")
		ids := make([]uuid.UUID, 0, len(parts))
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			id, err := uuid.Parse(part)
			if err != nil {
				handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid ids parameter", err)
				return
			}
			ids = append(ids, id)
			if len(ids) > maxListChatIDs {
				handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Too many ids (max 200)", nil)
				return
			}
		}
		if len(ids) > 0 {
			filters.IDs = ids
		}
	}
	if groupIDRaw == "none" {
		filters.Ungrouped = true
	} else if groupIDRaw != "" {
		groupID, err := uuid.Parse(groupIDRaw)
		if err != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid group_id", err)
			return
		}
		filters.GroupID = &groupID
	}
	// (has_hotkeys handled in GetAvailableRituals where applicable)

	// Get paginated chats
	chatPage, err := h.ds.ListChats(r.Context(), userID, page, pageSize, filters)
	if err != nil {
		h.logger.Error("failed to list chats",
			zap.String("user_id", userID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to list chats", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, chatPage)
}

// GetChat retrieves a specific chat by ID
func (h *Handler) GetChat(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	// Get chat ID from URL
	vars := mux.Vars(r)
	chatIDStr, ok := vars["id"]
	if !ok || chatIDStr == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Chat ID is required", nil)
		return
	}

	chatID, err := uuid.Parse(chatIDStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return
	}

	// Get chat
	chat, err := h.ds.GetChat(r.Context(), userID, chatID)
	if ent.IsNotFound(err) || err == datastore.ErrChatNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat not found", err)
		return
	} else if err != nil {
		h.logger.Error("failed to get chat",
			zap.String("user_id", userID.String()),
			zap.String("chat_id", chatID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to get chat", err)
		return
	}

	// Lazy rehydration: opening an imported thread that was restored from the archive is the signal
	// that the user means to talk in it, so summarize it now (and seed memories) rather than when it
	// was unarchived, which would run for every thread of a bulk restore. The first turn waits for
	// the summary (see WaitForThreadRehydration). Archived threads open read-only and never start it.
	h.startRehydrationIfNeeded(r.Context(), userID, chat)

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, chat)
}

// GetChatContext returns the current scratchpad + summary for a chat.
func (h *Handler) GetChatContext(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	// Get chat ID from URL
	vars := mux.Vars(r)
	chatIDStr, ok := vars["id"]
	if !ok || chatIDStr == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Chat ID is required", nil)
		return
	}

	chatID, err := uuid.Parse(chatIDStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return
	}

	contextPayload, err := h.ds.GetChatContext(r.Context(), userID, chatID)
	if ent.IsNotFound(err) || err == datastore.ErrChatNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat not found", err)
		return
	} else if err != nil {
		h.logger.Error("failed to get chat context",
			zap.String("chat_id", chatID.String()),
			zap.String("user_id", userID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to load chat context", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, contextPayload)
}

// PatchChatContext updates the active scratchpad for the chat's active personality.
// v1 semantics are last-write-wins, except that text edited from a scratchpad the chat no longer
// uses is refused with 409, and in a sandbox so is a save that says what it was edited from when
// that would undo another change: other threads may write the same scratchpad (ADR 0x069).
func (h *Handler) PatchChatContext(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	vars := mux.Vars(r)
	chatIDStr, ok := vars["id"]
	if !ok || chatIDStr == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Chat ID is required", nil)
		return
	}

	chatID, err := uuid.Parse(chatIDStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return
	}

	var req patchChatContextRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}
	if req.ActiveScratchpad == nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "active_scratchpad is required", nil)
		return
	}

	chat, err := h.ds.GetChat(r.Context(), userID, chatID)
	if ent.IsNotFound(err) || err == datastore.ErrChatNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat not found", err)
		return
	} else if err != nil {
		h.logger.Error("failed to load chat before context patch",
			zap.String("chat_id", chatID.String()),
			zap.String("user_id", userID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to patch chat context", err)
		return
	}
	if chat.PersonalityID == uuid.Nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat personality not found", datastore.ErrPersonalityNotFound)
		return
	}
	if !req.editsScratchpadOf(chat) {
		handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, "This thread uses a different scratchpad than the one you edited; reload its context", nil)
		return
	}

	switch {
	// The personality's scratchpad is shared by every thread of the personality, so a sandbox saves to
	// its own scratchpad for this personality instead.
	case chat.IsSandboxed() && req.EditedFrom != nil:
		err = h.ds.EditSandboxScratchpad(r.Context(), userID, chat.ID, chat.PersonalityID, *req.EditedFrom, *req.ActiveScratchpad)
	case chat.IsSandboxed():
		err = h.ds.UpdateSandboxScratchpad(r.Context(), userID, chat.ID, chat.PersonalityID, *req.ActiveScratchpad)
	default:
		_, err = h.ds.UpdatePersonalityScratchpad(r.Context(), userID, models.Personality{
			ID:         chat.PersonalityID,
			Scratchpad: *req.ActiveScratchpad,
		})
	}
	if errors.Is(err, datastore.ErrChatNotSandboxed) {
		// The thread left the sandbox between the load and the save; saving the sandbox's text to
		// the personality's scratchpad is not what was asked, so refuse.
		handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, "The thread has left the sandbox; reload its context", err)
		return
	}
	if errors.Is(err, datastore.ErrScratchpadChanged) {
		handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, "These notes were changed somewhere else while you were editing them", err)
		return
	}
	if ent.IsNotFound(err) || err == datastore.ErrPersonalityNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Personality not found", err)
		return
	} else if err != nil {
		h.logger.Error("failed to update scratchpad from chat context patch",
			zap.String("chat_id", chatID.String()),
			zap.String("user_id", userID.String()),
			zap.String("personality_id", chat.PersonalityID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to patch chat context", err)
		return
	}

	contextPayload, err := h.ds.GetChatContext(r.Context(), userID, chatID)
	if ent.IsNotFound(err) || err == datastore.ErrChatNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat not found", err)
		return
	} else if err != nil {
		h.logger.Error("failed to reload chat context after patch",
			zap.String("chat_id", chatID.String()),
			zap.String("user_id", userID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to patch chat context", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, contextPayload)
}

// UpdateChat updates an existing chat
func (h *Handler) UpdateChat(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	// Get chat ID from URL
	vars := mux.Vars(r)
	chatIDStr, ok := vars["id"]
	if !ok || chatIDStr == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Chat ID is required", nil)
		return
	}

	chatID, err := uuid.Parse(chatIDStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return
	}

	// Parse request body
	var req chatUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}

	// PUT is a patch whose name is required.
	if strings.TrimSpace(req.Name) == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Chat name is required", nil)
		return
	}
	h.saveChatPatch(w, r, userID, chatID, chatPatchRequest{
		Name:            &req.Name,
		LastMessageTime: req.LastMessageTime,
		ModelID:         req.ModelID,
		PersonalityID:   req.PersonalityID,
		DisabledTools:   req.DisabledTools,
		Tags:            req.Tags,
		IsFavorite:      req.IsFavorite,
		ContextScope:    req.ContextScope,
		ReasoningEffort: req.ReasoningEffort,
		AgentLoop:       req.AgentLoop,
		ContextDepth:    req.ContextDepth,
		GroupID:         req.GroupID,
	})
}

// PatchChat partially updates an existing chat.
// Omitted fields are preserved.
func (h *Handler) PatchChat(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	// Get chat ID from URL
	vars := mux.Vars(r)
	chatIDStr, ok := vars["id"]
	if !ok || chatIDStr == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Chat ID is required", nil)
		return
	}

	chatID, err := uuid.Parse(chatIDStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return
	}

	// Parse request body
	var req chatPatchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}

	// Must include at least one field to patch.
	if req == (chatPatchRequest{}) {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "No fields to update", nil)
		return
	}

	h.saveChatPatch(w, r, userID, chatID, req)
}

// saveChatPatch applies the sent fields of req to the stored chat, saves it and writes the
// response, for both PUT and PATCH.
func (h *Handler) saveChatPatch(w http.ResponseWriter, r *http.Request, userID, chatID uuid.UUID, req chatPatchRequest) {
	// Load existing chat so omitted fields don't get reset.
	existing, err := h.ds.GetChat(r.Context(), userID, chatID)
	if ent.IsNotFound(err) || err == datastore.ErrChatNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat not found", err)
		return
	} else if err != nil {
		h.logger.Error("failed to get chat for update",
			zap.String("user_id", userID.String()),
			zap.String("chat_id", chatID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to update chat", err)
		return
	}

	updated, ok := h.applyChatPatch(w, existing, req)
	if !ok {
		return
	}

	// Update chat
	chat, err := h.ds.UpdateChat(r.Context(), userID, updated)
	if h.respondToGroupError(w, err) {
		return
	} else if ent.IsNotFound(err) || err == datastore.ErrChatNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat not found", err)
		return
	} else if err == datastore.ErrPersonalityNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "That personality is not available", err)
		return
	} else if err == datastore.ErrModelNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "That model is not available", err)
		return
	} else if err == datastore.ErrMoodNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid mood for chat personality", err)
		return
	} else if err == datastore.ErrFavoriteLimitExceeded {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "You can only favorite up to 10 chats", err)
		return
	} else if err == datastore.ErrExperimentalModelNotAllowed {
		handlerutils.RespondWithError(w, h.logger, http.StatusForbidden, handlerutils.CodeNotSet, "Experimental models are not enabled for this account", err)
		return
	} else if err != nil {
		h.logger.Error("failed to update chat",
			zap.String("user_id", userID.String()),
			zap.String("chat_id", chatID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to update chat", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, chat)
}

// applyChatPatch returns a copy of existing with the sent fields of req applied. When it returns
// false the response has been written.
func (h *Handler) applyChatPatch(w http.ResponseWriter, existing *models.Chat, req chatPatchRequest) (models.Chat, bool) {
	updated := *existing

	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Chat name is required", nil)
			return updated, false
		}
		if utf8.RuneCountInString(name) > models.MaxChatNameRunes {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, chatNameTooLong, nil)
			return updated, false
		}
		updated.Name = name
	}

	// Nil means "omitted" to the datastore: writing the loaded time back would undo the one a turn
	// running meanwhile has just stored.
	updated.LastMessageTime = req.LastMessageTime

	if req.ModelID != nil {
		updated.ModelID = *req.ModelID
	}

	personalityChanged := false
	if req.PersonalityID != nil {
		personalityChanged = existing.PersonalityID != *req.PersonalityID
		updated.PersonalityID = *req.PersonalityID
	}

	if req.DisabledTools != nil {
		updated.DisabledTools = *req.DisabledTools
	}
	if req.Tags != nil {
		normalizedTags, err := modeltypes.NormalizeAndValidateChatTags(*req.Tags)
		if err != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), nil)
			return updated, false
		}
		updated.Tags = normalizedTags
	}
	// Nil means "omitted" to the datastore, which then skips the favorite limit check.
	updated.IsFavorite = req.IsFavorite

	if req.ClearActiveMood {
		updated.ActiveMoodID = nil
		updated.IsAutoMood = true
	} else if req.ActiveMoodID != nil {
		updated.ActiveMoodID = req.ActiveMoodID
	} else if personalityChanged {
		// Moods are personality-scoped: a mood pinned under the previous personality
		// is not attached to the new one and would fail UpdateChat's mood invariant
		// (ErrMoodNotFound), silently reverting the personality change. Reset to Auto
		// unless the same request explicitly sets a mood.
		updated.ActiveMoodID = nil
		updated.IsAutoMood = true
	}
	if req.IsAutoMood != nil {
		updated.IsAutoMood = *req.IsAutoMood
	}
	if req.Archived != nil {
		updated.Archived = req.Archived
	}
	if req.ContextScope != nil {
		if !h.applyContextScopeChange(w, existing, &updated, *req.ContextScope) {
			return updated, false
		}
	}
	if !h.applyTurnSettingChanges(w, &updated, req.ReasoningEffort, req.AgentLoop) {
		return updated, false
	}
	if !h.applyContextDepthChange(w, &updated, req.ContextDepth) {
		return updated, false
	}
	if !h.applyGroupChange(w, &updated, req.GroupID) {
		return updated, false
	}

	return updated, true
}

// startRehydrationIfNeeded starts the one-time summary for an unarchived imported thread that has
// none, and reflects that on chat so the response shows it as pending.
func (h *Handler) startRehydrationIfNeeded(ctx context.Context, userID uuid.UUID, chat *models.Chat) {
	if h.agent != nil && needsRehydration(chat) && h.agent.EnqueueThreadRehydration(ctx, userID, chat.ID, false) {
		chat.RehydrationState = models.RehydrationStatePending
	}
}

// RehydrateChat starts the one-time summary (and memory seeding) for an imported thread right away,
// for callers that already know the user wants it ready, like the post-import "prepare" picker.
// It is a no-op for a thread that is archived, not imported, or already summarized or in flight.
func (h *Handler) RehydrateChat(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	chatID, err := uuid.Parse(mux.Vars(r)["id"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return
	}

	chat, err := h.ds.GetChat(r.Context(), userID, chatID)
	if ent.IsNotFound(err) || err == datastore.ErrChatNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat not found", err)
		return
	} else if err != nil {
		h.logger.Error("failed to get chat for rehydration",
			zap.String("user_id", userID.String()),
			zap.String("chat_id", chatID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to get chat", err)
		return
	}

	h.startRehydrationIfNeeded(r.Context(), userID, chat)
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, chat)
}

// needsRehydration reports whether an imported thread still needs its one-time lazy summary: it is
// unarchived, was imported, has no checkpoint yet and is not already being summarized or done.
// The atomic claim in the datastore is authoritative; this just spares plain threads the write.
func needsRehydration(chat *models.Chat) bool {
	if chat.Source == nil || *chat.Source == "" {
		return false
	}
	if chat.Archived != nil && *chat.Archived {
		return false
	}
	switch chat.RehydrationState {
	case models.RehydrationStatePending, models.RehydrationStateProcessing, models.RehydrationStateReady:
		return false
	}
	return chat.CheckpointSummary == ""
}

// MarkChatRead marks all unread assistant messages in a chat as read.
func (h *Handler) MarkChatRead(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	vars := mux.Vars(r)
	chatIDStr, ok := vars["id"]
	if !ok || chatIDStr == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Chat ID is required", nil)
		return
	}

	chatID, err := uuid.Parse(chatIDStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return
	}

	updatedCount, err := h.ds.MarkChatMessagesRead(r.Context(), userID, chatID)
	if ent.IsNotFound(err) || err == datastore.ErrChatNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat not found", err)
		return
	}
	if err != nil {
		h.logger.Error("failed to mark chat read",
			zap.String("user_id", userID.String()),
			zap.String("chat_id", chatID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to mark chat as read", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, markChatReadResponse{
		UpdatedCount: updatedCount,
	})
}

// MarkAllChatsRead marks every unread assistant message across all of the
// caller's chats (archived included) as read in one all-or-nothing update.
func (h *Handler) MarkAllChatsRead(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	updatedCount, err := h.ds.MarkAllChatMessagesRead(r.Context(), userID)
	if err != nil {
		h.logger.Error("failed to mark all chats read",
			zap.String("user_id", userID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to mark all chats as read", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, markChatReadResponse{
		UpdatedCount: updatedCount,
	})
}

// DeleteChat deletes a chat and all its messages
func (h *Handler) DeleteChat(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	// Get chat ID from URL
	vars := mux.Vars(r)
	chatIDStr, ok := vars["id"]
	if !ok || chatIDStr == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Chat ID is required", nil)
		return
	}

	chatID, err := uuid.Parse(chatIDStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return
	}

	// The cascade below deletes the chat's attachment rows without touching the object store, so
	// read them first and release their objects afterwards. A failed read only leaves the
	// objects orphaned; it must not block the delete.
	attachments, err := h.ds.ListChatFileAttachmentObjectRefs(r.Context(), userID, chatID)
	if err != nil {
		h.logger.Warn("failed to list chat attachments for object cleanup",
			zap.String("user_id", userID.String()),
			zap.String("chat_id", chatID.String()),
			zap.Error(err))
	}

	// Delete chat
	err = h.ds.DeleteChat(r.Context(), userID, chatID)
	if ent.IsNotFound(err) || err == datastore.ErrChatNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat not found", err)
		return
	} else if err != nil {
		h.logger.Error("failed to delete chat",
			zap.String("user_id", userID.String()),
			zap.String("chat_id", chatID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to delete chat", err)
		return
	}

	storage.ReleaseAttachmentObjects(context.WithoutCancel(r.Context()), h.logger, h.objectStore(), h.ds, userID, attachments)

	w.WriteHeader(http.StatusNoContent)
}

// GetAvailableRituals returns a paginated list of rituals available for a specific chat
func (h *Handler) GetAvailableRituals(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	// Get chat ID from URL
	vars := mux.Vars(r)
	chatIDStr, ok := vars["chatId"]
	if !ok || chatIDStr == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Chat ID is required", nil)
		return
	}

	chatID, err := uuid.Parse(chatIDStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return
	}

	queryParams := r.URL.Query()

	// Parse pagination parameters
	page := handlerutils.ParseIntParam(queryParams.Get("page"), 1)
	pageSize := handlerutils.ParseIntParam(queryParams.Get("limit"), 10)

	// Parse filter parameters
	name := queryParams.Get("name")
	searchQuery := queryParams.Get("search")
	minDateStr := queryParams.Get("min_date")
	maxDateStr := queryParams.Get("max_date")

	filters := models.RitualFilters{}

	if name != "" {
		filters.Name = &name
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

	// Parse has_hotkeys filter (boolean)
	if has := queryParams.Get("has_hotkeys"); has != "" {
		if b, err := strconv.ParseBool(has); err == nil {
			filters.HasHotkeys = &b
		}
	}

	// Get available rituals for this chat
	ritualsPage, err := h.ds.GetAvailableRituals(r.Context(), userID, chatID, page, pageSize, filters)
	if ent.IsNotFound(err) || err == datastore.ErrChatNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat not found", err)
		return
	} else if err != nil {
		h.logger.Error("failed to get available rituals",
			zap.String("user_id", userID.String()),
			zap.String("chat_id", chatID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to get available rituals", err)
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, ritualsPage)
}

// applyContextScopeChange validates a context_scope sent on PUT or PATCH and marks it as an
// explicit change. A chat can leave the sandbox (account) at any time; it can only be sandboxed
// when it is created, because a thread that has already read the account would carry what it
// read into the sandbox. When it returns false the response has been written.
func (h *Handler) applyContextScopeChange(w http.ResponseWriter, existing *models.Chat, updated *models.Chat, raw string) bool {
	scope, ok := models.ParseContextScope(raw)
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "context_scope must be account or sandbox", nil)
		return false
	}
	if scope == models.ContextScopeSandbox && !existing.IsSandboxed() {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "A thread can only be sandboxed when it is created; start a new sandboxed thread instead", nil)
		return false
	}
	updated.ContextScope = scope
	updated.SetContextScope = true
	return true
}

// applyTurnSettingChanges applies reasoning_effort / agent_loop sent on PUT or PATCH (ADR 0x026)
// and marks each as an explicit change. Nil leaves a setting alone; "" clears it. When it returns
// false the response has been written.
func (h *Handler) applyTurnSettingChanges(w http.ResponseWriter, updated *models.Chat, effort, loop *string) bool {
	if effort != nil {
		value, _, ok := models.ParseReasoningEffortUpdate(effort)
		if !ok {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "reasoning_effort must be one of off, low, medium, high (or empty to clear)", nil)
			return false
		}
		updated.ReasoningEffort = value
		updated.SetReasoningEffort = true
	}
	if loop != nil {
		value, _, ok := models.ParseAgentLoopUpdate(loop)
		if !ok {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "agent_loop must be standard or advanced (or empty to clear)", nil)
			return false
		}
		updated.AgentLoop = value
		updated.SetAgentLoop = true
	}
	return true
}

// applyContextDepthChange applies context_depth sent on PUT or PATCH (ADR 0x056) and marks it as an
// explicit change. Nil leaves it alone; "" clears it. When it returns false the response has been
// written.
func (h *Handler) applyContextDepthChange(w http.ResponseWriter, updated *models.Chat, depth *string) bool {
	value, set, ok := models.ParseContextDepthUpdate(depth)
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "context_depth must be standard or extended (or empty to clear)", nil)
		return false
	}
	if set {
		updated.ContextDepth = value
		updated.SetContextDepth = true
	}
	return true
}

// applyGroupChange applies group_id sent on PUT or PATCH and marks it as an explicit change. Nil
// leaves the chat where it is; "" takes it out of its folder. The datastore decides whether the move
// is allowed (respondToGroupError). When it returns false the response has been written.
func (h *Handler) applyGroupChange(w http.ResponseWriter, updated *models.Chat, raw *string) bool {
	if raw == nil {
		return true
	}
	updated.SetGroup = true
	updated.GroupID = nil
	if *raw == "" {
		return true
	}
	id, err := uuid.Parse(*raw)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "group_id must be a folder's ID (or empty to take the thread out of its folder)", err)
		return false
	}
	updated.GroupID = &id
	return true
}

// respondToGroupError answers a create or update refused because of the folder or shared sandbox it
// named. It reports whether err was one of those, and so whether the response has been written.
func (h *Handler) respondToGroupError(w http.ResponseWriter, err error) bool {
	status, message := 0, ""
	switch {
	case errors.Is(err, datastore.ErrChatGroupNotFound):
		status, message = http.StatusNotFound, "Folder not found"
	case errors.Is(err, datastore.ErrChatGroupScope):
		status, message = http.StatusBadRequest, "A thread in a shared sandbox is always sandboxed"
	case errors.Is(err, datastore.ErrChatGroupSandboxJoin):
		status, message = http.StatusBadRequest, "A thread can only be put in a shared sandbox when it is created; start a new thread there instead"
	case errors.Is(err, datastore.ErrChatGroupSandboxLeave):
		status, message = http.StatusBadRequest, "A thread stays in its shared sandbox until it is removed from the sandbox"
	default:
		return false
	}
	handlerutils.RespondWithError(w, h.logger, status, handlerutils.CodeNotSet, message, nil)
	return true
}
