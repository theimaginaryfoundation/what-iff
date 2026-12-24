package agentjob

import (
	"net/http"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"go.uber.org/zap"
)

func (h *Handler) ListAgentJobs(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	queryParams := r.URL.Query()
	page := handlerutils.PageParam(queryParams.Get("page"))
	pageSize := handlerutils.PageSizeParam(queryParams.Get("limit"), 10, handlerutils.MaxPageSize)

	filters := models.AgentJobFilters{}

	// Comma-separated, repeated, or both: clients spell a list either way.
	for _, s := range strings.Split(strings.Join(queryParams["status"], ","), ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		status := models.AgentJobStatus(s)
		if !status.Valid() {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid status", nil)
			return
		}
		filters.Statuses = append(filters.Statuses, status)
	}
	if stStr := queryParams.Get("schedule_type"); stStr != "" {
		st := models.AgentJobScheduleType(stStr)
		filters.ScheduleType = &st
	}
	if q := queryParams.Get("search"); q != "" {
		filters.Query = &q
	}

	resp, err := h.provider.ListAgentJobs(r.Context(), userID, page, pageSize, filters)
	if err != nil {
		h.logger.Error("failed to list agent jobs", zap.String("user_id", userID.String()), zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to list agent jobs", err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, resp)
}
