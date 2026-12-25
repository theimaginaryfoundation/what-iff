package chat

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"go.uber.org/zap"
)

// MessageAgent is the minimal agent surface needed by chat handlers.
// Keeping this as an interface makes the handler unit-testable.
type MessageAgent interface {
	HandleUserMessage(ctx context.Context, request models.ChatMessage) (*models.ChatMessageResponse, error)
	RetryUserChatMessage(ctx context.Context, chatID, messageID uuid.UUID) (*models.ChatMessageResponse, error)
}

// WelcomeMessageAgent is the minimal async prompt surface used for welcome generation.
type WelcomeMessageAgent interface {
	HandleWelcomeMessagePromptAsync(ctx context.Context, chatID uuid.UUID, prompt string, modelOverrideID *uuid.UUID, personalityOverrideID *uuid.UUID) (*models.ChatMessageResponse, error)
	// FirstPartyWebSearch selects how the greeting describes web search (ADR 0x021).
	FirstPartyWebSearch() bool
}

// HandlerConfig configures chat handler behavior.
type HandlerConfig struct {
	RequireBilling bool
}

// Handler handles assistant-related API requests
type Handler struct {
	ds     Store
	logger *zap.Logger
	agent  *agent.Agent
	// messageAgent is used by CreateChatMessage; it defaults to agent but can be overridden for tests.
	messageAgent MessageAgent
	welcomeAgent WelcomeMessageAgent
	// promptAgent answers a running turn's questions (ADR 0x042); defaults to agent.
	promptAgent PromptAgent
	// doorAgent tries out a sandbox door's rule (ADR 0x067); defaults to agent.
	doorAgent SandboxDoorAgent
	// doorPreviews limits how often a rule is tried out, which takes many model calls.
	doorPreviews *handlerutils.UserRateLimiter
	// appAgent serves MCP Apps' views and tool calls (ADR 0x042); defaults to agent.
	appAgent MCPAppAgent
	cfg      HandlerConfig
	// importTimeout bounds one background chat import (chatImportJobTimeout; tests shorten it).
	importTimeout time.Duration
	// files overrides agent.FileStore() for object cleanup; tests set it, nil uses the agent's.
	files storage.FileStore
}

// objectStore is the file store attachment objects live in, or nil when none is configured.
func (h *Handler) objectStore() storage.FileStore {
	if h.files != nil {
		return h.files
	}
	if h.agent != nil {
		return h.agent.FileStore()
	}
	return nil
}

// NewHandler creates a new assistant handler instance
func NewHandler(ds Store, logger *zap.Logger, agent *agent.Agent, cfg HandlerConfig) *Handler {
	h := &Handler{
		ds:           ds,
		logger:       logger,
		agent:        agent,
		messageAgent: agent,
		welcomeAgent: agent,
		cfg:          cfg,

		importTimeout: chatImportJobTimeout,
		doorPreviews:  handlerutils.NewUserRateLimiter(maxSandboxDoorPreviews, time.Hour),
	}
	if agent != nil {
		h.promptAgent = agent
		h.appAgent = agent
		h.doorAgent = agent
	}
	return h
}

// RegisterRoutes registers all chat-related routes
func (h *Handler) RegisterRoutes(router *mux.Router) {
	chatRouter := router.PathPrefix("/chat").Subrouter()

	// Specific routes first (before routes with path variables)
	chatRouter.HandleFunc("/import", h.ImportChats).Methods("POST")
	chatRouter.HandleFunc("/mark-all-read", h.MarkAllChatsRead).Methods("POST")

	chatRouter.HandleFunc("/{chatId}/chat-message/{messageId}/retry", h.RetryChatMessage).Methods("POST")
	chatRouter.HandleFunc("/{chatId}/chat-message/{messageId}/active-job", h.GetActiveChatMessageJob).Methods("GET")
	chatRouter.HandleFunc("/{chatId}/chat-message/{messageId}/bookmark", h.SetChatMessageBookmark).Methods("PATCH")
	chatRouter.HandleFunc("/{chatId}/bookmarks", h.GetChatMessageBookmarks).Methods("GET")
	chatRouter.HandleFunc("/{chatId}/background-notices", h.ListBackgroundNotices).Methods("GET")
	chatRouter.HandleFunc("/{chatId}/expression-runs", h.ListExpressionRuns).Methods("GET")
	chatRouter.HandleFunc("/{chatId}/background-notices/{noticeId}/dismiss", h.DismissBackgroundNotice).Methods("POST")
	chatRouter.HandleFunc("/{chatId}/active-job", h.GetActiveChatJob).Methods("GET")
	chatRouter.HandleFunc("/{chatId}/sandbox-door", h.GetSandboxDoor).Methods("GET")
	chatRouter.HandleFunc("/{chatId}/sandbox-door", h.PutSandboxDoor).Methods("PUT")
	chatRouter.HandleFunc("/{chatId}/sandbox-door/preview", h.PreviewSandboxDoor).Methods("POST")
	chatRouter.HandleFunc("/{chatId}/sandbox-door/items/{itemId}", h.RuleSandboxDoorItem).Methods("PUT")
	chatRouter.HandleFunc("/{chatId}/sandbox-door/items/{itemId}", h.DeleteSandboxDoorItem).Methods("DELETE")
	chatRouter.HandleFunc("/{chatId}/prompts/{promptId}/answer", h.AnswerPrompt).Methods("POST")
	chatRouter.HandleFunc("/{chatId}/tool-calls/{toolCallId}/app", h.GetMCPAppView).Methods("GET")
	chatRouter.HandleFunc("/{chatId}/tool-calls/{toolCallId}/app/tools/call", h.CallMCPAppTool).Methods("POST")
	chatRouter.HandleFunc("/{chatId}/tool-calls/{toolCallId}/app/model-context", h.UpdateMCPAppModelContext).Methods("PUT")
	chatRouter.HandleFunc("/{chatId}/chat-message", h.GetChatMessages).Methods("GET")
	chatRouter.HandleFunc("/{chatId}/chat-message", h.CreateChatMessage).Methods("POST")
	chatRouter.HandleFunc("/{chatId}/file-edit-grants", h.ListFileEditGrants).Methods("GET")
	chatRouter.HandleFunc("/{chatId}/file-edit-grants/{fileId}", h.GetFileEditGrant).Methods("GET")
	chatRouter.HandleFunc("/{chatId}/file-edit-grants/{fileId}", h.RevokeFileEditGrant).Methods("DELETE")
	chatRouter.HandleFunc("/{chatId}/welcome-message", h.CreateWelcomeMessage).Methods("POST")
	chatRouter.HandleFunc("/{chatId}/available-rituals", h.GetAvailableRituals).Methods("GET")
	chatRouter.HandleFunc("/{chatId}/loaded-skills", h.ListChatLoadedSkills).Methods("GET")
	chatRouter.HandleFunc("/{chatId}/loaded-skills/{ritualId}", h.UnloadChatSkill).Methods("DELETE")
	chatRouter.HandleFunc("/{chatId}/file-attachment", h.CreateFileAttachment).Methods("POST")
	chatRouter.HandleFunc("/{chatId}/context-files", h.ListChatContextFiles).Methods("GET")
	chatRouter.HandleFunc("/chat-message/{id}", h.GetChatMessage).Methods("GET")
	chatRouter.HandleFunc("/{id}/context", h.GetChatContext).Methods("GET")
	chatRouter.HandleFunc("/{id}/context", h.PatchChatContext).Methods("PATCH")

	chatMCPRouter := chatRouter.PathPrefix("/{chatId}").Subrouter()
	chatMCPRouter.HandleFunc("/mcp-servers", h.ListChatMCPServers).Methods("GET")
	chatMCPRouter.HandleFunc("/available-mcp-servers", h.ListAvailableChatMCPServers).Methods("GET")
	chatMCPRouter.HandleFunc("/mcp-servers/{mcpServerId}", h.AddMCPServerToChat).Methods("POST")
	chatMCPRouter.HandleFunc("/mcp-servers/{mcpServerId}", h.RemoveMCPServerFromChat).Methods("DELETE")
	// Backward-compatible singular aliases.
	chatMCPRouter.HandleFunc("/mcp-server", h.ListChatMCPServers).Methods("GET")
	chatMCPRouter.HandleFunc("/available-mcp-server", h.ListAvailableChatMCPServers).Methods("GET")
	chatMCPRouter.HandleFunc("/mcp-server/{mcpServerId}", h.AddMCPServerToChat).Methods("POST")
	chatMCPRouter.HandleFunc("/mcp-server/{mcpServerId}", h.RemoveMCPServerFromChat).Methods("DELETE")

	// Chat CRUD routes - these use path variables so they come after more specific routes
	chatRouter.HandleFunc("", h.ListChats).Methods("GET")
	chatRouter.HandleFunc("", h.CreateChat).Methods("POST")
	chatRouter.HandleFunc("/{id}", h.GetChat).Methods("GET")
	chatRouter.HandleFunc("/{id}", h.UpdateChat).Methods("PUT")
	chatRouter.HandleFunc("/{id}", h.PatchChat).Methods("PATCH")
	chatRouter.HandleFunc("/{id}/mark-read", h.MarkChatRead).Methods("POST")
	chatRouter.HandleFunc("/{id}/rehydrate", h.RehydrateChat).Methods("POST")
	chatRouter.HandleFunc("/{id}", h.DeleteChat).Methods("DELETE")
	chatRouter.HandleFunc("/{id}/export", h.ExportChat).Methods("GET")
	chatRouter.HandleFunc("/{id}/fork", h.ForkChat).Methods("POST")
	chatRouter.HandleFunc("/{id}/lineage", h.GetChatLineage).Methods("GET")
}
