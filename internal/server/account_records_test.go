package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/agentjob"
	"github.com/theimaginaryfoundation/what-iff/ent/buzzagent"
	"github.com/theimaginaryfoundation/what-iff/ent/buzzpendingpost"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/checkpointsnapshot"
	"github.com/theimaginaryfoundation/what-iff/ent/discordbot"
	"github.com/theimaginaryfoundation/what-iff/ent/discordpendingpost"
	"github.com/theimaginaryfoundation/what-iff/ent/fileattachment"
	"github.com/theimaginaryfoundation/what-iff/ent/job"
	"github.com/theimaginaryfoundation/what-iff/ent/memory"
	"github.com/theimaginaryfoundation/what-iff/ent/memorymergeevent"
	"github.com/theimaginaryfoundation/what-iff/ent/personalitypromptchange"
	"github.com/theimaginaryfoundation/what-iff/ent/slackapp"
	"github.com/theimaginaryfoundation/what-iff/ent/slackpendingpost"
	"github.com/theimaginaryfoundation/what-iff/ent/speechtrack"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// account is a user with one record of every kind a route takes an id for.
type account struct {
	userID       uuid.UUID
	token        string
	webhookToken string
	secret       string            // text every record holds, so a response that shows one can be spotted
	ids          map[string]string // by kind, see recordAt
}

// newAccount creates an account whose records all hold name. The chat connections are switched off,
// so no gateway tries to reach the other service.
func newAccount(t *testing.T, s *Server, c *ent.Client, name string) account {
	t.Helper()
	ctx := t.Context()
	secret := "text-of-" + name
	u := c.User.Create().SetUsername(name).SetEmail(name + "@example.com").SetPasswordHash("x").SaveX(ctx)
	a := account{userID: u.ID, token: accessToken(t, u.ID), secret: secret, ids: map[string]string{}}
	add := func(kind string, id uuid.UUID) uuid.UUID {
		a.ids[kind] = id.String()
		return id
	}

	p := c.Personality.Create().SetName(secret).SetSystemPrompt(secret).SetUser(u).SaveX(ctx)
	add("personality", p.ID)
	add("prompt change", c.PersonalityPromptChange.Create().SetUserID(u.ID).SetPersonalityID(p.ID).
		SetOldPrompt(secret).SetNewPrompt(secret+" again").SetAction(personalitypromptchange.ActionEdit).SaveX(ctx).ID)
	draft := c.PersonalityGenFlow.Create().SetUser(u).SetImageStyle("").SetGeneratedPrompt(secret).
		SetGeneratedAboutMe(secret).SetAnswers(map[string]string{}).SaveX(ctx)
	add("personality draft", draft.ID)
	ritual := c.Ritual.Create().SetName(secret).SetDescription(secret).SetContent(secret).SetSlug(name).SetHotkeys("").
		SetOwner(u).SaveX(ctx)
	add("ritual", ritual.ID)
	add("mood", c.Mood.Create().SetName(secret).SetDescription(secret).SetPromptSnippet(secret).SetOwner(u).
		AddPersonalities(p).SaveX(ctx).ID)
	defaultModel := c.Model.Create().SetName(name).SetDisplayName(name).SetDescription("").SetToolSupport(true).SaveX(ctx)
	add("model", defaultModel.ID)
	c.UserPreference.Create().SetUser(u).SetModel(defaultModel).SaveX(ctx)

	// An address nothing outside this computer answers on, and which connectors refuse to call.
	const deadAddress = "https://127.0.0.1:1"
	connector := c.MCPServer.Create().SetOwner(u).SetName(secret).SetServerURL(deadAddress).SetDescription(secret).SaveX(ctx)
	add("connector", connector.ID)

	folder := c.ChatGroup.Create().SetUserID(u.ID).SetName(secret).SaveX(ctx)
	add("folder", folder.ID)
	ch := c.Chat.Create().SetName(secret).SetOwner(u).SetPersonality(p).SetGroup(folder).SaveX(ctx)
	add("chat", ch.ID)
	msg := c.ChatMessage.Create().SetChat(ch).SetMessage(secret).SetOrigin(chatmessage.OriginAssistant).
		SetSentAt(time.Now()).SetBookmarked(true).SaveX(ctx)
	add("message", msg.ID)
	add("tool call", c.ToolCall.Create().SetToolName("search").SetToolOutput(secret).SetChatMessage(msg).
		SetApp(&modeltypes.ToolCallApp{ServerID: connector.ID, ResourceURI: "ui://view", ToolName: "search"}).SaveX(ctx).ID)
	add("background notice", c.BackgroundNotice.Create().SetOwner(u).SetChat(ch).SetStep("memory").SetCode(secret).
		SetProvider("openai").SetModel(secret).SaveX(ctx).ID)
	add("prompt", c.AgentPrompt.Create().SetUserID(u.ID).SetChatID(ch.ID).SetSource("tool").SetJobID(uuid.New()).
		SetPayload(modeltypes.AgentPromptPayload{Kind: modeltypes.AgentPromptKindApproval, Title: secret}).
		SetExpiresAt(time.Now().Add(time.Hour)).SaveX(ctx).ID)
	c.ChatSkillState.Create().SetChatID(ch.ID).SetRitualID(ritual.ID).SaveX(ctx)

	// newFile is a file of the account's whose content, in the file store, is secret.
	newFile := func(ext, fileType string) *ent.FileAttachmentCreate {
		key := "users/" + u.ID.String() + "/" + secret + ext
		require.NoError(t, s.chatAgent.FileStore().UploadFile(ctx, key, []byte(secret), fileType))
		return c.FileAttachment.Create().SetOwner(u).SetName(secret + ext).SetFileType(fileType).SetS3Key(key)
	}
	file := newFile(".txt", "text/plain").SetChatMessage(msg).SaveX(ctx)
	add("file", file.ID)
	add("ritual file", newFile(".md", "text/markdown").SetSkill(ritual).SetOrigin(fileattachment.OriginSkill).
		SetFolder("skills/"+name).SaveX(ctx).ID)
	add("image", newFile(".png", "image/png").SaveX(ctx).ID)
	c.FileEditGrant.Create().SetFileAttachment(file).SetChat(ch).SetPersonalityID(p.ID).SaveX(ctx)
	c.FileCommentSet.Create().SetFileAttachment(file).SetBaselineText(secret).SaveX(ctx)

	mem := c.Memory.Create().SetOwner(u).SetContent(secret).SetScope(memory.ScopeUser).SetType(memory.TypeContext).
		SetChat(ch).SetPinnedPersonality(p).SaveX(ctx)
	add("memory", mem.ID)
	add("entity", c.AgentEntity.Create().SetOwner(u).SetKey(name).SetTitle(secret).SetBody(secret).SaveX(ctx).ID)
	add("archived entity", c.AgentEntity.Create().SetOwner(u).SetKey(name+"-old").SetTitle(secret).SetBody(secret).
		SetArchivedAt(time.Now()).SaveX(ctx).ID)
	add("snapshot", c.CheckpointSnapshot.Create().SetUserID(u.ID).SetKind(checkpointsnapshot.KindSummary).SetChatID(ch.ID).
		SetContent(secret).SetContentHash(name).SaveX(ctx).ID)
	add("compaction event", c.CompactionEvent.Create().SetUserID(u.ID).SetChatID(ch.ID).SetReason(secret).SaveX(ctx).ID)
	add("merge event", c.MemoryMergeEvent.Create().SetUserID(u.ID).SetSurvivorMemoryID(mem.ID).
		SetMergeType(memorymergeevent.MergeTypeCreate).SetContent(secret).SaveX(ctx).ID)

	newJob := func(jobType string, reference uuid.UUID, status job.Status) *ent.JobCreate {
		return c.Job.Create().SetOwner(u).SetJobType(jobType).SetReference(reference.String()).SetStatus(status)
	}
	add("export", newJob(models.JobTypeAccountExport, u.ID, job.StatusComplete).SaveX(ctx).ID)
	add("files export", newJob(models.JobTypeAccountFilesExport, u.ID, job.StatusComplete).SaveX(ctx).ID)
	add("import", newJob(models.JobTypeAccountImport, u.ID, job.StatusComplete).SaveX(ctx).ID)
	// Running, so the routes that look for the active job of a chat or a draft find one.
	add("job", newJob(agent.JobTypeChatMessage, msg.ID, job.StatusProcessing).SaveX(ctx).ID)
	newJob(agent.JobTypePersonalityGeneration, draft.ID, job.StatusProcessing).SaveX(ctx)
	newJob(models.JobTypeExpressionGrid, p.ID, job.StatusProcessing).
		SetProgress(`{"mode":"candidates","origin":"agent","chat_id":"` + ch.ID.String() + `"}`).SaveX(ctx)
	add("scheduled job", c.AgentJob.Create().SetOwner(u).SetTitle(secret).SetPrompt(secret).SetScheduleInput("0 9 * * *").
		SetTimezone("UTC").SetScheduleType(agentjob.ScheduleTypeCron).SetSchedule("0 9 * * *").SetStatus(agentjob.StatusPaused).SaveX(ctx).ID)

	track := c.SpeechTrack.Create().SetOwner(u).SetChatID(ch.ID).SetMessageID(msg.ID).SetModelID(uuid.New()).SetVoice("alloy").
		SetVoiceKey(name).SetStatus(speechtrack.StatusComplete).SetAutoplay(speechtrack.AutoplayPending).SetLastPlayedAt(time.Now()).SaveX(ctx)
	add("speech track", track.ID)
	require.NoError(t, s.chatAgent.FileStore().UploadFile(ctx, name, []byte(secret), "audio/mpeg"))
	c.SpeechSegment.Create().SetTrack(track).SetSeq(0).SetText(secret).SetFileKey(name).SetFormat("mp3").SetSizeBytes(1).SaveX(ctx)

	add("provider connection", c.ProviderConnection.Create().SetOwner(u).SetPreset("custom").SetFlavor("openai").
		SetName(secret).SetBaseURL(deadAddress).SaveX(ctx).ID)

	bot := c.DiscordBot.Create().SetOwner(u).SetPersonalityID(p.ID).SetApplicationID(name).SetBotUserID(name).
		SetBotUsername(secret).SetToken("x").SetStatus(discordbot.StatusDisabled).SaveX(ctx)
	add("discord bot", bot.ID)
	discordBinding := c.DiscordBinding.Create().SetBot(bot).SetChatID(ch.ID).SetGuildID("1").SetChannelID(name).
		SetChannelName(secret).SaveX(ctx)
	add("discord binding", discordBinding.ID)
	c.DiscordPendingPost.Create().SetBinding(discordBinding).SetChatID(ch.ID).SetSource(discordpendingpost.SourceComposer).SaveX(ctx)

	app := c.SlackApp.Create().SetOwner(u).SetPersonalityID(p.ID).SetTeamID(name).SetTeamName(secret).SetAppID(name).
		SetBotUserID(name).SetBotToken("x").SetAppToken("x").SetStatus(slackapp.StatusDisabled).SaveX(ctx)
	add("slack app", app.ID)
	slackBinding := c.SlackBinding.Create().SetApp(app).SetChatID(ch.ID).SetChannelID(name).SetChannelName(secret).SaveX(ctx)
	add("slack binding", slackBinding.ID)
	c.SlackPendingPost.Create().SetBinding(slackBinding).SetChatID(ch.ID).SetSource(slackpendingpost.SourceComposer).SaveX(ctx)

	buzz := c.BuzzAgent.Create().SetOwner(u).SetPersonalityID(p.ID).SetPubkey(name).SetSecretKey("x").
		SetStatus(buzzagent.StatusDisabled).SaveX(ctx)
	add("buzz agent", buzz.ID)
	community := c.BuzzCommunity.Create().SetAgent(buzz).SetRelayURL("wss://127.0.0.1:1").SetName(secret).SaveX(ctx)
	add("buzz community", community.ID)
	buzzBinding := c.BuzzBinding.Create().SetCommunity(community).SetChatID(ch.ID).SetChannelID(name).SetChannelName(secret).SaveX(ctx)
	add("buzz binding", buzzBinding.ID)
	c.BuzzPendingPost.Create().SetBinding(buzzBinding).SetChatID(ch.ID).SetSource(buzzpendingpost.SourceComposer).SaveX(ctx)

	// Only the API can make a webhook token: the database keeps its hash.
	rec := call(t, s, a.token, http.MethodPost, "/webhook-tokens", `{"name":"`+secret+`","scopes":["messages:write","chat:read"]}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var created struct {
		Token    struct{ ID uuid.UUID }
		APIToken string `json:"api_token"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	a.webhookToken = created.APIToken
	add("webhook token", created.Token.ID)
	return a
}

// fill replaces each <kind> in text with the id of the account's record of that kind.
func (a account) fill(text string) string {
	for kind, id := range a.ids {
		text = strings.ReplaceAll(text, "<"+kind+">", id)
	}
	return text
}
