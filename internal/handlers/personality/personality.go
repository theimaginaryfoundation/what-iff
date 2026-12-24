package personality

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"
)

// CreatePersonality creates a new personality
func (h *Handler) CreatePersonality(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	isFirstPersonality := h.hasNoPersonalities(r.Context(), userID)

	// Parse request body. An omitted expressions_enabled means on, the schema default.
	req := models.Personality{ExpressionsEnabled: true}
	if err := json.NewDecoder(handlerutils.JSONBody(w, r)).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}

	if !h.validatePersonalityRequest(w, &req) {
		return
	}

	// Create personality
	personality, err := h.ds.CreatePersonality(r.Context(), userID, req)
	if errors.Is(err, datastore.ErrFileAttachmentNotFound) {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Cover image not found", nil)
		return
	} else if err != nil {
		h.logger.Error("failed to create personality",
			zap.String("user_id", userID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to create personality", err)
		return
	}

	if isFirstPersonality {
		h.makeDefault(r.Context(), userID, personality)
	}

	handlerutils.RefreshResponseWriteDeadline(w, 60*time.Second)
	handlerutils.RespondWithJSON(w, h.logger, http.StatusCreated, personality)
}

// hasNoPersonalities reports whether the user has no personalities yet. It is deliberately
// non-fatal: a listing hiccup reads as "not first", so creation never fails on it.
func (h *Handler) hasNoPersonalities(ctx context.Context, userID uuid.UUID) bool {
	page, err := h.ds.ListPersonalities(ctx, userID, 1, 1, models.PersonalityFilters{})
	if err != nil {
		h.logger.Warn("failed to check personality count before create; skipping auto-default behavior",
			zap.String("user_id", userID.String()),
			zap.Error(err))
		return false
	}
	return page.TotalCount == 0
}

// makeDefault sets p as the user's default personality, logging (not failing) on error. Used when
// the personality just created is the user's first. It writes only that field: reading the
// preferences and writing them all back stored the default image vendor for users who never
// chose one and could undo a change made in between (#347).
func (h *Handler) makeDefault(ctx context.Context, userID uuid.UUID, p *models.Personality) {
	if p == nil {
		return
	}
	if err := h.ds.SetDefaultPersonality(ctx, userID, p.ID); err != nil {
		h.logger.Warn("failed to update user preferences for auto-default personality",
			zap.String("user_id", userID.String()),
			zap.String("personality_id", p.ID.String()),
			zap.Error(err))
	}
}

// ListPersonalities returns a paginated list of personalities for the authenticated user
func (h *Handler) ListPersonalities(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	queryParams := r.URL.Query()

	// Parse pagination parameters
	page := handlerutils.PageParam(queryParams.Get("page"))
	pageSize := handlerutils.PageSizeParam(queryParams.Get("limit"), 10, handlerutils.MaxPageSize)

	// Parse filter parameters
	name := queryParams.Get("name")
	searchQuery := queryParams.Get("query")
	minDateStr := queryParams.Get("min_date")
	maxDateStr := queryParams.Get("max_date")
	personalityIDsStr := queryParams.Get("personality_ids")

	filters := models.PersonalityFilters{}

	if name != "" {
		filters.Name = &name
	}

	if searchQuery != "" {
		filters.Query = &searchQuery
	}

	if personalityIDsStr != "" {
		personalityIDs, err := parsePersonalityIDs(personalityIDsStr)
		if err != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid personality_ids", err)
			return
		}
		filters.IDs = personalityIDs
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

	// Get paginated personalities
	personalityPage, err := h.ds.ListPersonalities(r.Context(), userID, page, pageSize, filters)
	if err != nil {
		h.logger.Error("failed to list personalities",
			zap.String("user_id", userID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to list personalities", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, personalityPage)
}

func parsePersonalityIDs(value string) ([]uuid.UUID, error) {
	parts := strings.Split(value, ",")
	ids := make([]uuid.UUID, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		id, err := uuid.Parse(trimmed)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// GetPersonality retrieves a specific personality by ID
func (h *Handler) GetPersonality(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	// Get personality ID from URL
	vars := mux.Vars(r)
	personalityIDStr, ok := vars["id"]
	if !ok || personalityIDStr == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Personality ID is required", nil)
		return
	}

	personalityID, err := uuid.Parse(personalityIDStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid personality ID", err)
		return
	}

	// Get personality
	personality, err := h.ds.GetPersonality(r.Context(), userID, personalityID)
	if ent.IsNotFound(err) || err == datastore.ErrPersonalityNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Personality not found", err)
		return
	} else if err != nil {
		h.logger.Error("failed to get personality",
			zap.String("user_id", userID.String()),
			zap.String("personality_id", personalityID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to get personality", err)
		return
	}

	h.attachUsageStats(r.Context(), userID, personality)
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, personality)
}

// attachUsageStats fills p.Stats (thread count / last used) so single-personality
// responses match the entries returned by ListPersonalities. The datastore's
// GetPersonality/UpdatePersonality leave Stats zeroed, which made the
// stand-alone personality page show "0 threads" (#129). A stats failure is
// logged but does not fail the request: the personality itself is still valid.
func (h *Handler) attachUsageStats(ctx context.Context, userID uuid.UUID, p *models.Personality) {
	if p == nil {
		return
	}
	stats, err := h.ds.GetPersonalityUsageStats(ctx, userID, p.ID)
	if err != nil {
		h.logger.Warn("failed to load personality usage stats",
			zap.String("user_id", userID.String()),
			zap.String("personality_id", p.ID.String()),
			zap.Error(err))
		return
	}
	p.Stats = stats
}

// omittedPersonalityText reports which of the prompt and the scratchpad a PUT body leaves out. An
// omitted one is kept (agents and checkpoints write them too, so a client saving something else
// shouldn't send its copy); a key that is present, null or empty included, replaces the stored text.
func omittedPersonalityText(body []byte) (systemPrompt, scratchpad bool) {
	var sent struct {
		SystemPrompt json.RawMessage `json:"system_prompt"`
		Scratchpad   json.RawMessage `json:"scratchpad"`
	}
	if json.Unmarshal(body, &sent) != nil {
		return false, false
	}
	return sent.SystemPrompt == nil, sent.Scratchpad == nil
}

// keepOmittedSettings keeps the stored turn settings and context depth a PUT body did not name.
// A personality PUT replaces everything else (but see omittedPersonalityText), but these were added after clients that send whole
// personalities without them (and the app's own saves send them only when they change), so an
// omitted key means "leave it" and only an explicit null clears it. Both PUT handlers call this.
// A missing personality returns nil (the update reports it); any other read error is returned, so
// the save fails rather than clear the stored settings it could not read.
func (h *Handler) keepOmittedSettings(ctx context.Context, userID uuid.UUID, body []byte, req *models.Personality) error {
	effortSent, loopSent := models.TurnSettingKeys(body)
	depthSent := models.ContextDepthSent(body)
	if effortSent && loopSent && depthSent {
		return nil
	}
	stored, err := h.ds.GetPersonality(ctx, userID, req.ID)
	if ent.IsNotFound(err) || errors.Is(err, datastore.ErrPersonalityNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if stored == nil {
		return nil
	}
	req.TurnSettingValues = models.KeepOmittedTurnSettings(req.TurnSettingValues, stored.TurnSettingValues, effortSent, loopSent)
	if !depthSent {
		req.ContextDepth = stored.ContextDepth
	}
	return nil
}

// respondKeepSettingsFailed answers a save whose stored settings could not be read.
func (h *Handler) respondKeepSettingsFailed(w http.ResponseWriter, userID, personalityID uuid.UUID, err error) {
	h.logger.Error("failed to read the stored personality; not saving, so omitted settings aren't cleared",
		zap.String("user_id", userID.String()),
		zap.String("personality_id", personalityID.String()),
		zap.Error(err))
	handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to update personality", err)
}

// UpdatePersonality updates an existing personality
func (h *Handler) UpdatePersonality(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	// Get personality ID from URL
	vars := mux.Vars(r)
	personalityIDStr, ok := vars["id"]
	if !ok || personalityIDStr == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Personality ID is required", nil)
		return
	}

	personalityID, err := uuid.Parse(personalityIDStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid personality ID", err)
		return
	}

	// Parse request body (kept to tell an omitted field from a cleared one)
	var req models.Personality
	body, err := io.ReadAll(handlerutils.JSONBody(w, r))
	if err == nil {
		err = json.Unmarshal(body, &req)
	}
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}
	req.KeepSystemPrompt, req.KeepScratchpad = omittedPersonalityText(body)

	if !h.validatePersonalityRequest(w, &req) {
		return
	}

	// Set the ID from URL parameter
	req.ID = personalityID
	if err := h.keepOmittedSettings(r.Context(), userID, body, &req); err != nil {
		h.respondKeepSettingsFailed(w, userID, personalityID, err)
		return
	}

	// Update personality
	personality, err := h.ds.UpdatePersonality(r.Context(), userID, req)
	if ent.IsNotFound(err) || err == datastore.ErrPersonalityNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Personality not found", err)
		return
	} else if errors.Is(err, datastore.ErrFileAttachmentNotFound) {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Cover image not found", nil)
		return
	} else if err != nil {
		h.logger.Error("failed to update personality",
			zap.String("user_id", userID.String()),
			zap.String("personality_id", personalityID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to update personality", err)
		return
	}

	h.attachUsageStats(r.Context(), userID, personality)
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, personality)
}

// DeletePersonality deletes a personality
func (h *Handler) DeletePersonality(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	// Get personality ID from URL
	vars := mux.Vars(r)
	personalityIDStr, ok := vars["id"]
	if !ok || personalityIDStr == "" {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Personality ID is required", nil)
		return
	}

	personalityID, err := uuid.Parse(personalityIDStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid personality ID", err)
		return
	}

	// The cascade below deletes the personality's attachment rows without touching the object
	// store, so read them first and release their objects afterwards. A failed read only leaves
	// the objects orphaned; it must not block the delete.
	attachments, err := h.ds.ListPersonalityFileAttachmentObjectRefs(r.Context(), userID, personalityID)
	if err != nil {
		h.logger.Warn("failed to list personality attachments for object cleanup",
			zap.String("user_id", userID.String()),
			zap.String("personality_id", personalityID.String()),
			zap.Error(err))
	}

	// Delete personality
	err = h.ds.DeletePersonality(r.Context(), userID, personalityID)
	if ent.IsNotFound(err) || err == datastore.ErrPersonalityNotFound {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Personality not found", err)
		return
	} else if err != nil {
		h.logger.Error("failed to delete personality",
			zap.String("user_id", userID.String()),
			zap.String("personality_id", personalityID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to delete personality", err)
		return
	}

	storage.ReleaseAttachmentObjects(context.WithoutCancel(r.Context()), h.logger, h.fileStore, h.ds, userID, attachments)

	w.WriteHeader(http.StatusNoContent)
}

// validatePersonalityRequest runs the checks every personality writer shares
// (models.NormalizeAndValidatePersonality) and responds 400 when they fail.
func (h *Handler) validatePersonalityRequest(w http.ResponseWriter, req *models.Personality) bool {
	err := models.NormalizeAndValidatePersonality(req)
	if err == nil {
		return true
	}
	code := handlerutils.CodeNotSet
	var ve *models.PersonalityValidationError
	if errors.As(err, &ve) && ve.Code != "" {
		code = ve.Code
	}
	handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, code, err.Error(), nil)
	return false
}
