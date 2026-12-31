package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

type mockProvider struct {
	createChatMessageFn func(ctx context.Context, userID uuid.UUID, chatMessage models.ChatMessage) (*models.ChatMessage, error)
	createTokenFn       func(ctx context.Context, userID uuid.UUID, name string, scopes []models.WebhookScope) (*models.WebhookToken, string, error)

	// Reads (see reads_test.go). Each records what the handler asked for.
	listChatsFn          func(ctx context.Context, userID uuid.UUID, page, pageSize int, filters models.ChatFilters) (*models.PaginatedResponse, error)
	listPersonalitiesFn  func(ctx context.Context, userID uuid.UUID, page, pageSize int, filters models.PersonalityFilters) (*models.PaginatedResponse, error)
	listMessagesFn       func(ctx context.Context, userID, chatID uuid.UUID, page, pageSize int, filters models.ChatMessageFilters) (*models.PaginatedResponse, error)
	listMessagesBeforeFn func(ctx context.Context, userID, chatID uuid.UUID, beforeSentAt time.Time, beforeID uuid.UUID, pageSize int, filters models.ChatMessageFilters) (*models.PaginatedResponse, error)
	getMessageFn         func(ctx context.Context, userID, messageID uuid.UUID) (*models.ChatMessage, error)
	getSummaryFn         func(ctx context.Context, userID, chatID uuid.UUID) (*models.ChatSummary, error)
	getJobFn             func(ctx context.Context, userID, jobID uuid.UUID) (*models.Job, error)
}

func (m *mockProvider) CreateWebhookToken(ctx context.Context, userID uuid.UUID, name string, scopes []models.WebhookScope) (*models.WebhookToken, string, error) {
	if m.createTokenFn != nil {
		return m.createTokenFn(ctx, userID, name, scopes)
	}
	return nil, "", errors.New("not implemented")
}

func (m *mockProvider) ListWebhookTokens(ctx context.Context, userID uuid.UUID) ([]*models.WebhookToken, error) {
	return nil, errors.New("not implemented")
}

func (m *mockProvider) RevokeWebhookToken(ctx context.Context, userID, tokenID uuid.UUID) error {
	return errors.New("not implemented")
}

func (m *mockProvider) CreateChatMessage(ctx context.Context, userID uuid.UUID, chatMessage models.ChatMessage) (*models.ChatMessage, error) {
	if m.createChatMessageFn != nil {
		return m.createChatMessageFn(ctx, userID, chatMessage)
	}
	return nil, errors.New("not implemented")
}

type mockAgent struct {
	handleUserMessageFn     func(ctx context.Context, request models.ChatMessage) (*models.ChatMessageResponse, error)
	handleBackgroundAsyncFn func(ctx context.Context, chatID uuid.UUID, prompt string, modelOverrideID *uuid.UUID, personalityOverrideID *uuid.UUID) (*models.ChatMessageResponse, error)
	lastBackgroundSkills    []uuid.UUID
	lastUserMessageInput    *models.ChatMessage
	lastBackgroundPrompt    string
	lastBackgroundChatID    uuid.UUID
}

func (m *mockAgent) HandleUserMessage(ctx context.Context, request models.ChatMessage) (*models.ChatMessageResponse, error) {
	msg := request
	m.lastUserMessageInput = &msg
	if m.handleUserMessageFn != nil {
		return m.handleUserMessageFn(ctx, request)
	}
	return nil, errors.New("not implemented")
}

func (m *mockAgent) HandleAgentJobPrompt(ctx context.Context, chatID uuid.UUID, prompt string, modelOverrideID *uuid.UUID, personalityOverrideID *uuid.UUID, ritualIDs []uuid.UUID, trackingJob *models.Job) (*models.ChatMessage, error) {
	return nil, errors.New("not implemented")
}

func (m *mockAgent) HandleAgentJobPromptAsync(ctx context.Context, chatID uuid.UUID, prompt string, modelOverrideID *uuid.UUID, personalityOverrideID *uuid.UUID, ritualIDs []uuid.UUID) (*models.ChatMessageResponse, error) {
	m.lastBackgroundSkills = ritualIDs
	m.lastBackgroundPrompt = prompt
	m.lastBackgroundChatID = chatID
	if m.handleBackgroundAsyncFn != nil {
		return m.handleBackgroundAsyncFn(ctx, chatID, prompt, modelOverrideID, personalityOverrideID)
	}
	return nil, errors.New("not implemented")
}

func newWebhookRequest(t *testing.T, body any, chatID uuid.UUID) *http.Request {
	t.Helper()
	bodyBytes, err := json.Marshal(body)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/chat/"+chatID.String()+"/messages", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	req = mux.SetURLVars(req, map[string]string{"chatId": chatID.String()})
	return req
}

func TestSendChatMessage_Unauthorized(t *testing.T) {
	t.Parallel()

	h := NewHandler(&mockProvider{}, &mockAgent{}, zap.NewNop())
	rec := httptest.NewRecorder()
	req := newWebhookRequest(t, map[string]any{
		"mode":    "user",
		"message": "hello",
	}, uuid.New())

	h.SendChatMessage(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

// A webhook token reads only so much of a message: over the limit nothing is sent to the agent.
func TestSendChatMessage_RefusesAnOversizedBody(t *testing.T) {
	t.Parallel()

	agent := &mockAgent{}
	h := NewHandler(&mockProvider{}, agent, zap.NewNop())
	req := newWebhookRequest(t, map[string]any{
		"mode":    "user",
		"message": strings.Repeat("a", handlerutils.MaxJSONBodyBytes),
	}, uuid.New())
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New()))
	rec := httptest.NewRecorder()

	h.SendChatMessage(rec, req)
	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	require.Nil(t, agent.lastUserMessageInput)
}

func TestSendChatMessage_UserMode(t *testing.T) {
	t.Parallel()

	chatID := uuid.New()
	userID := uuid.New()
	agent := &mockAgent{
		handleUserMessageFn: func(ctx context.Context, request models.ChatMessage) (*models.ChatMessageResponse, error) {
			return &models.ChatMessageResponse{
				ID:    uuid.New(),
				JobID: "job-123",
				Type:  "chat_message",
			}, nil
		},
	}
	h := NewHandler(&mockProvider{}, agent, zap.NewNop())

	req := newWebhookRequest(t, map[string]any{
		"mode":    "user",
		"message": "hello webhook",
	}, chatID)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	rec := httptest.NewRecorder()

	h.SendChatMessage(rec, req)
	require.Equal(t, http.StatusAccepted, rec.Code)
	require.NotNil(t, agent.lastUserMessageInput)
	require.Equal(t, chatID, agent.lastUserMessageInput.ChatID)
	require.Equal(t, models.MessageOriginUser, agent.lastUserMessageInput.Origin)
}

func TestSendChatMessage_AssistantMode(t *testing.T) {
	t.Parallel()

	chatID := uuid.New()
	userID := uuid.New()
	provider := &mockProvider{
		createChatMessageFn: func(ctx context.Context, gotUserID uuid.UUID, chatMessage models.ChatMessage) (*models.ChatMessage, error) {
			require.Equal(t, userID, gotUserID)
			require.Equal(t, chatID, chatMessage.ChatID)
			require.Equal(t, models.MessageOriginAssistant, chatMessage.Origin)
			require.Equal(t, "none", chatMessage.GenerationModel)
			require.Equal(t, "webhook", chatMessage.GenerationPersonality)
			return &models.ChatMessage{ID: uuid.New()}, nil
		},
	}
	h := NewHandler(provider, &mockAgent{}, zap.NewNop())

	req := newWebhookRequest(t, map[string]any{
		"mode":    "assistant",
		"message": "assistant payload",
	}, chatID)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	rec := httptest.NewRecorder()

	h.SendChatMessage(rec, req)
	require.Equal(t, http.StatusCreated, rec.Code)
}

func TestSendChatMessage_BackgroundMode(t *testing.T) {
	t.Parallel()

	modelID := uuid.New()
	tests := []struct {
		name    string
		modelID *uuid.UUID
	}{
		{name: "without model override"},
		{name: "with model override", modelID: &modelID},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chatID := uuid.New()
			userID := uuid.New()
			agent := &mockAgent{
				handleBackgroundAsyncFn: func(ctx context.Context, gotChatID uuid.UUID, prompt string, modelOverrideID *uuid.UUID, personalityOverrideID *uuid.UUID) (*models.ChatMessageResponse, error) {
					require.Equal(t, chatID, gotChatID)
					require.Equal(t, "run now", prompt)
					require.Equal(t, tt.modelID, modelOverrideID)
					require.Nil(t, personalityOverrideID)
					jobID := uuid.New()
					return &models.ChatMessageResponse{
						ID:    jobID,
						JobID: jobID.String(),
						Type:  "agent_job_run",
					}, nil
				},
			}
			h := NewHandler(&mockProvider{}, agent, zap.NewNop())

			skillID := uuid.New()
			body := map[string]any{
				"mode":    "background",
				"message": "run now",
				"rituals": []map[string]any{{"id": skillID}},
			}
			if tt.modelID != nil {
				body["model_id"] = tt.modelID
			}
			req := newWebhookRequest(t, body, chatID)
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
			rec := httptest.NewRecorder()

			h.SendChatMessage(rec, req)
			require.Equal(t, http.StatusAccepted, rec.Code)
			require.Equal(t, []uuid.UUID{skillID}, agent.lastBackgroundSkills)
		})
	}
}

func TestSendChatMessage_CrossUserChatNotFound(t *testing.T) {
	t.Parallel()

	chatID := uuid.New()
	userID := uuid.New()
	provider := &mockProvider{
		createChatMessageFn: func(ctx context.Context, _ uuid.UUID, _ models.ChatMessage) (*models.ChatMessage, error) {
			return nil, datastore.ErrChatNotFound
		},
	}
	h := NewHandler(provider, &mockAgent{}, zap.NewNop())

	req := newWebhookRequest(t, map[string]any{
		"mode":    "assistant",
		"message": "cross user attempt",
	}, chatID)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	rec := httptest.NewRecorder()

	h.SendChatMessage(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)
}

// A message a model will answer has the app's length limit, and no send may be larger than 1 MB.
func TestSendChatMessage_Limits(t *testing.T) {
	t.Parallel()
	accept := &models.ChatMessageResponse{ID: uuid.New(), JobID: uuid.NewString(), Type: "chat_message"}
	agent := &mockAgent{
		handleUserMessageFn: func(context.Context, models.ChatMessage) (*models.ChatMessageResponse, error) { return accept, nil },
		handleBackgroundAsyncFn: func(context.Context, uuid.UUID, string, *uuid.UUID, *uuid.UUID) (*models.ChatMessageResponse, error) {
			return accept, nil
		},
	}
	provider := &mockProvider{createChatMessageFn: func(_ context.Context, _ uuid.UUID, m models.ChatMessage) (*models.ChatMessage, error) {
		return &m, nil
	}}
	h := NewHandler(provider, agent, zap.NewNop())
	for _, tc := range []struct {
		mode   string
		length int
		want   int
	}{
		{"user", handlerutils.TextLimitHardMax, http.StatusAccepted},
		{"user", handlerutils.TextLimitHardMax + 1, http.StatusBadRequest},
		{"background", handlerutils.TextLimitHardMax, http.StatusAccepted},
		{"background", handlerutils.TextLimitHardMax + 1, http.StatusBadRequest},
		{"assistant", handlerutils.TextLimitHardMax + 1, http.StatusCreated},
		{"assistant", 1 << 20, http.StatusRequestEntityTooLarge},
	} {
		req := newWebhookRequest(t, map[string]any{"mode": tc.mode, "message": strings.Repeat("a", tc.length)}, uuid.New())
		req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New()))
		rec := httptest.NewRecorder()
		h.SendChatMessage(rec, req)
		require.Equal(t, tc.want, rec.Code, "%s, %d characters", tc.mode, tc.length)
		if tc.want == http.StatusBadRequest {
			require.Contains(t, rec.Body.String(), models.ErrCodeMessageTooLong)
		}
	}
}
