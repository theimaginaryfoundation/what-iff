package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/openai/openai-go/v3"
	ooption "github.com/openai/openai-go/v3/option"
	"github.com/theimaginaryfoundation/what-iff/internal/softwall"
)

func TestClient_StopsWhenTheKeyIsSpent(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"code":"api_key_spend_limit_exceeded","message":"limit"}}`))
	}))
	defer srv.Close()
	c := newClient("m", "k", "", t.TempDir(), 1, 1, 1, 1)
	c.c = openai.NewClient(ooption.WithAPIKey("k"), ooption.WithBaseURL(srv.URL), ooption.WithMaxRetries(0))
	for range 3 {
		if _, err := c.caller("")(t.Context(), softwall.Request{Input: "x"}); !errors.Is(err, errStopped) {
			t.Fatalf("got %v, want errStopped", err)
		}
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("the refused key was used %d times", n)
	}
}

func TestDecideAll_NoAnswerIsNotAnAnswer(t *testing.T) {
	c := newClient("m", "", "", t.TempDir(), 1, 1, 1, 1)
	c.offline = true
	judge := softwall.Judge{Call: c.caller("")}
	_, err := decideAll(t.Context(), judge.Decide, softwall.Policy{Kind: softwall.KindIn, Rule: "game things"}, []item{{Text: "x"}})
	if !errors.Is(err, errOffline) {
		t.Fatalf("got %v, want errOffline", err)
	}
}
