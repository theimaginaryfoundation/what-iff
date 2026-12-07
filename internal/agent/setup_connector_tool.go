package agent

import (
	"context"
	"fmt"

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
	out, err := a.awaitPrompt(ctx, chatCtx, models.AgentPromptSourceAgent, toolUseIDFrom(ctx), payload)
	if err != nil {
		return "", err
	}
	status := "no_answer"
	instruction := "The user has not confirmed completion. Do not assume the connector exists or repeat the proposal without a new request."
	if out.answered() {
		status = "cancelled"
		if out.response.Action == models.AgentPromptAccept {
			status = "user_confirmed"
			instruction = "The web client reports the user completed setup. Check the attached connector inventory on the next turn before claiming tools are available. Do not ask for credentials."
		}
	}
	return marshalToolJSON(map[string]any{"status": status, "instruction": instruction})
}
