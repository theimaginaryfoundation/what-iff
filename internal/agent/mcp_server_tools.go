package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// MCPServerCaller is who an MCP call runs as: the account and, optionally, one of its personalities
// (nil for none). The caller has checked that the personality is the account's.
type MCPServerCaller struct {
	UserID      uuid.UUID
	Personality *models.Personality
}

// MCPServerResult is a served tool's outcome.
type MCPServerResult struct {
	// Text is the tool's JSON, or an error message.
	Text   string
	Images []MCPServerImage
	// IsError says the tool refused or failed in a way the calling model can read and act on.
	IsError bool
}

// MCPServerImage is an image a tool returned, base64 encoded.
type MCPServerImage struct {
	MIMEType string
	Data     string
}

// CallMCPServerTool runs one of tools.MCPServerTools for an agent outside What Iff (ADR 0x065).
//
// It is the agent's own tool, through the same dispatch as in a turn, in a conversation that does
// not exist: a chat with no ID. The tool therefore sees what any new conversation with the
// personality would. No turn runs, so nothing is metered; tools that spend credits are not in the
// list. The caller has already checked the token's scope.
//
// A returned error is an internal failure whose text is not for the client.
func (a *Agent) CallMCPServerTool(ctx context.Context, caller MCPServerCaller, tool tools.MCPServerTool, rawArgs json.RawMessage) (MCPServerResult, error) {
	if caller.UserID == uuid.Nil {
		return MCPServerResult{}, errors.New("mcp server tool call without a user")
	}
	if tool.NeedsPersonality && caller.Personality == nil {
		return MCPServerResult{Text: tool.Spec.Name + " needs a connection that acts as a personality", IsError: true}, nil
	}
	args, err := tool.PrepareArguments(rawArgs)
	if err != nil {
		return MCPServerResult{Text: err.Error(), IsError: true}, nil
	}
	if tool.Spec.Name == tools.GetPersonalityToolName {
		return mcpPersonalityResult(caller.Personality)
	}

	chat := &models.Chat{UserID: caller.UserID}
	if caller.Personality != nil {
		chat.PersonalityID = caller.Personality.ID
	}
	chatCtx := &chatContext{userID: caller.UserID, chat: chat, memoryProvenance: models.MemoryProvenanceUser}
	chatCtx.setOfferedTools(map[string]struct{}{tool.Spec.Name: {}})

	out, attachments, err := a.dispatchToolUse(ctx, chatCtx, provider.ToolUse{Name: tool.Spec.Name, Input: args})
	if err != nil {
		return MCPServerResult{}, fmt.Errorf("mcp server tool %s: %w", tool.Spec.Name, err)
	}
	res := MCPServerResult{Text: out, IsError: toolOutputFailed(out)}
	for _, att := range attachments {
		if att != nil && att.FileContent != "" { // base64, as find_context loads an image
			res.Images = append(res.Images, MCPServerImage{MIMEType: att.FileType, Data: att.FileContent})
		}
	}
	return res, nil
}

// toolOutputFailed reports whether a tool's JSON says it refused: the tools return a refusal as a
// result with an error field, and MCP clients look for a flag.
func toolOutputFailed(out string) bool {
	var res struct {
		Error string `json:"error"`
	}
	return json.Unmarshal([]byte(out), &res) == nil && res.Error != ""
}

func mcpPersonalityResult(p *models.Personality) (MCPServerResult, error) {
	out, err := marshalToolOutput(struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		SystemPrompt string `json:"system_prompt"`
		Scratchpad   string `json:"scratchpad"`
	}{p.ID.String(), p.Name, p.SystemPrompt, p.Scratchpad})
	return MCPServerResult{Text: out}, err
}
