package agent

// The approval rule of the post_to_* tools (post_to_discord, post_to_slack, post_to_buzz), shared
// by the three relays (ADR 0x025, "Approval before a post").
//
// A relay thread is normally sandboxed: what other people say there cannot reach the account. A
// post from one of the owner's own threads goes the other way, carrying whatever that thread knows
// into a room other people read, so it needs the owner's approval. The rest runs as it is: a
// thread's own channel, and a channel whose thread the owner took out of its sandbox. A channel's
// "Agents may post here without asking" switch (post_without_asking on its binding) lifts the rule
// for that channel, which is also the only way a turn nobody can answer (a job, a webhook or relay
// run) can post there.
//
// The composer's "Post the next reply" checkbox is the person's own action and is not gated.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// relayPostTarget is a channel a post_to_* tool can post to, the same shape for every relay.
type relayPostTarget struct {
	toolName string
	platform string
	// label is the channel's name as the model and the person see it ("#general").
	label     string
	bindingID uuid.UUID
	// chatID is the relay thread bound to the channel.
	chatID uuid.UUID
	// withoutAsking is the channel's "Agents may post here without asking" switch.
	withoutAsking bool
	// schedule marks the reply being written for posting to the channel.
	schedule func(ctx context.Context) error
}

// where names the channel with its platform ("#general on Slack").
func (t relayPostTarget) where() string { return t.label + " on " + t.platform }

// post marks the reply for posting and returns the tool result.
func (t relayPostTarget) post(ctx context.Context) (string, error) {
	if err := t.schedule(ctx); err != nil {
		return "", fmt.Errorf("could not schedule the post: %w", err)
	}
	return relayPostResult(t.toolName, t.where()), nil
}

// relayPostTool is what the shared code needs from one relay's tool.
type relayPostTool struct {
	// chats reads the thread bound to a channel; nil without storage.
	chats func(a *Agent) relayChatStore
	// reaches reports whether the chat has any channel to post to.
	reaches func(ctx context.Context, a *Agent, chat *models.Chat) bool
	// resolve finds the channel a call names, or fails with what the model should do instead.
	resolve func(ctx context.Context, a *Agent, chat *models.Chat, input []byte) (relayPostTarget, error)
}

// relayChatStore is the part of the relay tools' storage the approval rule reads.
type relayChatStore interface {
	GetChat(ctx context.Context, userID, id uuid.UUID) (*models.Chat, error)
}

// relayPostTools are the post_to_* tools, by name. Each is an approval-required tool
// (builtinApprovalGatedTools) whose prepare is prepareRelayPost.
var relayPostTools = map[string]relayPostTool{
	discordPostToolName: {
		chats: func(a *Agent) relayChatStore { return discordToolStoreFor(a) },
		reaches: func(ctx context.Context, a *Agent, chat *models.Chat) bool {
			return len(discordChannelsFor(ctx, discordToolStoreFor(a), chat)) > 0
		},
		resolve: func(ctx context.Context, a *Agent, chat *models.Chat, input []byte) (relayPostTarget, error) {
			return resolveDiscordPost(ctx, discordToolStoreFor(a), chat, input)
		},
	},
	slackPostToolName: {
		chats: func(a *Agent) relayChatStore { return slackToolStoreFor(a) },
		reaches: func(ctx context.Context, a *Agent, chat *models.Chat) bool {
			return len(slackChannelsFor(ctx, slackToolStoreFor(a), chat)) > 0
		},
		resolve: func(ctx context.Context, a *Agent, chat *models.Chat, input []byte) (relayPostTarget, error) {
			return resolveSlackPost(ctx, slackToolStoreFor(a), chat, input)
		},
	},
	buzzPostToolName: {
		chats: func(a *Agent) relayChatStore { return buzzToolStoreFor(a) },
		reaches: func(ctx context.Context, a *Agent, chat *models.Chat) bool {
			return len(buzzChannelsFor(ctx, buzzToolStoreFor(a), chat)) > 0
		},
		resolve: func(ctx context.Context, a *Agent, chat *models.Chat, input []byte) (relayPostTarget, error) {
			return resolveBuzzPost(ctx, buzzToolStoreFor(a), chat, input)
		},
	},
}

// relayPostNeedsApproval is the rule. A bound thread that cannot be read counts as sandboxed
// (fail closed).
func relayPostNeedsApproval(ctx context.Context, store relayChatStore, chat *models.Chat, target relayPostTarget) bool {
	if target.withoutAsking || target.chatID == chat.ID {
		return false
	}
	bound, err := store.GetChat(ctx, chat.UserID, target.chatID)
	return err != nil || bound == nil || bound.IsSandboxed()
}

// prepareRelayPost is the approval gate's first step for a post_to_* call: it finds the channel and
// decides whether the person has to approve. A call that needs no approval is pre-approved, so it
// also runs on a turn nobody can answer.
func (a *Agent) prepareRelayPost(ctx context.Context, chatCtx *chatContext, tool relayPostTool, input []byte) (*pendingApproval, error) {
	chat := chatCtx.chat
	target, err := tool.resolve(ctx, a, chat, input)
	if err != nil {
		return nil, err
	}
	if !relayPostNeedsApproval(ctx, tool.chats(a), chat, target) {
		return &pendingApproval{
			preApproved: true,
			execute:     func(ctx context.Context, _ approvalRecord) (string, error) { return target.post(ctx) },
		}, nil
	}
	return &pendingApproval{
		title: fmt.Sprintf("Post this reply to %s", target.where()),
		message: fmt.Sprintf("The reply being written now will be posted to %s exactly as it is written, where the people in that channel can read it. "+
			"There is no text to show yet: it is written after you answer.", target.where()),
		changes: []models.AgentPromptChange{{Field: "channel", Label: "Channel", After: target.where()}},
		execute: func(ctx context.Context, approval approvalRecord) (string, error) {
			// The person approved this channel; it may have been disconnected, or connected to
			// another thread, while the card waited.
			now, err := tool.resolve(ctx, a, chat, input)
			if err != nil {
				return "", err
			}
			if now.bindingID != target.bindingID || now.chatID != target.chatID {
				return "", fmt.Errorf("the connection to %s changed while the user was deciding, so the reply will not be posted there; call %s again if they still want it", target.where(), target.toolName)
			}
			out, err := now.post(ctx)
			if err != nil {
				return "", err
			}
			if note := strings.TrimSpace(approval.note); note != "" {
				out += fmt.Sprintf(" The user approved it with this note, so take it into account: %q", note)
			}
			return out, nil
		},
		notApproved: fmt.Sprintf("the reply you are writing will not be posted to %s", target.where()),
		unavailable: fmt.Errorf("posting to %s needs the user's approval, and nobody can approve it in this run, so this reply will not be posted there. "+
			"Say so in your reply, and that they can allow it by turning on \"Agents may post here without asking\" for that channel (Config > Tools > %s)",
			target.where(), target.platform),
	}, nil
}

// relayPostNotApproved reports whether a stored post_to_* result is the one of a post the person
// did not approve (notApprovedResult).
func relayPostNotApproved(output string) bool {
	var res struct {
		Approved *bool `json:"approved"`
	}
	return json.Unmarshal([]byte(output), &res) == nil && res.Approved != nil && !*res.Approved
}

// AvailableToolsForChat is GetAvailableTools plus the tools only some chats have: the post_to_*
// tools the chat's personality has a channel for, and look_outside where a sandbox has a door. Those
// are not UserToggleable in the catalog because the Tools tab would offer most chats a switch for a
// tool that is never there; where there is one, disabled_tools turns it off like any other tool.
func (a *Agent) AvailableToolsForChat(ctx context.Context, userID, chatID uuid.UUID) ([]ToolMeta, error) {
	chat, err := a.ds.GetChat(ctx, userID, chatID)
	if err != nil {
		return nil, err
	}
	out := append(GetAvailableTools(ctx, a.FirstPartyWebSearch()), a.relayPostToolsMeta(ctx, chat)...)
	if chat.IsSandboxed() && chat.SandboxDoor.Usable() {
		for _, def := range agenttools.FunctionToolCatalog() {
			if def.Spec.Name == agenttools.LookOutsideToolSpec.Name {
				out = append(out, toolMeta(def))
			}
		}
	}
	return out, nil
}

func (a *Agent) relayPostToolsMeta(ctx context.Context, chat *models.Chat) []ToolMeta {
	var out []ToolMeta
	for _, def := range agenttools.FunctionToolCatalog() {
		if tool, ok := relayPostTools[def.Spec.Name]; ok && tool.reaches(ctx, a, chat) {
			out = append(out, toolMeta(def))
		}
	}
	return out
}
