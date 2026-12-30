// Package utilitymodel serves an account's choice of model for each utility
// role: the background work, such as memory extraction or chat naming, that
// isn't the assistant talking (ADR 0x027 section 6). It also serves the one
// model a personality's background work can run on instead.
package utilitymodel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/backgroundpolicy"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"
)

// Store is what the handler reads and writes.
type Store interface {
	ListUtilityModelSettings(ctx context.Context, userID uuid.UUID) ([]models.UtilityModelSetting, error)
	SetUtilityModel(ctx context.Context, userID uuid.UUID, s models.UtilityModelSetting) error
	ClearUtilityModel(ctx context.Context, scope models.UtilityScope, userID uuid.UUID, role models.UtilityRole) error
	SetPersonalityBackgroundModel(ctx context.Context, userID, personalityID uuid.UUID, modelID *uuid.UUID) (*models.Personality, error)
	GetModel(ctx context.Context, id uuid.UUID) (*models.Model, error)
	ListModelsForUser(ctx context.Context, userID uuid.UUID) ([]*models.Model, error)
}

// Handler serves the utility-model routes.
type Handler struct {
	store Store
	// keys answers which providers the account holds a key for.
	keys providerkeys.Resolver
	// accountsChoose is whether accounts may choose anything: only where they bring their own
	// keys, and so pay for their background work. Elsewhere the deployment chooses, and writes are
	// refused unless a linked policy offers accounts some models (offersSome).
	accountsChoose bool
	logger         *zap.Logger
}

// NewHandler builds the handler.
func NewHandler(store Store, keys providerkeys.Resolver, logger *zap.Logger) *Handler {
	return &Handler{store: store, keys: keys, accountsChoose: keys.AccountsSupplyKeys(), logger: logger}
}

// RegisterRoutes mounts the routes on an authenticated router.
func (h *Handler) RegisterRoutes(router *mux.Router) {
	router.HandleFunc("/utility-models", h.List).Methods(http.MethodGet)
	router.HandleFunc("/utility-models/{role}", h.Set).Methods(http.MethodPut)
	router.HandleFunc("/utility-models/{role}", h.Clear).Methods(http.MethodDelete)
	router.HandleFunc("/personality/{id}/background-model", h.SetPersonality).Methods(http.MethodPut)
	router.HandleFunc("/personality/{id}/background-model", h.ClearPersonality).Methods(http.MethodDelete)
}

// offersSome reports whether the deployment supplies the keys but offers accounts some models to
// choose among (internal/backgroundpolicy). Such a choice is a model for a text role, nothing more.
func (h *Handler) offersSome() bool {
	return !h.accountsChoose && backgroundpolicy.AccountsChoose(false)
}

// List reports each role's models for the requesting account.
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	out, err := h.utilityModels(r.Context(), userID)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error fetching utility models", err)
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, out)
}

// Set chooses the account's model for a role, from the models it can use, or switches the role
// off.
func (h *Handler) Set(w http.ResponseWriter, r *http.Request) {
	userID, role, ok := h.target(w, r)
	if !ok {
		return
	}
	var req models.SetUtilityModelRequest
	if err := json.NewDecoder(handlerutils.JSONBody(w, r)).Decode(&req); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
		return
	}
	if req.Off == (req.ModelID != nil) || (req.ModelID != nil && *req.ModelID == uuid.Nil) {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Send either model_id or off", nil)
		return
	}
	setting := models.UtilityModelSetting{Scope: models.UtilityScopeAccount, Role: role, ModelID: req.ModelID}
	if req.ReasoningEffort != nil {
		setting.ReasoningEffort = *req.ReasoningEffort
	}
	if req.ServiceTier != nil {
		setting.ServiceTier = *req.ServiceTier
	}
	switch {
	case req.Off && (setting.ReasoningEffort != "" || setting.ServiceTier != ""):
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "A role that is off takes no reasoning effort or service tier", nil)
		return
	case setting.ReasoningEffort != "" && !setting.ReasoningEffort.Valid():
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Unknown reasoning effort", nil)
		return
	case !setting.ServiceTier.Valid():
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Unknown service tier", nil)
		return
	case h.offersSome() && (req.Off || setting.ReasoningEffort != "" || setting.ServiceTier != ""):
		handlerutils.RespondWithError(w, h.logger, http.StatusForbidden, handlerutils.CodeNotSet, "This deployment lets you choose the model only", nil)
		return
	case role.ModelKind() != models.ModelKindChat && (setting.ReasoningEffort != "" || setting.ServiceTier != ""):
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "A dictation model takes no reasoning effort or service tier", nil)
		return
	}
	if h.offersSome() {
		settings, err := h.store.ListUtilityModelSettings(r.Context(), userID)
		if err != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error fetching utility models", err)
			return
		}
		// The deployment pays, so a role it switched off stays off (models.DeploymentSwitchedOff).
		if models.DeploymentSwitchedOff(settings, role) {
			handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, "This server switched that role off", nil)
			return
		}
	}
	if req.ModelID != nil && !h.checkModel(w, r, *req.ModelID, role, setting.ServiceTier) {
		return
	}
	if err := h.store.SetUtilityModel(r.Context(), userID, setting); err != nil {
		h.respondSaveFailed(w, err)
		return
	}
	h.respondWith(w, r, userID)
}

// Clear takes the account's choice for a role back, so the deployment's stands again. Where the
// deployment made none, it is refused: a cleared role would quietly stop running, and Off says
// that on purpose.
func (h *Handler) Clear(w http.ResponseWriter, r *http.Request) {
	userID, role, ok := h.target(w, r)
	if !ok {
		return
	}
	settings, err := h.store.ListUtilityModelSettings(r.Context(), userID)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error fetching utility models", err)
		return
	}
	if !slices.ContainsFunc(settings, func(s models.UtilityModelSetting) bool {
		return s.Role == role && s.Scope == models.UtilityScopeDeployment
	}) {
		handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, "This deployment has no model for that role; choose one, or switch it off", nil)
		return
	}
	if err := h.store.ClearUtilityModel(r.Context(), models.UtilityScopeAccount, userID, role); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error clearing the utility model", err)
		return
	}
	h.respondWith(w, r, userID)
}

// SetPersonality chooses the model a personality's background work runs on, over the account's and
// the deployment's choices (models.PersonalityUtilityRoles). Like a voice, it has its own route so
// that a personality PUT, from an editor that knows nothing of it, never clears it.
func (h *Handler) SetPersonality(w http.ResponseWriter, r *http.Request) {
	userID, personalityID, ok := h.personalityTarget(w, r)
	if !ok {
		return
	}
	if !h.accountsChoose && !h.offersSome() {
		h.respondDeploymentChooses(w)
		return
	}
	var req models.SetPersonalityBackgroundModelRequest
	if err := json.NewDecoder(handlerutils.JSONBody(w, r)).Decode(&req); err != nil || req.ModelID == uuid.Nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Send a model_id", err)
		return
	}
	// Every role a personality's model stands in for runs on the same kind of model.
	if !h.checkModel(w, r, req.ModelID, models.PersonalityUtilityRoles[0], models.UtilityServiceTierDefault) {
		return
	}
	h.savePersonality(w, r, userID, personalityID, &req.ModelID)
}

// ClearPersonality takes the personality's background model away: its background work follows the
// account's and the deployment's choices again. It is allowed even where accounts don't choose.
func (h *Handler) ClearPersonality(w http.ResponseWriter, r *http.Request) {
	userID, personalityID, ok := h.personalityTarget(w, r)
	if !ok {
		return
	}
	h.savePersonality(w, r, userID, personalityID, nil)
}

func (h *Handler) savePersonality(w http.ResponseWriter, r *http.Request, userID, personalityID uuid.UUID, modelID *uuid.UUID) {
	p, err := h.store.SetPersonalityBackgroundModel(r.Context(), userID, personalityID, modelID)
	if errors.Is(err, datastore.ErrPersonalityNotFound) {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Personality not found", nil)
		return
	}
	if err != nil {
		h.respondSaveFailed(w, err)
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, p)
}

// personalityTarget reads the account and the personality a request is for, answering for itself
// when either is missing.
func (h *Handler) personalityTarget(w http.ResponseWriter, r *http.Request) (userID, personalityID uuid.UUID, ok bool) {
	userID, ok = middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return uuid.Nil, uuid.Nil, false
	}
	personalityID, err := uuid.Parse(mux.Vars(r)["id"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid personality ID", err)
		return uuid.Nil, uuid.Nil, false
	}
	return userID, personalityID, true
}

// respondSaveFailed answers a choice the store refused or couldn't save.
func (h *Handler) respondSaveFailed(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, datastore.ErrUserNotFound):
		// The account was deleted while the request ran.
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
	case errors.Is(err, datastore.ErrExperimentalModelNotAllowed):
		handlerutils.RespondWithError(w, h.logger, http.StatusForbidden, handlerutils.CodeNotSet, "Experimental models are not enabled for this account", nil)
	case errors.Is(err, datastore.ErrModelNotFound):
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "That model is not available", err)
	default:
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error saving the utility model", err)
	}
}

func (h *Handler) respondDeploymentChooses(w http.ResponseWriter) {
	handlerutils.RespondWithError(w, h.logger, http.StatusForbidden, handlerutils.CodeNotSet, "This deployment chooses the background models", nil)
}

// target reads the account and the role a write is for, answering for itself
// when either is missing.
func (h *Handler) target(w http.ResponseWriter, r *http.Request) (uuid.UUID, models.UtilityRole, bool) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return uuid.Nil, "", false
	}
	role := models.UtilityRole(mux.Vars(r)["role"])
	if !role.Valid() {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Unknown utility role", nil)
		return uuid.Nil, "", false
	}
	if !h.accountsChoose && !(h.offersSome() && role.ModelKind() == models.ModelKindChat) {
		h.respondDeploymentChooses(w)
		return uuid.Nil, "", false
	}
	return userID, role, true
}

// respondWith answers a write with every role's models after it.
func (h *Handler) respondWith(w http.ResponseWriter, r *http.Request, userID uuid.UUID) {
	out, err := h.utilityModels(r.Context(), userID)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error fetching utility models", err)
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, out)
}

func (h *Handler) utilityModels(ctx context.Context, userID uuid.UUID) (models.UtilityModels, error) {
	settings, err := h.store.ListUtilityModelSettings(ctx, userID)
	if err != nil {
		return models.UtilityModels{}, err
	}
	out := models.UtilityModels{
		AccountsChoose: h.accountsChoose,
		Roles:          make([]models.UtilityRoleModel, 0, len(models.UtilityRoles)),
		SpeechRoles:    make([]models.UtilityRoleModel, 0, len(models.SpeechUtilityRoles)),
	}
	if h.offersSome() {
		listed, err := h.store.ListModelsForUser(ctx, userID)
		if err != nil {
			return models.UtilityModels{}, err
		}
		out.OfferedModelIDs = []uuid.UUID{}
		for _, m := range listed {
			if m.EffectiveKind() == models.ModelKindChat && backgroundpolicy.Check(false, m) == nil {
				out.OfferedModelIDs = append(out.OfferedModelIDs, m.ID)
			}
		}
	}
	for _, role := range append(append([]models.UtilityRole(nil), models.UtilityRoles...), models.SpeechUtilityRoles...) {
		entry := models.UtilityRoleModel{Role: role}
		deploymentOff := h.offersSome() && models.DeploymentSwitchedOff(settings, role)
		for _, s := range settings {
			if s.Role != role {
				continue
			}
			choice := &models.UtilityChoice{Off: s.Off(), ModelID: s.ModelID}
			if s.ReasoningEffort != "" {
				effort := s.ReasoningEffort
				choice.ReasoningEffort = &effort
			}
			if s.ServiceTier != "" {
				tier := s.ServiceTier
				choice.ServiceTier = &tier
			}
			switch s.Scope {
			case models.UtilityScopeAccount:
				if !h.accountsChoose && !(h.offersSome() && role.ModelKind() == models.ModelKindChat && !s.Off() && !deploymentOff) {
					continue // stored before, but not this deployment's to honour
				}
				entry.Account = choice
			case models.UtilityScopeDeployment:
				entry.Deployment = choice
			}
		}
		if role.ModelKind() == models.ModelKindChat {
			out.Roles = append(out.Roles, entry)
		} else {
			out.SpeechRoles = append(out.SpeechRoles, entry)
		}
	}
	return out, nil
}

// checkModel answers the request and reports false when the chosen model can't take the
// choice: a model this deployment doesn't offer for background work, a service tier on a
// model whose API offers none (only OpenAI's Responses API does),
// or a catalog model whose provider the account holds no key for, which would only fail at
// every call; or when the model can't be read. A connection model carries its connection's
// key, and a model that doesn't exist is the store's to refuse.
func (h *Handler) checkModel(w http.ResponseWriter, r *http.Request, modelID uuid.UUID, role models.UtilityRole, tier models.UtilityServiceTier) bool {
	m, err := h.store.GetModel(r.Context(), modelID)
	if errors.Is(err, datastore.ErrModelNotFound) {
		return true
	}
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error saving the utility model", err)
		return false
	}
	if m.EffectiveKind() != role.ModelKind() {
		// The datastore refuses it too (assertUserCanUseModelOfKindTx), as a plain
		// not-available; this check exists only to say why, as model_wrong_kind.
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, models.ErrCodeModelWrongKind,
			fmt.Sprintf("%s can't run on %s: it needs a %s model", role, m.DisplayName, role.ModelKind()), nil)
		return false
	}
	if err := backgroundpolicy.Check(h.accountsChoose, m); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "This deployment doesn't offer that model for background work", err)
		return false
	}
	if tier != models.UtilityServiceTierDefault && !offersServiceTier(m) {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "This model's API offers no service tier", nil)
		return false
	}
	if m.ConnectionID != nil {
		return true
	}
	p := models.ProviderForModel(m.Provider, m.Name)
	if h.keys.Key(r.Context(), p) != "" {
		return true
	}
	handlerutils.RespondIfProviderNotConfigured(w, h.logger, &providerkeys.NotConfiguredError{Provider: p})
	return false
}

// offersServiceTier reports whether m is on OpenAI's own Responses API, the only API that takes a
// service tier.
func offersServiceTier(m *models.Model) bool {
	return m.ConnectionID == nil && models.UsesOpenAIResponsesAPI(m.Provider, m.Name)
}
