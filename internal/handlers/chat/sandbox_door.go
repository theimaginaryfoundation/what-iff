package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/gorilla/mux"

	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The door in a sandboxed chat's wall (ADR 0x067): its rule, what waits at it and the owner's
// rulings.

// SandboxDoorStore is the datastore surface of the door's endpoints.
type SandboxDoorStore interface {
	SaveSandboxDoor(ctx context.Context, userID uuid.UUID, chat *models.Chat, door models.SandboxDoor, rulings []models.SandboxDoorRuling) error
	ListSandboxDoorItems(ctx context.Context, userID, chatID uuid.UUID) ([]models.SandboxDoorItem, error)
	RuleSandboxDoorItem(ctx context.Context, userID uuid.UUID, chat *models.Chat, itemID uuid.UUID, seen string, allow bool) (*models.SandboxDoorItem, error)
	DeleteSandboxDoorItem(ctx context.Context, userID, chatID, itemID uuid.UUID) error
}

// SandboxDoorAgent tries a rule out before it is saved.
type SandboxDoorAgent interface {
	PreviewSandboxDoor(ctx context.Context, chat *models.Chat, door models.SandboxDoor) (*models.SandboxDoorPreview, error)
}

const (
	// maxSandboxDoorBytes bounds the request body: a rule, plus a ruling on each previewed memory.
	maxSandboxDoorBytes = 1 << 20
	// maxSandboxDoorPreviews is how often an account may try a rule in an hour. One try is up to six
	// model calls for each memory.
	maxSandboxDoorPreviews = 20
	// sandboxDoorPreviewTime is how long trying a rule may take, which is longer than the server's own
	// write timeout.
	sandboxDoorPreviewTime = time.Minute
	// maxHeldShown is how many of the memories the check stopped the owner sees, latest first.
	maxHeldShown = 50
)

type sandboxDoorRequest struct {
	models.SandboxDoor
	// Rulings are the owner's answers about memories a preview showed, saved with the door.
	Rulings []models.SandboxDoorRuling `json:"rulings"`
}

type sandboxDoorResponse struct {
	models.SandboxDoor
	Items []models.SandboxDoorItem `json:"items"`
}

// GetSandboxDoor GET /chat/{chatId}/sandbox-door — the door of a sandboxed chat, closed and without
// a rule when nobody made one, with what waits at it and the owner's rulings.
func (h *Handler) GetSandboxDoor(w http.ResponseWriter, r *http.Request) {
	chat, ok := h.sandboxedChat(w, r)
	if !ok {
		return
	}
	h.respondWithSandboxDoor(w, r, chat, chat.SandboxDoor)
}

// PutSandboxDoor PUT /chat/{chatId}/sandbox-door — saves the rule, and whether the door is open.
func (h *Handler) PutSandboxDoor(w http.ResponseWriter, r *http.Request) {
	chat, ok := h.sandboxedChat(w, r)
	if !ok {
		return
	}
	req, ok := h.readSandboxDoor(w, r)
	if !ok {
		return
	}
	problem := ""
	switch {
	case !req.Open:
	case req.Rule == "":
		problem = "Write a rule before you open the door"
	case req.Audience == "":
		problem = "Say who else reads this thread before you open the door"
	}
	if problem != "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, problem, nil)
		return
	}
	if err := h.ds.SaveSandboxDoor(r.Context(), chat.UserID, chat, req.SandboxDoor, req.Rulings); err != nil {
		h.respondWithSandboxDoorError(w, err, "Failed to save the door")
		return
	}
	h.respondWithSandboxDoor(w, r, chat, &req.SandboxDoor)
}

// PreviewSandboxDoor POST /chat/{chatId}/sandbox-door/preview — what a rule would do with the
// account's latest memories. Nothing is saved and nothing comes in.
func (h *Handler) PreviewSandboxDoor(w http.ResponseWriter, r *http.Request) {
	chat, ok := h.sandboxedChat(w, r)
	if !ok {
		return
	}
	req, ok := h.readSandboxDoor(w, r)
	if !ok {
		return
	}
	if h.doorAgent == nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusServiceUnavailable, handlerutils.CodeNotSet, "Trying a rule is not available", nil)
		return
	}
	if ok, retryAfter := h.doorPreviews.Allow(chat.UserID); !ok {
		handlerutils.SetRetryAfter(w, retryAfter)
		handlerutils.RespondWithError(w, h.logger, http.StatusTooManyRequests, handlerutils.CodeNotSet, "You tried a lot of rules in the last hour. Take a break, or save this one.", nil)
		return
	}
	handlerutils.RefreshResponseWriteDeadline(w, sandboxDoorPreviewTime)
	preview, err := h.doorAgent.PreviewSandboxDoor(r.Context(), chat, req.SandboxDoor)
	if err != nil {
		h.respondWithSandboxDoorError(w, err, "Failed to try the rule")
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, preview)
}

// RuleSandboxDoorItem PUT /chat/{chatId}/sandbox-door/items/{itemId} — the owner's answer about one
// memory at the door. 409 when the memory changed since they saw it.
func (h *Handler) RuleSandboxDoorItem(w http.ResponseWriter, r *http.Request) {
	chat, itemID, ok := h.sandboxDoorItem(w, r)
	if !ok {
		return
	}
	var req struct {
		Content string `json:"content"`
		Allow   *bool  `json:"allow"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSandboxDoorBytes)).Decode(&req); err != nil || req.Allow == nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}
	item, err := h.ds.RuleSandboxDoorItem(r.Context(), chat.UserID, chat, itemID, req.Content, *req.Allow)
	if err != nil {
		h.respondWithSandboxDoorError(w, err, "Failed to save your answer")
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, item)
}

// DeleteSandboxDoorItem DELETE /chat/{chatId}/sandbox-door/items/{itemId} — forgets a ruling, or
// drops a waiting memory: the rule decides about it again.
func (h *Handler) DeleteSandboxDoorItem(w http.ResponseWriter, r *http.Request) {
	chat, itemID, ok := h.sandboxDoorItem(w, r)
	if !ok {
		return
	}
	if err := h.ds.DeleteSandboxDoorItem(r.Context(), chat.UserID, chat.ID, itemID); err != nil {
		h.respondWithSandboxDoorError(w, err, "Failed to remove it")
		return
	}
	handlerutils.RespondWithNoContent(w)
}

// sandboxedChat loads the request's chat and refuses one that is not a sandbox.
func (h *Handler) sandboxedChat(w http.ResponseWriter, r *http.Request) (*models.Chat, bool) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return nil, false
	}
	chatID, err := uuid.Parse(mux.Vars(r)["chatId"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return nil, false
	}
	chat, err := h.ds.GetChat(r.Context(), userID, chatID)
	if err != nil {
		h.respondWithSandboxDoorError(w, err, "Failed to get chat")
		return nil, false
	}
	if !chat.IsSandboxed() {
		h.respondWithSandboxDoorError(w, datastore.ErrChatNotSandboxed, "")
		return nil, false
	}
	return chat, true
}

func (h *Handler) sandboxDoorItem(w http.ResponseWriter, r *http.Request) (*models.Chat, uuid.UUID, bool) {
	itemID, err := uuid.Parse(mux.Vars(r)["itemId"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid item ID", err)
		return nil, uuid.Nil, false
	}
	chat, ok := h.sandboxedChat(w, r)
	return chat, itemID, ok
}

func (h *Handler) readSandboxDoor(w http.ResponseWriter, r *http.Request) (sandboxDoorRequest, bool) {
	var req sandboxDoorRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSandboxDoorBytes)).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return req, false
	}
	req.Rule, req.Audience = strings.TrimSpace(req.Rule), strings.TrimSpace(req.Audience)
	problem := ""
	switch {
	case utf8.RuneCountInString(req.Rule) > models.MaxSandboxDoorRuleChars:
		problem = fmt.Sprintf("The rule is over %d characters", models.MaxSandboxDoorRuleChars)
	case utf8.RuneCountInString(req.Audience) > models.MaxSandboxDoorAudienceChars:
		problem = fmt.Sprintf("Who is here is over %d characters", models.MaxSandboxDoorAudienceChars)
	case len(req.Rulings) > agent.SandboxDoorPreviewSize:
		problem = fmt.Sprintf("At most %d answers can be saved at once", agent.SandboxDoorPreviewSize)
	}
	if problem != "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, problem, nil)
		return req, false
	}
	return req, true
}

func (h *Handler) respondWithSandboxDoor(w http.ResponseWriter, r *http.Request, chat *models.Chat, door *models.SandboxDoor) {
	res := sandboxDoorResponse{}
	if door != nil {
		res.SandboxDoor = *door
	}
	var err error
	if res.Items, err = h.ds.ListSandboxDoorItems(r.Context(), chat.UserID, chat.ID); err != nil {
		h.respondWithSandboxDoorError(w, err, "Failed to get the door")
		return
	}
	held := slices.IndexFunc(res.Items, func(it models.SandboxDoorItem) bool { return it.Status == models.SandboxDoorHeld })
	if held >= 0 { // they come last
		res.Items = res.Items[:min(len(res.Items), held+maxHeldShown)]
	}
	if res.Items == nil {
		res.Items = []models.SandboxDoorItem{} // the API promises a list
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, res)
}

func (h *Handler) respondWithSandboxDoorError(w http.ResponseWriter, err error, message string) {
	if handlerutils.RespondIfUtilityRoleUnavailable(w, h.logger, err) || handlerutils.RespondIfProviderNotConfigured(w, h.logger, err) {
		return
	}
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, datastore.ErrChatNotFound):
		status, message = http.StatusNotFound, "Chat not found"
	case errors.Is(err, datastore.ErrSandboxDoorItemNotFound):
		status, message = http.StatusNotFound, "This memory is no longer at the door"
	case errors.Is(err, datastore.ErrChatNotSandboxed):
		status, message = http.StatusConflict, "Only a sandboxed thread has a door"
	case errors.Is(err, datastore.ErrSandboxDoorStale):
		status, message = http.StatusConflict, "A memory changed since it was shown. Look at it again before you decide."
	case errors.Is(err, agent.ErrSandboxDoorNoRule):
		status, message = http.StatusBadRequest, "Write a rule first"
	case errors.Is(err, agent.ErrSandboxDoorNoAnswer):
		status, message = http.StatusBadGateway, "The model that checks your memories didn't answer. Try again in a moment."
	}
	handlerutils.RespondWithError(w, h.logger, status, handlerutils.CodeNotSet, message, err)
}
