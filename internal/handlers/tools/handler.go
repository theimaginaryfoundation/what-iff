package tools

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"go.uber.org/zap"
)

// ChatToolLister lists the tools one chat's Tools tab offers: *agent.Agent.
type ChatToolLister interface {
	AvailableToolsForChat(ctx context.Context, userID, chatID uuid.UUID) ([]agent.ToolMeta, error)
}

// Handler serves tool metadata to the frontend.
type Handler struct {
	logger *zap.Logger
	// firstPartyWebSearch selects the web_search description (ADR 0x021).
	firstPartyWebSearch bool
	chatTools           ChatToolLister
}

func NewHandler(logger *zap.Logger, firstPartyWebSearch bool, chatTools ChatToolLister) *Handler {
	return &Handler{logger: logger, firstPartyWebSearch: firstPartyWebSearch, chatTools: chatTools}
}

func (h *Handler) RegisterRoutes(router *mux.Router) {
	router.HandleFunc("/tools", h.ListTools).Methods("GET")
}

// ListTools returns agent tool metadata for the current user. With ?chat_id= it also lists the
// tools that only some chats have: post_to_discord, post_to_slack and post_to_buzz, where the
// chat's personality has a channel to post to.
func (h *Handler) ListTools(w http.ResponseWriter, r *http.Request) {
	if raw := r.URL.Query().Get("chat_id"); raw != "" {
		h.listChatTools(w, r, raw)
		return
	}
	tools := agent.GetAvailableTools(r.Context(), h.firstPartyWebSearch)
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, tools)
}

func (h *Handler) listChatTools(w http.ResponseWriter, r *http.Request, rawChatID string) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	chatID, err := uuid.Parse(rawChatID)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return
	}
	tools, err := h.chatTools.AvailableToolsForChat(r.Context(), userID, chatID)
	if errors.Is(err, datastore.ErrChatNotFound) {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat not found", err)
		return
	}
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to list tools", err)
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, tools)
}
