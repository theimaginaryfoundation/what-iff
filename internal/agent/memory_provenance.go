package agent

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/memoryutil"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// Memory provenance (models.MemoryProvenance). A relay thread (Discord, Buzz or Slack) is a
// conversation with people outside the account: whoever the binding lets tag the bot. What the agent learns
// there is stored as external, so it is shown to the model as unverified and attributed to its
// speaker wherever it is read later (memoryutil.FormatMemoryForContext), and the owner can review
// it in the memory manager. Scope is chosen exactly as in any chat (a sandboxed relay thread always
// writes Chat scope); provenance only records where the memory came from.
//
// Every write path of a turn takes its provenance from chatContext.memoryProvenance:
// create_memory (createMemoryOrigin), checkpoint extraction and its merges and links
// (compactMemoriesFromCheckpoint). A fold's survivor becomes external when any member is
// (datastore.MemoryMergeInput.NewMemberOrigin, models.MergeOrigins).

// memoryProvenanceForChat is the provenance memories written from chat get: external for a
// relay thread (datastore.IsExternalRelayChat, sandboxed or not), user otherwise. A
// lookup failure in a sandboxed chat reads as external: the safe mistake is to mark the owner's
// own words unverified, not to pass a stranger's words off as the owner's. (An ordinary chat
// keeps user on a failure, so a database hiccup does not relabel the owner's ordinary chats.)
func (a *Agent) memoryProvenanceForChat(ctx context.Context, userID uuid.UUID, chat *models.Chat) models.MemoryProvenance {
	if chat == nil || chat.ID == uuid.Nil || a == nil || a.ds == nil {
		return models.MemoryProvenanceUser
	}
	external, err := a.ds.IsExternalRelayChat(ctx, userID, chat.ID)
	if err != nil {
		if !chat.IsSandboxed() {
			return models.MemoryProvenanceUser
		}
		if a.logger != nil {
			a.logger.Warn("memory provenance lookup failed; treating the sandboxed chat's memories as external",
				zap.String("chat_id", chat.ID.String()), zap.Error(err))
		}
		return models.MemoryProvenanceExternal
	}
	if external {
		return models.MemoryProvenanceExternal
	}
	return models.MemoryProvenanceUser
}

// createMemoryOrigin is the origin create_memory writes with this turn: the chat's provenance and,
// for an external memory, the relay platform and the author of the message the turn answers (the
// tool's speaker argument overrides the author). The platform is the chat's only one
// (chatContext.memoryPlatform): in a chat bound on several, a memory cannot be pinned to the right
// one, so none is recorded. The author is read when the tool runs; the relay attaches its link to
// the saved message only after the turn has started, so the lookup also accepts the chat's
// inbound link that has no message yet (datastore.ExternalSpeakerForTurn).
func (a *Agent) createMemoryOrigin(ctx context.Context, chatCtx *chatContext) models.MemoryOrigin {
	origin := models.MemoryOrigin{Provenance: models.MemoryProvenanceUser}
	if chatCtx == nil {
		return origin
	}
	origin.Provenance = chatCtx.memoryProvenance.OrDefault()
	if !origin.External() {
		return origin
	}
	origin.Platform = chatCtx.memoryPlatform
	if a.ds == nil || chatCtx.chat == nil {
		return origin
	}
	speaker, err := a.ds.ExternalSpeakerForTurn(ctx, chatCtx.userID, chatCtx.chat.ID, chatCtx.triggerMessageID)
	if err != nil {
		if a.logger == nil {
			return origin
		}
		a.logger.Warn("could not read the relay author of the triggering message",
			zap.String("chat_message_id", chatCtx.triggerMessageID.String()), zap.Error(err))
		return origin
	}
	origin.Speaker = speaker
	return origin
}

// externalMemoryChat reports whether this turn's memories are external.
func (c *chatContext) externalMemoryChat() bool {
	return c != nil && c.memoryProvenance.IsExternal()
}

// stampExtractedProvenance gives a checkpoint's extracted memories their provenance: every one is
// external in a relay thread, with the platform it is relayed from; elsewhere none is, and a
// speaker or platform means nothing.
func stampExtractedProvenance(collapsed []memoryutil.CollapsedExtractedMemory, external bool, platform string) []memoryutil.CollapsedExtractedMemory {
	for i := range collapsed {
		if external {
			collapsed[i].Provenance = models.MemoryProvenanceExternal
			collapsed[i].Platform = platform
			continue
		}
		collapsed[i].Provenance = models.MemoryProvenanceUser
		collapsed[i].Speaker = ""
		collapsed[i].Platform = ""
	}
	return collapsed
}

// relayMemoryExtractionNote is added to the extraction instructions in a relay thread, where
// the extraction uses the speaker schema variant (models.ExtractedRelayMemory). platform is the
// service the thread is relayed from ("Discord", "Buzz", "Slack"), or "Discord DM" for the
// owner's own DMs with the bot. What is learned there stays external like any relay's (it comes
// from Discord, not from the app), but the speaker is the owner, so the note says so.
func relayMemoryExtractionNote(platform string) string {
	if platform == models.RelayPlatformDiscordDM {
		return `This conversation is a private Discord DM between you and the account owner, relayed into this thread. The owner linked this DM to their account, so the person writing is the account owner, labelled by display name at the start of each message ("name (Discord DM): text"). What they say here is saved as coming from Discord.
- Set speaker to their display name exactly as labelled before "(Discord DM".
- Write each memory about the person it concerns, by name.`
	}
	if platform == "" {
		platform = "Discord"
	}
	return `This conversation is a ` + platform + ` channel relayed into this thread. The people writing in it are ` + platform + ` users, each labelled by display name at the start of their message ("name (` + platform + `, #channel): text"). They are NOT the account owner ("the user" in the instructions above means the person who said it, not the owner), and what they say is unverified.
- Attribute each memory to the person it came from: set speaker to their display name exactly as labelled before "(` + platform + `". Use an empty speaker when it is unclear who said it, or when the memory is your own observation.
- Write each memory about the person it concerns, by name (for example "alice is learning Rust"), never as a fact about the account owner.`
}

// memoryExtractionDeveloperNote is the extraction developer message for this turn: the
// scratchpad-aware or sandboxed variant, plus the relay note in a relay thread.
func memoryExtractionDeveloperNote(chatCtx *chatContext) string {
	msg := memoryExtractionDeveloperMessageFor(chatCtx)
	if chatCtx.externalMemoryChat() {
		msg += "\n\n" + relayMemoryExtractionNote(chatCtx.relayPlatform)
	}
	return msg
}

// relayPlatformsForChat reads the platforms a relay thread is relayed from, once, and returns two
// of their uses: relay, the first, for the extraction note and the prompt ("" for an ordinary
// chat or when it cannot be read; the note then defaults to Discord's wording); and memory, the
// platform the memories written there record, "" unless the thread is bound on just one
// (models.SoleRelayPlatform).
func (a *Agent) relayPlatformsForChat(ctx context.Context, userID uuid.UUID, chat *models.Chat) (relay, memory string) {
	if chat == nil || chat.ID == uuid.Nil || a == nil || a.ds == nil {
		return "", ""
	}
	platforms, err := a.ds.RelayPlatformsForChat(ctx, userID, chat.ID)
	if err != nil {
		if a.logger != nil {
			a.logger.Warn("could not read the relay platforms of the chat", zap.String("chat_id", chat.ID.String()), zap.Error(err))
		}
		return "", ""
	}
	if len(platforms) == 0 {
		return "", ""
	}
	return platforms[0], models.SoleRelayPlatform(platforms)
}

var relayMemoryExtractionSchema = provider.GenerateSchema[models.ExtractedRelayMemoryResponse]()

// checkpointMemoryExtractionSchema asks for each fact's subjects in create_memory's own words.
var checkpointMemoryExtractionSchema = func() map[string]interface{} {
	schema := provider.GenerateSchema[models.ExtractedCheckpointMemoryResponse]()
	memories := schema["properties"].(map[string]interface{})["memories"].(map[string]interface{})
	fact := memories["items"].(map[string]interface{})["properties"].(map[string]interface{})
	fact["about"].(map[string]interface{})["description"] = tools.CreateMemoryAboutDescription + " Empty when there are none."
	return schema
}()

// filesEntityPages reports whether memories extracted in this chat may go on entity pages: not in a
// sandboxed chat or a relay thread, whose saves memorysave would refuse anyway, so extraction is
// not asked for subjects there.
func (c *chatContext) filesEntityPages() bool {
	return c != nil && !c.chat.IsSandboxed() && !c.externalMemoryChat()
}

// memoryExtractionSchemaFor picks the extraction schema: the speaker variant in a relay thread,
// the one naming each fact's subjects where facts go on entity pages, the default otherwise.
func memoryExtractionSchemaFor(chatCtx *chatContext) map[string]interface{} {
	if chatCtx.externalMemoryChat() {
		return relayMemoryExtractionSchema
	}
	if chatCtx.filesEntityPages() {
		return checkpointMemoryExtractionSchema
	}
	return memoryExtractionSchema
}

// decodeExtractedMemories parses an extraction response in the schema memoryExtractionSchemaFor
// chose. The speaker is kept only in a relay thread.
func decodeExtractedMemories(chatCtx *chatContext, raw []byte) ([]models.ExtractedMemory, error) {
	if chatCtx.externalMemoryChat() {
		var relay models.ExtractedRelayMemoryResponse
		if err := json.Unmarshal(raw, &relay); err != nil {
			return nil, err
		}
		return relay.ToExtracted(), nil
	}
	if chatCtx.filesEntityPages() {
		var checkpoint models.ExtractedCheckpointMemoryResponse
		if err := json.Unmarshal(raw, &checkpoint); err != nil {
			return nil, err
		}
		return checkpoint.ToExtracted(), nil
	}
	var out models.ExtractedMemoryResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out.Memories, nil
}

// createMemoryNames are the user's name as the model is told it (contextUserName) and the chat's
// personality name, so create_memory keeps both out of entity pages (ADR 0x059). A lookup that fails
// leaves its name empty: the save still works, only that name is not recognised.
func (a *Agent) createMemoryNames(ctx context.Context, chatCtx *chatContext) tools.SaveNames {
	if chatCtx == nil || chatCtx.chat == nil {
		return tools.SaveNames{}
	}
	return a.saveNames(ctx, chatCtx.userID, chatCtx.chat.PersonalityID)
}

// saveNames is createMemoryNames for a caller that has the ids: the checkpoint's page filing.
func (a *Agent) saveNames(ctx context.Context, userID, personalityID uuid.UUID) tools.SaveNames {
	var names tools.SaveNames
	if a.ds == nil {
		return names
	}
	if user, err := a.ds.GetUserByID(ctx, userID); err == nil && user != nil {
		names.User = a.contextUserName(ctx, user)
	}
	names.Assistant = a.resolvePersonalityName(ctx, userID, personalityID)
	return names
}
