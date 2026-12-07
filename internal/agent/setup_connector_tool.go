package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// setupConnectorTool waits on the existing interactive prompt infrastructure.
// Credentials and connector operations never pass through the model or prompt response.
func (a *Agent) setupConnectorTool(ctx context.Context, chatCtx *chatContext, input []byte) (string, error) {
	if chatCtx == nil || chatCtx.chat == nil || chatCtx.chat.IsSandboxed() || chatCtx.promptJob == nil {
		return "", fmt.Errorf("connector setup is available only in an interactive non-sandbox web chat")
	}
	payload, err := agenttools.ParseSetupConnectorArgs(input)
	if err != nil {
		return "", err
	}
	// Freeze even on cancellation/timeout: the user might have saved or attached the
	// connector before dismissing the prompt. Do not let a later scope refresh expose it.
	if chatCtx.connectorSetupScope == nil {
		chatCtx.connectorSetupScope = make(map[uuid.UUID]struct{}, len(chatCtx.mcpServers))
		for _, server := range chatCtx.mcpServers {
			if server != nil {
				chatCtx.connectorSetupScope[server.ID] = struct{}{}
			}
		}
	}
	out, err := a.awaitPrompt(ctx, chatCtx, models.AgentPromptSourceAgent, toolUseIDFrom(ctx), payload)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return "", err
		}
		return "", fmt.Errorf("could not complete the connector setup prompt")
	}
	status := "no_answer"
	instruction := "The user has not confirmed completion. Do not assume the connector exists or repeat the proposal without a new request. Connector enabling and newly attached tools are deferred until the next turn."
	if out.answered() {
		status = "cancelled"
		if out.response.Action == models.AgentPromptAccept {
			status = "user_confirmed"
			instruction = "The web client reports the user completed setup. Newly connected tools are deferred until the next turn by the agent. Check the attached connector inventory then. Do not call enable_connectors again this turn or ask for credentials."
		}
	}
	return marshalToolJSON(map[string]any{
		"status": status, "confirmed": status == "user_confirmed",
		"turn_id": chatCtx.promptJob.ID.String(), "prompt_id": out.promptID.String(),
		"new_tools_available_this_turn": false, "instruction": instruction,
	})
}
