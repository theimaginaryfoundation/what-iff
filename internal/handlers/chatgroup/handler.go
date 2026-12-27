// Package chatgroup serves the folders and shared sandboxes chats are kept in (ADR 0x069).
package chatgroup

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Store is what the handlers need of the datastore.
type Store interface {
	ListChatGroups(ctx context.Context, userID uuid.UUID) ([]*models.ChatGroup, error)
	CreateChatGroup(ctx context.Context, userID uuid.UUID, group models.ChatGroup) (*models.ChatGroup, error)
	RenameChatGroup(ctx context.Context, userID, id uuid.UUID, name string) (*models.ChatGroup, error)
	DeleteChatGroup(ctx context.Context, userID, id uuid.UUID) error
}

// Handler serves the chat-group API. Putting a chat in a group is the chat API's job (group_id).
type Handler struct {
	ds     Store
	logger *zap.Logger
}

// NewHandler creates a Handler.
func NewHandler(ds Store, logger *zap.Logger) *Handler {
	return &Handler{ds: ds, logger: logger}
}

// RegisterRoutes adds the chat-group routes to the authenticated router.
func (h *Handler) RegisterRoutes(router *mux.Router) {
	r := router.PathPrefix("/chat-groups").Subrouter()
	r.HandleFunc("", h.List).Methods("GET")
	r.HandleFunc("", h.Create).Methods("POST")
	r.HandleFunc("/{id}", h.Rename).Methods("PATCH")
	r.HandleFunc("/{id}", h.Delete).Methods("DELETE")
}

type listResponse struct {
	Results []*models.ChatGroup `json:"results"`
}

type createRequest struct {
	Name         string `json:"name"`
	ContextScope string `json:"context_scope"`
}

type renameRequest struct {
	Name string `json:"name"`
}

// List answers GET /chat-groups with all of the caller's folders and shared sandboxes, by name.
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.user(w, r)
	if !ok {
		return
	}
	groups, err := h.ds.ListChatGroups(r.Context(), userID)
	if err != nil {
		h.fail(w, err, "Failed to list folders")
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, listResponse{Results: groups})
}

// Create answers POST /chat-groups.
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.user(w, r)
	if !ok {
		return
	}
	var req createRequest
	if !h.decode(w, r, &req) {
		return
	}
	group := models.ChatGroup{Name: req.Name}
	if req.ContextScope != "" {
		scope, ok := models.ParseContextScope(req.ContextScope)
		if !ok {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "context_scope must be account or sandbox", nil)
			return
		}
		group.ContextScope = scope
	}
	created, err := h.ds.CreateChatGroup(r.Context(), userID, group)
	if err != nil {
		h.fail(w, err, "Failed to create the folder")
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusCreated, created)
}

// Rename answers PATCH /chat-groups/{id}. The name is all that can change.
func (h *Handler) Rename(w http.ResponseWriter, r *http.Request) {
	userID, id, ok := h.userAndID(w, r)
	if !ok {
		return
	}
	var req renameRequest
	if !h.decode(w, r, &req) {
		return
	}
	group, err := h.ds.RenameChatGroup(r.Context(), userID, id, req.Name)
	if err != nil {
		h.fail(w, err, "Failed to rename the folder")
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, group)
}

// Delete answers DELETE /chat-groups/{id}. The chats in it stay.
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	userID, id, ok := h.userAndID(w, r)
	if !ok {
		return
	}
	if err := h.ds.DeleteChatGroup(r.Context(), userID, id); err != nil {
		h.fail(w, err, "Failed to delete the folder")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) user(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
	}
	return userID, ok
}

func (h *Handler) userAndID(w http.ResponseWriter, r *http.Request) (userID, id uuid.UUID, ok bool) {
	if userID, ok = h.user(w, r); !ok {
		return
	}
	id, err := uuid.Parse(mux.Vars(r)["id"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid folder ID", err)
		return userID, uuid.Nil, false
	}
	return userID, id, true
}

func (h *Handler) decode(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return false
	}
	return true
}

// fail answers with what err means to the caller, or a 500 saying otherwise.
func (h *Handler) fail(w http.ResponseWriter, err error, otherwise string) {
	switch {
	case errors.Is(err, datastore.ErrChatGroupNotFound):
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Folder not found", nil)
	case errors.Is(err, datastore.ErrChatGroupLimitExceeded):
		handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, "You have reached the limit of 200 folders. Delete one to make another", nil)
	case errors.Is(err, datastore.ErrInvalidRequestBody):
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "A folder name must have 1 to 80 characters", err)
	default:
		h.logger.Error("chat group request failed", zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, otherwise, err)
	}
}
