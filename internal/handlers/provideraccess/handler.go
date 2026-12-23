// Package provideraccess reports which model providers the requesting account
// can reach, and whether its keys come from the deployment or from the
// account. It states the fact; what to tell the user about it is the
// frontend's.
package provideraccess

import (
	"context"
	"net/http"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/providerconnections"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"
)

// ConnectionLister lists an account's provider connections
// (providerconnections.Store).
type ConnectionLister interface {
	List(ctx context.Context, userID uuid.UUID) ([]providerconnections.Connection, error)
}

// Handler serves the provider-access route.
type Handler struct {
	resolver    providerkeys.Resolver
	connections ConnectionLister
	logger      *zap.Logger
}

// NewHandler builds the handler over the resolver the server uses and the
// account's connections.
func NewHandler(resolver providerkeys.Resolver, connections ConnectionLister, logger *zap.Logger) *Handler {
	return &Handler{resolver: resolver, connections: connections, logger: logger}
}

// RegisterRoutes mounts the route on an authenticated router.
func (h *Handler) RegisterRoutes(router *mux.Router) {
	router.HandleFunc("/provider-access", h.Get).Methods(http.MethodGet)
}

// Get reports where the account's keys come from, which providers it has a key
// for, and how many connections of its own it has. It asks the same resolver
// every provider request asks, so the answer matches what a request would
// carry.
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	access := models.ProviderAccess{
		KeysFrom:        models.KeysFromDeployment,
		Providers:       []models.ModelProvider{},
		CustomAddresses: providerconnections.CustomAddressesAllowed(),
	}
	if h.resolver.AccountsSupplyKeys() {
		access.KeysFrom = models.KeysFromAccount
	}
	for _, p := range models.ModelProviders {
		if h.resolver.Key(r.Context(), p) != "" {
			access.Providers = append(access.Providers, p)
		}
	}
	// A failed read counts none: the frontend then asks for a key, as it would
	// have before connections were counted.
	if userID, ok := middleware.GetUserIDFromContext(r.Context()); ok {
		connections, err := h.connections.List(r.Context(), userID)
		if err != nil {
			h.logger.Warn("provider access: list connections", zap.Error(err))
		}
		for _, c := range connections {
			if !c.Builtin {
				access.Connections++
			}
		}
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, access)
}
