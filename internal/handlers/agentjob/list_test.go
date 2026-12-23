package agentjob

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type fakeListAgentJobProvider struct {
	fakeCreateAgentJobProvider
	filters models.AgentJobFilters
}

func (f *fakeListAgentJobProvider) ListAgentJobs(_ context.Context, _ uuid.UUID, _, _ int, filters models.AgentJobFilters) (*models.PaginatedResponse, error) {
	f.filters = filters
	return &models.PaginatedResponse{}, nil
}

func TestListAgentJobs_Status(t *testing.T) {
	t.Parallel()
	active, failed := models.AgentJobStatusActive, models.AgentJobStatusFailed
	cases := map[string][]models.AgentJobStatus{
		"":                             nil,
		"?status=active":               {active},
		"?status=active,%20failed,":    {active, failed},
		"?status=active&status=failed": {active, failed},
	}
	for query, want := range cases {
		t.Run(query, func(t *testing.T) {
			t.Parallel()
			provider := &fakeListAgentJobProvider{}
			h := &Handler{provider: provider, logger: zap.NewNop()}
			req := httptest.NewRequest(http.MethodGet, "/agent-job"+query, nil)
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New()))
			rec := httptest.NewRecorder()
			h.ListAgentJobs(rec, req)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, want, provider.filters.Statuses)
		})
	}
}

func TestListAgentJobs_UnknownStatus(t *testing.T) {
	t.Parallel()
	h := &Handler{provider: &fakeListAgentJobProvider{}, logger: zap.NewNop()}
	req := httptest.NewRequest(http.MethodGet, "/agent-job?status=active,asleep", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New()))
	rec := httptest.NewRecorder()
	h.ListAgentJobs(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)
}
