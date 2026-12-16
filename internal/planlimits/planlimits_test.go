package planlimits

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type fixed struct {
	l   Limits
	err error
}

func (f fixed) Limits(context.Context, uuid.UUID) (Limits, error) { return f.l, f.err }

func link(t *testing.T, p Provider) {
	t.Helper()
	old := Active
	Active = p
	t.Cleanup(func() { Active = old })
}

func TestNoProviderMeansNoLimits(t *testing.T) {
	link(t, nil)
	l, err := For(context.Background(), uuid.New())
	require.NoError(t, err)
	require.True(t, l.AllowsTier("ultra"))
	q, lowered := l.CapImageQuality("high")
	require.Equal(t, "high", q)
	require.False(t, lowered)
	require.NoError(t, l.CheckJobInterval(time.Minute))
	require.NoError(t, CheckModel(context.Background(), uuid.New(), &models.Model{SubscriptionTier: "ultra"}))
}

func TestCheckModel(t *testing.T) {
	own := uuid.New()
	tests := []struct {
		name  string
		p     Provider
		model *models.Model
		want  error
	}{
		{"at the limit", fixed{l: Limits{MaxModelTier: "high"}}, &models.Model{SubscriptionTier: "high"}, nil},
		{"above the limit", fixed{l: Limits{MaxModelTier: "high"}}, &models.Model{Name: "big", SubscriptionTier: "ultra"}, ErrModelNotInPlan},
		{"own connection", fixed{l: Limits{MaxModelTier: "low"}}, &models.Model{SubscriptionTier: "ultra", ConnectionID: &own}, nil},
		{"lookup failed is not a refusal", fixed{err: errors.New("db down")}, &models.Model{SubscriptionTier: "low"}, ErrUnavailable},
		{"no row, limited plan", fixed{l: Limits{MaxModelTier: "high"}}, nil, ErrModelNotInPlan},
		{"no row, plan with every tier", fixed{l: Limits{MaxModelTier: "ultra"}}, nil, nil},
		{"no row, no cap", fixed{}, nil, nil},
		{"unknown tier, limited plan", fixed{l: Limits{MaxModelTier: "high"}}, &models.Model{SubscriptionTier: "mega"}, ErrModelNotInPlan},
		{"unknown cap is not a plan without limits", fixed{l: Limits{MaxModelTier: "hihg"}}, &models.Model{SubscriptionTier: "low"}, ErrUnavailable},
		{"unknown image cap", fixed{l: Limits{MaxImageQuality: "mid"}}, &models.Model{SubscriptionTier: "low"}, ErrUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			link(t, tt.p)
			require.ErrorIs(t, CheckModel(context.Background(), uuid.New(), tt.model), tt.want)
		})
	}
}

func TestCapImageQuality(t *testing.T) {
	l := Limits{MaxImageQuality: "medium"}
	for in, want := range map[string]string{"low": "low", "medium": "medium", "high": "medium"} {
		got, lowered := l.CapImageQuality(in)
		require.Equal(t, want, got)
		require.Equal(t, in != want, lowered)
	}
}

func TestCheckJobInterval(t *testing.T) {
	l := Limits{MinJobInterval: time.Hour}
	var e *JobIntervalError
	require.ErrorAs(t, l.CheckJobInterval(59*time.Minute), &e)
	require.Contains(t, e.Error(), "once every hour")
	require.NoError(t, l.CheckJobInterval(time.Hour))
}
