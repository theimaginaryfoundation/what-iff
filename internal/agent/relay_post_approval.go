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
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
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
	name string
	// chats reads the thread bound to a channel; nil without storage.
	chats func(a *Agent) relayChatStore
	// reaches reports whether the chat has any channel to post to.
	reaches func(ctx context.Context, a *Agent, chat *models.Chat) (bool, error)
	// resolve finds the channel a call names, or fails with what the model should do instead.
	resolve func(ctx context.Context, a *Agent, chat *models.Chat, input []byte) (relayPostTarget, error)
}

// errChannelsUnread is a post_to_* call whose channels could not be read. It must not read as "no
// channels", which would have the agent tell the owner their connection is gone.
var errChannelsUnread = errors.New("the connected channels could not be read just now, so nothing will be posted; try again")

// logChannelsUnread records a failed read of the channels toolName can post to.
func (a *Agent) logChannelsUnread(toolName string, chat *models.Chat, err error) {
	a.logger.Error("failed to read the channels a chat can post to",
		zap.String("tool", toolName), zap.String("chat_id", chat.ID.String()), zap.Error(err))
}

// resolveRelayPost is tool.resolve with a failed read logged, and its cause kept from the model.
func (a *Agent) resolveRelayPost(ctx context.Context, tool relayPostTool, chat *models.Chat, input []byte) (relayPostTarget, error) {
	target, err := tool.resolve(ctx, a, chat, input)
	if errors.Is(err, errChannelsUnread) {
		a.logChannelsUnread(tool.name, chat, err)
		return relayPostTarget{}, errChannelsUnread
	}
	return target, err
}

// relayChatStore is the part of the relay tools' storage the approval rule reads.
type relayChatStore interface {
	GetChat(ctx context.Context, userID, id uuid.UUID) (*models.Chat, error)
}

// relayPostTools are the post_to_* tools, by name. Each is an approval-required tool
// (builtinApprovalGatedTools) whose prepare is prepareRelayPost.
var relayPostTools = map[string]relayPostTool{
	discordPostToolName: {
		name:  discordPostToolName,
		chats: func(a *Agent) relayChatStore { return discordToolStoreFor(a) },
		reaches: func(ctx context.Context, a *Agent, chat *models.Chat) (bool, error) {
			channels, err := discordChannelsFor(ctx, discordToolStoreFor(a), chat)
			return len(channels) > 0, err
		},
		resolve: func(ctx context.Context, a *Agent, chat *models.Chat, input []byte) (relayPostTarget, error) {
			return resolveDiscordPost(ctx, discordToolStoreFor(a), chat, input)
		},
	},
	slackPostToolName: {
		name:  slackPostToolName,
		chats: func(a *Agent) relayChatStore { return slackToolStoreFor(a) },
		reaches: func(ctx context.Context, a *Agent, chat *models.Chat) (bool, error) {
			channels, err := slackChannelsFor(ctx, slackToolStoreFor(a), chat)
			return len(channels) > 0, err
		},
		resolve: func(ctx context.Context, a *Agent, chat *models.Chat, input []byte) (relayPostTarget, error) {
			return resolveSlackPost(ctx, slackToolStoreFor(a), chat, input)
		},
	},
	buzzPostToolName: {
		name:  buzzPostToolName,
		chats: func(a *Agent) relayChatStore { return buzzToolStoreFor(a) },
		reaches: func(ctx context.Context, a *Agent, chat *models.Chat) (bool, error) {
			channels, err := buzzChannelsFor(ctx, buzzToolStoreFor(a), chat)
			return len(channels) > 0, err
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
	target, err := a.resolveRelayPost(ctx, tool, chat, input)
	if err != nil {
		return nil, err
	}
	pending := &pendingApproval{
		preApproved: !relayPostNeedsApproval(ctx, tool.chats(a), chat, target),
		title:       fmt.Sprintf("Post this reply to %s", target.where()),
		message: fmt.Sprintf("The reply being written now will be posted to %s exactly as it is written, where the people in that channel can read it. "+
			"There is no text to show yet: it is written after you answer.", target.where()),
		changes: []models.AgentPromptChange{{Field: "channel", Label: "Channel", After: target.where()}},
		execute: func(ctx context.Context, approval approvalRecord) (string, error) {
			if !approval.asked() {
				return target.post(ctx)
			}
			// The person approved this channel; it may have been disconnected, or connected to
			// another thread, while the card waited.
			now, err := a.resolveRelayPost(ctx, tool, chat, input)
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
	}
	if !pending.preApproved {
		// Only here does the channel's own switch allow it; a build may ask for reasons of its own.
		pending.unavailable = fmt.Errorf("posting to %s needs the user's approval, and nobody can approve it in this run, so this reply will not be posted there. "+
			"Say so in your reply, and that they can allow it by turning on \"Agents may post here without asking\" for that channel (Config > Tools > %s)",
			target.where(), target.platform)
	}
	return pending, nil
}

// relayPostNotApproved reports whether a stored post_to_* result is the one of a post the person
// did not approve (notApprovedResult).
func relayPostNotApproved(output string) bool {
	var res struct {
		Approved *bool `json:"approved"`
	}
	return json.Unmarshal([]byte(output), &res) == nil && res.Approved != nil && !*res.Approved
}

// AvailableToolsForChat is GetAvailableTools plus the post_to_* tools the chat's personality has a
// channel for. Those are not UserToggleable in the catalog because most personalities have no
// channel, and the Tools tab would offer a switch for a tool that is never there; where there is a
// channel, disabled_tools turns them off like any other tool.
func (a *Agent) AvailableToolsForChat(ctx context.Context, userID, chatID uuid.UUID) ([]ToolMeta, error) {
	chat, err := a.ds.GetChat(ctx, userID, chatID)
	if err != nil {
		return nil, err
	}
	return append(GetAvailableTools(ctx, a.FirstPartyWebSearch()), a.relayPostToolsMeta(ctx, chat)...), nil
}

func (a *Agent) relayPostToolsMeta(ctx context.Context, chat *models.Chat) []ToolMeta {
	var out []ToolMeta
	for _, def := range agenttools.FunctionToolCatalog() {
		tool, ok := relayPostTools[def.Spec.Name]
		if !ok {
			continue
		}
		reaches, err := tool.reaches(ctx, a, chat)
		if err != nil {
			a.logChannelsUnread(tool.name, chat, err)
		}
		if reaches {
			out = append(out, toolMeta(def))
		}
	}
	return out
}
