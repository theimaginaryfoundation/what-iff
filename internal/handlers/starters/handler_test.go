package starters

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/apicontext"
	"github.com/theimaginaryfoundation/what-iff/internal/onboarding"
)

type fakeService struct {
	chooseErr  error
	skipErr    error
	restartErr error
	chosen     string
}

func (f *fakeService) State(context.Context, uuid.UUID) (onboarding.State, error) {
	return onboarding.State{Status: "pending", Catalogue: &onboarding.PublicCatalogue{Heading: "Hi", Categories: []onboarding.PublicCategory{}}}, nil
}

func (f *fakeService) Choose(_ context.Context, _ uuid.UUID, optionID string) (onboarding.Choice, error) {
	f.chosen = optionID
	if f.chooseErr != nil {
		return onboarding.Choice{}, f.chooseErr
	}
	return onboarding.Choice{PersonalityID: uuid.New(), Name: "Eddy"}, nil
}

func (f *fakeService) Skip(context.Context, uuid.UUID) error { return f.skipErr }

func (f *fakeService) Restart(context.Context, uuid.UUID) error { return f.restartErr }

func serve(t *testing.T, svc Service, method, path, body string, authed bool) *httptest.ResponseRecorder {
	t.Helper()
	router := mux.NewRouter()
	NewHandler(svc, zap.NewNop()).RegisterRoutes(router)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if authed {
		req = req.WithContext(apicontext.WithUserID(req.Context(), uuid.New()))
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestGetState(t *testing.T) {
	rec := serve(t, &fakeService{}, http.MethodGet, "/onboarding", "", true)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"pending"`) || !strings.Contains(rec.Body.String(), `"heading":"Hi"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := serve(t, &fakeService{}, http.MethodGet, "/onboarding", "", false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %d", rec.Code)
	}
}

func TestChooseStatusCodes(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{nil, http.StatusOK},
		{onboarding.ErrUnknownOption, http.StatusBadRequest},
		{onboarding.ErrNotPending, http.StatusConflict},
		{onboarding.ErrUnavailable, http.StatusNotFound},
		{fmt.Errorf("%w: delisted", onboarding.ErrInstallFailed), http.StatusBadGateway},
		{errors.New("db down"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		svc := &fakeService{chooseErr: tc.err}
		rec := serve(t, svc, http.MethodPost, "/onboarding/choose", `{"option_id":" eddy "}`, true)
		if rec.Code != tc.want {
			t.Errorf("%v: got %d want %d (%s)", tc.err, rec.Code, tc.want, rec.Body)
		}
		if svc.chosen != "eddy" {
			t.Errorf("option id not trimmed: %q", svc.chosen)
		}
	}
	if rec := serve(t, &fakeService{}, http.MethodPost, "/onboarding/choose", `{}`, true); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing option id: %d", rec.Code)
	}
}

func TestSkip(t *testing.T) {
	if rec := serve(t, &fakeService{}, http.MethodPost, "/onboarding/skip", "", true); rec.Code != http.StatusNoContent {
		t.Fatalf("skip: %d", rec.Code)
	}
	if rec := serve(t, &fakeService{skipErr: onboarding.ErrNotPending}, http.MethodPost, "/onboarding/skip", "", true); rec.Code != http.StatusConflict {
		t.Fatalf("skip twice: %d", rec.Code)
	}
}

func TestRestart(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{nil, http.StatusNoContent},
		{onboarding.ErrNotRestartable, http.StatusConflict},
		{onboarding.ErrUnavailable, http.StatusNotFound},
		{errors.New("db down"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		if rec := serve(t, &fakeService{restartErr: tc.err}, http.MethodPost, "/onboarding/restart", "", true); rec.Code != tc.want {
			t.Errorf("%v: got %d want %d", tc.err, rec.Code, tc.want)
		}
	}
	if rec := serve(t, &fakeService{}, http.MethodPost, "/onboarding/restart", "", false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %d", rec.Code)
	}
}
