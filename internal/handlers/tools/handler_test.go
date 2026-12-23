package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"go.uber.org/zap"
)

func TestListToolsSerializesResolvedDisplayDescriptions(t *testing.T) {
	handler := NewHandler(zap.NewNop(), true, nil)
	req := httptest.NewRequest(http.MethodGet, "/tools", nil)
	recorder := httptest.NewRecorder()

	handler.ListTools(recorder, req)

	require.Equal(t, http.StatusOK, recorder.Code)
	var got []agent.ToolMeta
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &got))
	require.Equal(t, agent.GetAvailableTools(req.Context(), true), got)

	byName := make(map[string]string, len(got))
	for _, tool := range got {
		byName[tool.Name] = tool.Description
	}
	require.Equal(t, "Add to this personality's working notes, which carry over to every thread with this personality.", byName["update_scratchpad"])
	require.NotEmpty(t, byName["create_agent_job"])
	require.NotEmpty(t, byName["find_context"])
	require.Contains(t, recorder.Body.String(), `"guide":`, "tool tooltips need the guide in the JSON")
}

type fakeChatTools struct {
	userID, chatID uuid.UUID
	err            error
}

func (f *fakeChatTools) AvailableToolsForChat(_ context.Context, userID, chatID uuid.UUID) ([]agent.ToolMeta, error) {
	f.userID, f.chatID = userID, chatID
	return []agent.ToolMeta{{Name: "post_to_discord", Description: "Post."}}, f.err
}

func TestListToolsForAChat(t *testing.T) {
	user, chat := uuid.New(), uuid.New()
	get := func(fake *fakeChatTools, chatID string, signedIn bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/tools?chat_id="+chatID, nil)
		if signedIn {
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, user))
		}
		rec := httptest.NewRecorder()
		NewHandler(zap.NewNop(), true, fake).ListTools(rec, req)
		return rec
	}

	fake := &fakeChatTools{}
	rec := get(fake, chat.String(), true)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "post_to_discord")
	require.Equal(t, user, fake.userID, "looked up as the signed-in user")
	require.Equal(t, chat, fake.chatID)

	require.Equal(t, http.StatusUnauthorized, get(&fakeChatTools{}, chat.String(), false).Code)
	require.Equal(t, http.StatusBadRequest, get(&fakeChatTools{}, "nope", true).Code)
	require.Equal(t, http.StatusNotFound, get(&fakeChatTools{err: datastore.ErrChatNotFound}, chat.String(), true).Code)
	require.Equal(t, http.StatusInternalServerError, get(&fakeChatTools{err: errors.New("down")}, chat.String(), true).Code)
}
