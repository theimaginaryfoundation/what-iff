package search

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"

	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

const (
	minQueryRunes      = 2
	maxQueryRunes      = 100
	defaultLimitPerTyp = 5
	maxLimitPerType    = 25
	descriptionMaxRune = 80

	// The datastore pages by recency, not relevance, so each section ranks more rows than it shows:
	// otherwise a few recent weak matches would hide an older exact one.
	candidatesPerResult = 5
	maxCandidates       = 100
)

// Handler serves the cross-resource search endpoint backing the command palette.
type Handler struct {
	ds     Store
	logger *zap.Logger
}

// NewHandler builds a Handler with the supplied datastore and logger.
func NewHandler(ds Store, logger *zap.Logger) *Handler {
	return &Handler{ds: ds, logger: logger}
}

// RegisterRoutes wires GET /search onto the authenticated subrouter.
func (h *Handler) RegisterRoutes(router *mux.Router) {
	router.HandleFunc("/search", h.Search).Methods(http.MethodGet)
}

// Search aggregates user-owned matches across chats, personalities, rituals,
// memories, and image gallery items into a single sectioned response. Per-
// section errors are logged and returned as empty results so a transient
// failure on one resource does not blank the whole palette.
func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	query, types, limitPerType, err := parseSearchParams(r)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), nil)
		return
	}

	resp := SearchResponse{
		Query:    query,
		Sections: make([]SearchSection, 0, len(types)),
	}

	results := h.runSections(r.Context(), userID, query, types, limitPerType)
	for _, t := range types {
		section := SearchSection{Type: t, Results: results[t]}
		if section.Results == nil {
			section.Results = []SearchResult{}
		}
		resp.Sections = append(resp.Sections, section)
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, resp)
}

// runSections executes one query per requested resource type concurrently and
// returns a map of type -> results. Per-section errors are swallowed (after
// logging) so the response is always best-effort, never all-or-nothing.
func (h *Handler) runSections(ctx context.Context, userID uuid.UUID, query string, types []string, limitPerType int) map[string][]SearchResult {
	out := make(map[string][]SearchResult, len(types))
	var mu sync.Mutex

	g, gctx := errgroup.WithContext(ctx)
	for _, t := range types {
		t := t
		g.Go(func() error {
			results, err := h.fetchSection(gctx, userID, t, query, limitPerType)
			if err != nil {
				h.logger.Warn("search: section failed; returning empty",
					zap.String("user_id", userID.String()),
					zap.String("section", t),
					zap.Error(err))
				results = nil
			}
			mu.Lock()
			out[t] = results
			mu.Unlock()
			return nil
		})
	}
	// Per-section goroutines never return errors (they swallow + log), so Wait
	// only surfaces context cancellation. Best-effort: ignore.
	_ = g.Wait()
	return out
}

func (h *Handler) fetchSection(ctx context.Context, userID uuid.UUID, sectionType, query string, limit int) ([]SearchResult, error) {
	switch sectionType {
	case TypeChat:
		return h.searchChats(ctx, userID, query, limit)
	case TypePersonality:
		return h.searchPersonalities(ctx, userID, query, limit)
	case TypeRitual:
		return h.searchRituals(ctx, userID, query, limit)
	case TypeMemory:
		return h.searchMemories(ctx, userID, query, limit)
	case TypeImage:
		return h.searchImages(ctx, userID, query, limit)
	default:
		return nil, errors.New("unknown section type: " + sectionType)
	}
}

func (h *Handler) searchChats(ctx context.Context, userID uuid.UUID, query string, limit int) ([]SearchResult, error) {
	page, err := h.ds.ListChats(ctx, userID, 1, candidateLimit(limit), models.ChatFilters{Query: &query})
	if err != nil {
		return nil, err
	}

	results := make([]SearchResult, 0, len(page.Results))
	for _, raw := range page.Results {
		chat, ok := raw.(*models.Chat)
		if !ok || chat == nil {
			continue
		}
		results = append(results, SearchResult{
			ID:          chat.ID.String(),
			Label:       chat.Name,
			Description: chatDescription(chat),
			Route:       routeFor(TypeChat, chat.ID),
			IconType:    TypeChat,
			Score:       matchScore(query, append([]string{chat.Name}, chat.Tags...)...),
		})
	}
	results = topResults(results, limit)

	chatIDs := make([]uuid.UUID, len(results))
	for i, result := range results {
		chatIDs[i] = uuid.MustParse(result.ID)
	}
	// Best-effort snippet enrichment. A failure here should not blank chat hits.
	snippets, err := h.ds.GetLatestMessagesForChats(ctx, userID, chatIDs)
	if err != nil {
		h.logger.Warn("search: failed to load chat snippets",
			zap.String("user_id", userID.String()),
			zap.Error(err))
		return results, nil
	}
	for i, id := range chatIDs {
		results[i].Snippet = trimSnippet(snippets[id])
	}
	return results, nil
}

func (h *Handler) searchPersonalities(ctx context.Context, userID uuid.UUID, query string, limit int) ([]SearchResult, error) {
	page, err := h.ds.ListPersonalities(ctx, userID, 1, candidateLimit(limit), models.PersonalityFilters{Query: &query})
	if err != nil {
		return nil, err
	}

	results := make([]SearchResult, 0, len(page.Results))
	for _, raw := range page.Results {
		p, ok := raw.(*models.Personality)
		if !ok || p == nil {
			continue
		}
		results = append(results, SearchResult{
			ID:          p.ID.String(),
			Label:       p.Name,
			Description: trimDescription(p.SystemPrompt),
			Route:       routeFor(TypePersonality, p.ID),
			IconType:    TypePersonality,
			Score:       matchScore(query, p.Name, p.SystemPrompt),
			Snippet:     trimSnippet(p.SystemPrompt),
		})
	}
	return topResults(results, limit), nil
}

func (h *Handler) searchRituals(ctx context.Context, userID uuid.UUID, query string, limit int) ([]SearchResult, error) {
	page, err := h.ds.ListRituals(ctx, userID, 1, candidateLimit(limit), models.RitualFilters{Query: &query})
	if err != nil {
		return nil, err
	}

	results := make([]SearchResult, 0, len(page.Results))
	for _, raw := range page.Results {
		rit, ok := raw.(*models.Ritual)
		if !ok || rit == nil {
			continue
		}
		results = append(results, SearchResult{
			ID:          rit.ID.String(),
			Label:       rit.Name,
			Description: trimDescription(rit.Description),
			Route:       routeFor(TypeRitual, rit.ID),
			IconType:    TypeRitual,
			Score:       matchScore(query, rit.Name, rit.Description, rit.Content),
			Snippet:     trimSnippet(rit.Content),
		})
	}
	return topResults(results, limit), nil
}

func (h *Handler) searchMemories(ctx context.Context, userID uuid.UUID, query string, limit int) ([]SearchResult, error) {
	page, err := h.ds.ListMemories(ctx, userID, 1, candidateLimit(limit), models.MemoryFilters{Query: &query})
	if err != nil {
		return nil, err
	}

	results := make([]SearchResult, 0, len(page.Results))
	for _, raw := range page.Results {
		mem, ok := raw.(*models.Memory)
		if !ok || mem == nil {
			continue
		}
		results = append(results, SearchResult{
			ID:          mem.ID.String(),
			Label:       memoryLabel(mem),
			Description: memoryDescription(mem),
			Route:       routeFor(TypeMemory, mem.ID),
			IconType:    TypeMemory,
			Score:       matchScore(query, mem.Content),
			Snippet:     trimSnippet(mem.Content),
		})
	}
	return topResults(results, limit), nil
}

func (h *Handler) searchImages(ctx context.Context, userID uuid.UUID, query string, limit int) ([]SearchResult, error) {
	imageType := models.ImageMIMEPrefix
	page, err := h.ds.ListFileAttachments(ctx, userID, 1, candidateLimit(limit), models.FileAttachmentFilters{
		Name:     &query,
		FileType: &imageType,
	})
	if err != nil {
		return nil, err
	}

	results := make([]SearchResult, 0, len(page.Results))
	for _, raw := range page.Results {
		att, ok := raw.(*models.FileAttachment)
		if !ok || att == nil {
			continue
		}
		results = append(results, SearchResult{
			ID:          att.ID.String(),
			Label:       att.Name,
			Description: att.FileType,
			Route:       routeFor(TypeImage, att.ID),
			IconType:    TypeImage,
			Score:       matchScore(query, att.Name),
		})
	}
	return topResults(results, limit), nil
}

// chatDescription returns a short subtitle for a chat row.
func chatDescription(chat *models.Chat) string {
	if chat == nil {
		return "Chat"
	}
	if chat.PersonalityName != "" && chat.ModelName != "" {
		return chat.PersonalityName + " · " + chat.ModelName
	}
	if chat.PersonalityName != "" {
		return chat.PersonalityName
	}
	if chat.ModelName != "" {
		return chat.ModelName
	}
	return "Chat"
}

func memoryLabel(mem *models.Memory) string {
	if mem == nil {
		return ""
	}
	if mem.ChatName != "" {
		return "Memory from " + mem.ChatName
	}
	return scopeLabel(mem.Scope) + " memory"
}

func memoryDescription(mem *models.Memory) string {
	if mem == nil || mem.Scope == "" {
		return ""
	}
	return scopeLabel(mem.Scope) + " memory"
}

// scopeLabel converts memory scope tokens (e.g. "User", "Chat") to a stable
// title-case display form without depending on the deprecated strings.Title.
func scopeLabel(scope string) string {
	scope = strings.TrimSpace(scope)
	if scope == "" {
		return ""
	}
	lower := strings.ToLower(scope)
	return strings.ToUpper(lower[:1]) + lower[1:]
}

// trimDescription clamps long bodies to descriptionMaxRune runes so the
// command palette has a stable subtitle line per result.
func trimDescription(text string) string {
	cleaned := strings.Join(strings.Fields(text), " ")
	if cleaned == "" {
		return ""
	}
	runes := []rune(cleaned)
	if len(runes) <= descriptionMaxRune {
		return cleaned
	}
	return string(runes[:descriptionMaxRune]) + "…"
}

// candidateLimit is how many rows to load to rank for a section that shows limit.
func candidateLimit(limit int) int {
	return min(limit*candidatesPerResult, maxCandidates)
}

// topResults keeps the best limit of a section's candidates, in display order. Candidates come
// newest first, so among equal scores the newest are the ones kept.
func topResults(results []SearchResult, limit int) []SearchResult {
	sort.SliceStable(results, func(i, j int) bool { return results[i].Score > results[j].Score })
	results = results[:min(limit, len(results))]
	sortResults(results)
	return results
}

// sortResults orders a section: higher score first, then alphabetical label.
// Stable so callers can rely on deterministic ordering across calls with the
// same DB state (helpful for the regression suite).
func sortResults(results []SearchResult) {
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		return strings.ToLower(results[i].Label) < strings.ToLower(results[j].Label)
	})
}
