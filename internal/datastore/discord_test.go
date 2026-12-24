package datastore

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// createDiscordTestTables creates the four Discord tables, matching the
// generated ent schema (ent/schema/discord.go), with the cascades the
// relay relies on.
func createDiscordTestTables(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, ddl := range []string{
		`CREATE TABLE discord_bots (
			id uuid PRIMARY KEY,
			created_at datetime NOT NULL,
			updated_at datetime NOT NULL,
			personality_id uuid NOT NULL UNIQUE,
			application_id text NOT NULL,
			bot_user_id text NOT NULL UNIQUE,
			bot_username text NOT NULL DEFAULT '',
			token text NOT NULL,
			message_content bool NOT NULL DEFAULT false,
			status text NOT NULL DEFAULT 'active',
			last_error text,
			dm_link_code_hash text,
			dm_link_expires_at datetime,
			user_discord_bots uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE
		)`,
		`CREATE TABLE discord_bindings (
			id uuid PRIMARY KEY,
			created_at datetime NOT NULL,
			updated_at datetime NOT NULL,
			chat_id uuid NOT NULL,
			kind text NOT NULL DEFAULT 'channel',
			guild_id text NOT NULL DEFAULT '',
			channel_id text NOT NULL,
			guild_name text NOT NULL DEFAULT '',
			channel_name text NOT NULL DEFAULT '',
			inbound_enabled bool NOT NULL DEFAULT true,
			allow_user_ids json NOT NULL,
			deny_user_ids json NOT NULL,
			answer_agents bool NOT NULL DEFAULT false,
			answer_name bool NOT NULL DEFAULT false,
			listen bool NOT NULL DEFAULT false,
			listen_daily_checks integer NOT NULL DEFAULT 100,
			listen_checks integer NOT NULL DEFAULT 0,
			listen_checks_day text NOT NULL DEFAULT '',
			allow_unrestricted bool NOT NULL DEFAULT false,
			post_without_asking bool NOT NULL DEFAULT false,
			status text NOT NULL DEFAULT 'active',
			last_error text,
			last_activity_at datetime,
			discord_bot_bindings uuid NOT NULL REFERENCES discord_bots(id) ON DELETE CASCADE,
			UNIQUE (channel_id, discord_bot_bindings)
		)`,
		`CREATE UNIQUE INDEX discordbinding_kind_discord_bot_bindings ON discord_bindings (kind, discord_bot_bindings) WHERE kind = 'dm'`,
		`CREATE TABLE discord_message_links (
			id uuid PRIMARY KEY,
			created_at datetime NOT NULL,
			updated_at datetime NOT NULL,
			direction text NOT NULL,
			chat_message_id uuid,
			discord_message_id text,
			discord_channel_id text NOT NULL DEFAULT '',
			posted_message_ids json NOT NULL,
			author_id text NOT NULL DEFAULT '',
			author_name text NOT NULL DEFAULT '',
			reply_to_link_id uuid,
			status text NOT NULL DEFAULT 'received',
			error text,
			attempts integer NOT NULL DEFAULT 0,
			agent_depth integer NOT NULL DEFAULT 0,
			discord_binding_links uuid NOT NULL REFERENCES discord_bindings(id) ON DELETE CASCADE,
			UNIQUE (discord_message_id, discord_binding_links)
		)`,
		`CREATE TABLE discord_pending_posts (
			id uuid PRIMARY KEY,
			created_at datetime NOT NULL,
			updated_at datetime NOT NULL,
			chat_id uuid NOT NULL,
			source text NOT NULL,
			expires_at datetime NOT NULL,
			discord_binding_pending_posts uuid NOT NULL REFERENCES discord_bindings(id) ON DELETE CASCADE
		)`,
	} {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	// The relay provenance lookups (IsExternalRelayChat) read Buzz and Slack bindings too.
	createBuzzTestTables(t, db)
	createSlackTestTables(t, db)
}

type discordFixture struct {
	ds      *Datastore
	owner   uuid.UUID
	other   uuid.UUID
	persona uuid.UUID
	chat    uuid.UUID
}

func newDiscordFixture(t *testing.T) *discordFixture {
	t.Helper()
	ds, cleanup := newTestDatastore(t, createMemoryImportTestSchema, alterChatsTableForAgentJobTests)
	t.Cleanup(cleanup)
	f := &discordFixture{ds: ds, owner: uuid.New(), other: uuid.New(), persona: uuid.New(), chat: uuid.New()}
	createTestUser(t, ds, f.owner)
	createTestUser(t, ds, f.other)
	createTestPersonality(t, ds, f.persona, f.owner)
	createTestChat(t, ds, f.chat, f.owner)
	return f
}

func (f *discordFixture) bot(t *testing.T) *models.DiscordBot {
	t.Helper()
	bot, err := f.ds.CreateDiscordBot(context.Background(), f.owner, models.DiscordBotCreate{
		PersonalityID: f.persona, ApplicationID: "app", BotUserID: "111", BotUsername: "vix", Token: "secret-token",
	})
	require.NoError(t, err)
	return bot
}

func (f *discordFixture) binding(t *testing.T, botID uuid.UUID, channel string) *models.DiscordBinding {
	t.Helper()
	b, err := f.ds.CreateDiscordBinding(context.Background(), f.owner, botID, models.DiscordBindingCreate{
		ChatID: f.chat, GuildID: "g", ChannelID: channel, ChannelName: "general", InboundEnabled: true,
	})
	require.NoError(t, err)
	return b
}

func TestDiscordBotTokensAreEncryptedAndOwnerScoped(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	bot := f.bot(t)

	raw, err := f.ds.dbClient.DiscordBot.Get(ctx, bot.ID)
	require.NoError(t, err)
	assert.NotEqual(t, "secret-token", raw.Token, "stored encrypted")

	creds, err := f.ds.GetDiscordBotCredentials(ctx, f.owner, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "secret-token", creds.Token)
	assert.Equal(t, f.owner, creds.OwnerID)

	_, err = f.ds.GetDiscordBotCredentials(ctx, f.other, bot.ID)
	assert.ErrorIs(t, err, ErrDiscordBotNotFound)
	assert.ErrorIs(t, f.ds.DeleteDiscordBot(ctx, f.other, bot.ID), ErrDiscordBotNotFound)

	bots, err := f.ds.ListDiscordBots(ctx, f.other)
	require.NoError(t, err)
	assert.Empty(t, bots)
}

func TestDiscordBotIsUniquePerPersonaAndPerBotUser(t *testing.T) {
	f := newDiscordFixture(t)
	f.bot(t)
	_, err := f.ds.CreateDiscordBot(context.Background(), f.owner, models.DiscordBotCreate{
		PersonalityID: f.persona, ApplicationID: "app2", BotUserID: "222", Token: "t",
	})
	assert.ErrorIs(t, err, ErrDiscordBotExists)

	// Another user's persona cannot be used.
	_, err = f.ds.CreateDiscordBot(context.Background(), f.other, models.DiscordBotCreate{
		PersonalityID: f.persona, ApplicationID: "app3", BotUserID: "333", Token: "t",
	})
	assert.Error(t, err)
}

func TestActiveBotCredentialsCoverOnlyActiveBots(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	bot := f.bot(t)

	list, err := f.ds.ListActiveDiscordBotCredentials(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "secret-token", list[0].Token)

	require.NoError(t, f.ds.SetDiscordBotStatus(ctx, bot.ID, models.DiscordBotInvalidToken, "bad"))
	list, err = f.ds.ListActiveDiscordBotCredentials(ctx)
	require.NoError(t, err)
	assert.Empty(t, list)
}

func TestAnsweringToItsNameIsOffUntilSwitchedOn(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	bot := f.bot(t)
	b := f.binding(t, bot.ID, "c1")
	assert.False(t, b.AnswerName, "off by default")

	on := true
	updated, err := f.ds.UpdateDiscordBinding(ctx, f.owner, b.ID, models.DiscordBindingPatch{AnswerName: &on})
	require.NoError(t, err)
	assert.True(t, updated.AnswerName)
	target, err := f.ds.FindDiscordBindingTarget(ctx, bot.ID, "c1")
	require.NoError(t, err)
	assert.True(t, target.Binding.AnswerName, "the relay sees it")

	created, err := f.ds.CreateDiscordBinding(ctx, f.owner, bot.ID, models.DiscordBindingCreate{ChatID: f.chat, GuildID: "g", ChannelID: "c2", AnswerName: true})
	require.NoError(t, err)
	assert.True(t, created.AnswerName)
	names, err := f.ds.DiscordBotNames(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"personality-" + f.persona.String(), "vix"}, names, "the persona's name and the stored username, for the name trigger")
	_, err = f.ds.DiscordBotNames(ctx, uuid.New())
	assert.ErrorIs(t, err, ErrDiscordBotNotFound)
}

func TestListeningIsOffByDefaultAndItsChecksStopAtTheDailyCap(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	bot := f.bot(t)
	b := f.binding(t, bot.ID, "c1")
	assert.False(t, b.Listen, "off by default")
	assert.Equal(t, models.DefaultDiscordListenDailyChecks, b.ListenDailyChecks)

	on, two := true, 2
	b, err := f.ds.UpdateDiscordBinding(ctx, f.owner, b.ID, models.DiscordBindingPatch{Listen: &on, ListenDailyChecks: &two})
	require.NoError(t, err)
	assert.True(t, b.Listen)
	assert.Equal(t, 2, b.ListenDailyChecks)

	for i, want := range []bool{true, true, false} {
		ok, err := f.ds.UseDiscordListenCheck(ctx, b.ID, "2026-12-17")
		require.NoError(t, err)
		assert.Equal(t, want, ok, "check %d of a cap of 2", i+1)
	}
	ok, err := f.ds.UseDiscordListenCheck(ctx, b.ID, "2026-12-18")
	require.NoError(t, err)
	assert.True(t, ok, "a new day starts the count again")

	channels, err := f.ds.DiscordListeningChannels(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"c1"}, channels)
	off := false
	_, err = f.ds.UpdateDiscordBinding(ctx, f.owner, b.ID, models.DiscordBindingPatch{InboundEnabled: &off})
	require.NoError(t, err)
	channels, err = f.ds.DiscordListeningChannels(ctx, bot.ID)
	require.NoError(t, err)
	assert.Empty(t, channels, "a channel with inbound messages off does not listen")

	created, err := f.ds.CreateDiscordBinding(ctx, f.owner, bot.ID, models.DiscordBindingCreate{ChatID: f.chat, GuildID: "g", ChannelID: "c2", Listen: true, ListenDailyChecks: 7})
	require.NoError(t, err)
	assert.True(t, created.Listen)
	assert.Equal(t, 7, created.ListenDailyChecks)
}

func TestDiscordDMLinkCodeWorksOnceAndOnlyBeforeItExpires(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	bot := f.bot(t)

	_, _, err := f.ds.StartDiscordDMLink(ctx, f.other, bot.ID)
	assert.ErrorIs(t, err, ErrDiscordBotNotFound, "only the owner can start a link")

	code, expiresAt, err := f.ds.StartDiscordDMLink(ctx, f.owner, bot.ID)
	require.NoError(t, err)
	assert.Len(t, code, SharePasscodeLength)
	assert.WithinDuration(t, time.Now().Add(DiscordDMLinkTTL), expiresAt, time.Minute)

	raw, err := f.ds.dbClient.DiscordBot.Get(ctx, bot.ID)
	require.NoError(t, err)
	require.NotNil(t, raw.DmLinkCodeHash)
	assert.NotEqual(t, code, *raw.DmLinkCodeHash, "only the hash is stored")
	got, err := f.ds.GetDiscordBot(ctx, f.owner, bot.ID)
	require.NoError(t, err)
	assert.NotNil(t, got.DMLinkExpiresAt, "a pending link shows")

	_, err = f.ds.RedeemDiscordDMLink(ctx, bot.ID, "wrong")
	assert.ErrorIs(t, err, ErrDiscordDMLinkInvalid)
	creds, err := f.ds.RedeemDiscordDMLink(ctx, bot.ID, " "+code+" ")
	require.NoError(t, err)
	assert.Equal(t, f.owner, creds.OwnerID)
	_, err = f.ds.RedeemDiscordDMLink(ctx, bot.ID, code)
	assert.ErrorIs(t, err, ErrDiscordDMLinkInvalid, "a code works once")
	got, err = f.ds.GetDiscordBot(ctx, f.owner, bot.ID)
	require.NoError(t, err)
	assert.Nil(t, got.DMLinkExpiresAt)

	code, _, err = f.ds.StartDiscordDMLink(ctx, f.owner, bot.ID)
	require.NoError(t, err)
	require.NoError(t, f.ds.dbClient.DiscordBot.UpdateOneID(bot.ID).SetDmLinkExpiresAt(time.Now().Add(-time.Second)).Exec(ctx))
	_, err = f.ds.RedeemDiscordDMLink(ctx, bot.ID, code)
	assert.ErrorIs(t, err, ErrDiscordDMLinkInvalid, "an expired code does not work")

	first, _, err := f.ds.StartDiscordDMLink(ctx, f.owner, bot.ID)
	require.NoError(t, err)
	second, _, err := f.ds.StartDiscordDMLink(ctx, f.owner, bot.ID)
	require.NoError(t, err)
	_, err = f.ds.RedeemDiscordDMLink(ctx, bot.ID, first)
	assert.ErrorIs(t, err, ErrDiscordDMLinkInvalid, "a new code replaces the earlier one")

	otherPersona := uuid.New()
	createTestPersonality(t, f.ds, otherPersona, f.owner)
	otherBot, err := f.ds.CreateDiscordBot(ctx, f.owner, models.DiscordBotCreate{PersonalityID: otherPersona, ApplicationID: "app2", BotUserID: "222", Token: "t"})
	require.NoError(t, err)
	_, err = f.ds.RedeemDiscordDMLink(ctx, otherBot.ID, second)
	assert.ErrorIs(t, err, ErrDiscordDMLinkInvalid, "a code works only for its own bot")
	_, err = f.ds.RedeemDiscordDMLink(ctx, bot.ID, second)
	assert.NoError(t, err)
}

func TestDiscordDMBindingHasNoGuildAndIsOnePerBot(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	bot := f.bot(t)

	dm, err := f.ds.CreateDiscordBinding(ctx, f.owner, bot.ID, models.DiscordBindingCreate{
		ChatID: f.chat, Kind: models.DiscordBindingDM, ChannelID: "dm1", AllowUserIDs: []string{"42"}, InboundEnabled: true,
	})
	require.NoError(t, err)
	assert.Equal(t, models.DiscordBindingDM, dm.Kind)
	assert.Empty(t, dm.GuildID)

	// Every other binding below gets a thread of its own: the DM thread is never shared.
	channelChat := uuid.New()
	createTestChat(t, f.ds, channelChat, f.owner)
	_, err = f.ds.CreateDiscordBinding(ctx, f.owner, bot.ID, models.DiscordBindingCreate{ChatID: channelChat, Kind: models.DiscordBindingDM, ChannelID: "dm2"})
	assert.ErrorIs(t, err, ErrDiscordBindingExists, "one DM binding per bot")
	_, _, err = f.ds.StartDiscordDMLink(ctx, f.owner, bot.ID)
	assert.ErrorIs(t, err, ErrDiscordDMAlreadyLinked, "no new code while the DMs are linked")

	_, err = f.ds.CreateDiscordBinding(ctx, f.owner, bot.ID, models.DiscordBindingCreate{ChatID: channelChat, ChannelID: "c1"})
	assert.ErrorIs(t, err, ErrDiscordBindingNeedsGuild)

	channel, err := f.ds.CreateDiscordBinding(ctx, f.owner, bot.ID, models.DiscordBindingCreate{ChatID: channelChat, GuildID: "g", ChannelID: "c1"})
	require.NoError(t, err)
	assert.Equal(t, models.DiscordBindingChannel, channel.Kind, "kind defaults to channel")

	target, err := f.ds.FindDiscordBindingTarget(ctx, bot.ID, "dm1")
	require.NoError(t, err)
	assert.Equal(t, models.DiscordBindingDM, target.Binding.Kind)
	assert.Equal(t, []string{"42"}, target.Binding.AllowUserIDs)
	platform, err := f.ds.RelayPlatformForChat(ctx, f.owner, f.chat)
	require.NoError(t, err)
	assert.Equal(t, "Discord DM", platform, "the DM thread's memory note speaks of the owner")
	platform, err = f.ds.RelayPlatformForChat(ctx, f.owner, channelChat)
	require.NoError(t, err)
	assert.Equal(t, "Discord", platform)
}

func TestADMThreadIsNeverSharedWithAChannel(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	bot := f.bot(t)
	_, err := f.ds.CreateDiscordBinding(ctx, f.owner, bot.ID, models.DiscordBindingCreate{ChatID: f.chat, Kind: models.DiscordBindingDM, ChannelID: "dm1"})
	require.NoError(t, err)

	_, err = f.ds.CreateDiscordBinding(ctx, f.owner, bot.ID, models.DiscordBindingCreate{ChatID: f.chat, GuildID: "g", ChannelID: "c1"})
	assert.ErrorIs(t, err, ErrDiscordDMThreadExclusive, "a channel cannot be connected to the DM thread")

	channelChat := uuid.New()
	createTestChat(t, f.ds, channelChat, f.owner)
	channel, err := f.ds.CreateDiscordBinding(ctx, f.owner, bot.ID, models.DiscordBindingCreate{ChatID: channelChat, GuildID: "g", ChannelID: "c1"})
	require.NoError(t, err)
	_, err = f.ds.UpdateDiscordBinding(ctx, f.owner, channel.ID, models.DiscordBindingPatch{ChatID: &f.chat})
	assert.ErrorIs(t, err, ErrDiscordDMThreadExclusive, "nor moved onto it")
	_, err = f.ds.UpdateDiscordBinding(ctx, f.owner, channel.ID, models.DiscordBindingPatch{ChatID: &channelChat})
	assert.NoError(t, err, "a binding does not count against itself")

	otherPersona := uuid.New()
	createTestPersonality(t, f.ds, otherPersona, f.owner)
	otherBot, err := f.ds.CreateDiscordBot(ctx, f.owner, models.DiscordBotCreate{PersonalityID: otherPersona, ApplicationID: "app2", BotUserID: "222", Token: "t"})
	require.NoError(t, err)
	_, err = f.ds.CreateDiscordBinding(ctx, f.owner, otherBot.ID, models.DiscordBindingCreate{ChatID: channelChat, Kind: models.DiscordBindingDM, ChannelID: "dm2"})
	assert.ErrorIs(t, err, ErrDiscordDMThreadExclusive, "a DM binding needs a thread of its own")
}

func TestLinkingDMsSavesTheBindingAndTheCodeMessageTogether(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	bot := f.bot(t)
	code := models.DiscordInbound{DiscordMessageID: "m1", DiscordChannelID: "dm1", AuthorID: "42", AuthorName: "sam"}

	dm, err := f.ds.LinkDiscordDM(ctx, f.owner, bot.ID, f.chat, code)
	require.NoError(t, err)
	assert.Equal(t, models.DiscordBindingDM, dm.Kind)
	assert.Equal(t, "dm1", dm.ChannelID)
	assert.Equal(t, []string{"42"}, dm.AllowUserIDs)

	code.BindingID = dm.ID
	_, created, err := f.ds.RecordInboundDiscordMessage(ctx, code)
	require.NoError(t, err)
	assert.False(t, created, "the code message was recorded with the link, so a redelivery is not new")

	other := uuid.New()
	createTestChat(t, f.ds, other, f.owner)
	_, err = f.ds.LinkDiscordDM(ctx, f.owner, bot.ID, other, models.DiscordInbound{DiscordMessageID: "m2", DiscordChannelID: "dm2", AuthorID: "43"})
	assert.ErrorIs(t, err, ErrDiscordBindingExists, "one DM link per bot")
	_, err = f.ds.LinkDiscordDM(ctx, f.other, bot.ID, other, code)
	assert.ErrorIs(t, err, ErrDiscordBotNotFound, "owner-scoped")
}

func TestDiscordBindingsResolveAndStayOwnerScoped(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	bot := f.bot(t)
	b := f.binding(t, bot.ID, "c1")

	_, err := f.ds.CreateDiscordBinding(ctx, f.owner, bot.ID, models.DiscordBindingCreate{ChatID: f.chat, GuildID: "g", ChannelID: "c1"})
	assert.ErrorIs(t, err, ErrDiscordBindingExists)

	otherChat := uuid.New()
	createTestChat(t, f.ds, otherChat, f.other)
	_, err = f.ds.CreateDiscordBinding(ctx, f.owner, bot.ID, models.DiscordBindingCreate{ChatID: otherChat, GuildID: "g", ChannelID: "c2"})
	assert.Error(t, err, "another account's chat cannot be bound")

	target, err := f.ds.FindDiscordBindingTarget(ctx, bot.ID, "c1")
	require.NoError(t, err)
	assert.Equal(t, b.ID, target.Binding.ID)
	assert.Equal(t, f.owner, target.Bot.OwnerID)
	assert.Equal(t, "secret-token", target.Bot.Token)
	_, err = f.ds.FindDiscordBindingTarget(ctx, bot.ID, "nope")
	assert.ErrorIs(t, err, ErrDiscordBindingNotFound)

	allow := []string{"1", "2"}
	updated, err := f.ds.UpdateDiscordBinding(ctx, f.owner, b.ID, models.DiscordBindingPatch{AllowUserIDs: &allow})
	require.NoError(t, err)
	assert.Equal(t, allow, updated.AllowUserIDs)
	assert.Equal(t, []string{}, updated.DenyUserIDs)
	_, err = f.ds.UpdateDiscordBinding(ctx, f.other, b.ID, models.DiscordBindingPatch{AllowUserIDs: &allow})
	assert.ErrorIs(t, err, ErrDiscordBindingNotFound)

	forChat, err := f.ds.ListDiscordBindingsForChat(ctx, f.owner, f.chat)
	require.NoError(t, err)
	assert.Len(t, forChat, 1)
	forPersona, err := f.ds.ListDiscordBindingsForPersonality(ctx, f.owner, f.persona)
	require.NoError(t, err)
	assert.Len(t, forPersona, 1)
}

func TestInboundMessagesAreRecordedOnceAndFoundByTheirSavedMessage(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	b := f.binding(t, f.bot(t).ID, "c1")

	in := models.DiscordInbound{BindingID: b.ID, DiscordMessageID: "m1", DiscordChannelID: "c1", AuthorID: "222", AuthorName: "alice"}
	link, created, err := f.ds.RecordInboundDiscordMessage(ctx, in)
	require.NoError(t, err)
	require.True(t, created)
	_, created, err = f.ds.RecordInboundDiscordMessage(ctx, in)
	require.NoError(t, err)
	assert.False(t, created, "a redelivered message is not recorded twice")

	msgID := uuid.New()
	require.NoError(t, f.ds.AttachDiscordLinkMessage(ctx, link.ID, msgID))
	found, err := f.ds.FindInboundDiscordLink(ctx, msgID)
	require.NoError(t, err)
	require.NotNil(t, found)
	assert.Equal(t, b.ID, found.BindingID)
	assert.Equal(t, "alice", found.AuthorName)

	none, err := f.ds.FindInboundDiscordLink(ctx, uuid.New())
	require.NoError(t, err)
	assert.Nil(t, none)
}

func TestOutboundLinksAreIdempotentPerReply(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	b := f.binding(t, f.bot(t).ID, "c1")
	reply := uuid.New()

	link, created, err := f.ds.StartOutboundDiscordLink(ctx, b.ID, reply, "c1", nil)
	require.NoError(t, err)
	require.True(t, created)
	require.NoError(t, f.ds.FinishOutboundDiscordLink(ctx, link.ID, []string{"d1", "d2"}, nil))

	again, created, err := f.ds.StartOutboundDiscordLink(ctx, b.ID, reply, "c1", nil)
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, models.DiscordLinkSent, again.Status)
	assert.Equal(t, []string{"d1", "d2"}, again.PostedMessageIDs)
	assert.Equal(t, 1, again.Attempts)

	links, err := f.ds.ListDiscordLinksForChat(ctx, f.owner, f.chat, 10)
	require.NoError(t, err)
	assert.Len(t, links, 1)
	links, err = f.ds.ListDiscordLinksForChat(ctx, f.other, f.chat, 10)
	require.NoError(t, err)
	assert.Empty(t, links)
}

// Two callers (two sends in one process, or two API instances) can both look before either has
// claimed the reply. The database lets one of them in.
func TestAnOutboundLinkIsClaimedOnce(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	bot := f.bot(t)
	b := f.binding(t, bot.ID, "c1")
	reply := uuid.New()

	// The other caller gets in after this one has looked and before it inserts.
	var other *models.DiscordMessageLink
	raced := false
	f.ds.dbClient.DiscordMessageLink.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if !raced {
				raced = true
				link, claimed, err := f.ds.StartOutboundDiscordLink(ctx, b.ID, reply, "c1", nil)
				require.NoError(t, err)
				require.True(t, claimed)
				other = link
			}
			return next.Mutate(ctx, m)
		})
	})
	link, claimed, err := f.ds.StartOutboundDiscordLink(ctx, b.ID, reply, "c1", nil)
	require.NoError(t, err)
	assert.False(t, claimed, "the other caller posts it")
	assert.Equal(t, other.ID, link.ID)

	_, claimed, err = f.ds.StartOutboundDiscordLink(ctx, f.binding(t, bot.ID, "c2").ID, reply, "c2", nil)
	require.NoError(t, err)
	assert.True(t, claimed, "another channel's post of the same reply is its own")
}

func TestLinksAreFoundByTheirDiscordMessage(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	bot := f.bot(t)
	b := f.binding(t, bot.ID, "c1")
	other := f.binding(t, bot.ID, "c2")

	_, _, err := f.ds.RecordInboundDiscordMessage(ctx, models.DiscordInbound{BindingID: b.ID, DiscordMessageID: "m1", DiscordChannelID: "c1", AuthorName: "alice"})
	require.NoError(t, err)
	reply, _, err := f.ds.StartOutboundDiscordLink(ctx, b.ID, uuid.New(), "c1", nil)
	require.NoError(t, err)
	require.NoError(t, f.ds.FinishOutboundDiscordLink(ctx, reply.ID, []string{"d1", "d2"}, nil))

	in, err := f.ds.FindInboundDiscordLinkByMessage(ctx, b.ID, "m1")
	require.NoError(t, err)
	require.NotNil(t, in)
	assert.Equal(t, "alice", in.AuthorName)
	in, err = f.ds.FindInboundDiscordLinkByMessage(ctx, other.ID, "m1")
	require.NoError(t, err)
	assert.Nil(t, in, "another binding's message")

	out, err := f.ds.FindOutboundDiscordLinkByPosted(ctx, b.ID, "d2")
	require.NoError(t, err)
	require.NotNil(t, out, "any part of a split reply")
	assert.Equal(t, reply.ID, out.ID)
	out, err = f.ds.FindOutboundDiscordLinkByPosted(ctx, b.ID, "m1")
	require.NoError(t, err)
	assert.Nil(t, out, "an inbound message is not a posted reply")
	out, err = f.ds.FindOutboundDiscordLinkByPosted(ctx, other.ID, "d1")
	require.NoError(t, err)
	assert.Nil(t, out, "another binding's reply")
}

func TestAChatMessageIsFoundInItsOwnChatOnly(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createMemoryImportTestSchema, alterChatsTableForAgentJobTests, createAccountBackupTestSchema)
	t.Cleanup(cleanup)
	ctx := context.Background()
	owner, relay, other := uuid.New(), uuid.New(), uuid.New()
	createTestUser(t, ds, owner)
	createTestChat(t, ds, relay, owner)
	createTestChat(t, ds, other, owner)
	msg, err := ds.dbClient.ChatMessage.Create().SetMessage("hi").SetOrigin("User").SetChatID(relay).Save(ctx)
	require.NoError(t, err)

	in, err := ds.ChatMessageInChat(ctx, msg.ID, relay)
	require.NoError(t, err)
	assert.True(t, in)
	in, err = ds.ChatMessageInChat(ctx, msg.ID, other)
	require.NoError(t, err)
	assert.False(t, in, "another chat")
	in, err = ds.ChatMessageInChat(ctx, uuid.New(), relay)
	require.NoError(t, err)
	assert.False(t, in, "a message that is gone")
}

func TestPendingPostsAreConsumedOnceAndExpire(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	b := f.binding(t, f.bot(t).ID, "c1")

	require.NoError(t, f.ds.SetDiscordPendingPost(ctx, f.owner, b.ID, f.chat, models.DiscordPostFromComposer))
	require.NoError(t, f.ds.SetDiscordPendingPost(ctx, f.owner, b.ID, f.chat, models.DiscordPostFromTool)) // replaces
	pending, err := f.ds.ListDiscordPendingPosts(ctx, f.owner, f.chat)
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{b.ID}, pending)

	assert.Error(t, f.ds.SetDiscordPendingPost(ctx, f.other, b.ID, f.chat, models.DiscordPostFromComposer), "not the other user's binding")

	ids, err := f.ds.ConsumeDiscordPendingPosts(ctx, f.owner, f.chat)
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{b.ID}, ids)
	ids, err = f.ds.ConsumeDiscordPendingPosts(ctx, f.owner, f.chat)
	require.NoError(t, err)
	assert.Empty(t, ids)

	// An expired request is dropped, not posted.
	require.NoError(t, f.ds.SetDiscordPendingPost(ctx, f.owner, b.ID, f.chat, models.DiscordPostFromComposer))
	_, err = f.ds.dbClient.DiscordPendingPost.Update().SetExpiresAt(time.Now().Add(-time.Minute)).Save(ctx)
	require.NoError(t, err)
	ids, err = f.ds.ConsumeDiscordPendingPosts(ctx, f.owner, f.chat)
	require.NoError(t, err)
	assert.Empty(t, ids)
	n, err := f.ds.dbClient.DiscordPendingPost.Query().Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, n)

	// Clearing withdraws the request.
	require.NoError(t, f.ds.SetDiscordPendingPost(ctx, f.owner, b.ID, f.chat, models.DiscordPostFromComposer))
	require.NoError(t, f.ds.ClearDiscordPendingPost(ctx, f.owner, b.ID, f.chat))
	pending, err = f.ds.ListDiscordPendingPosts(ctx, f.owner, f.chat)
	require.NoError(t, err)
	assert.Empty(t, pending)
}

// Two replies that finish together in a thread both look for a requested post; one takes it.
func TestAPendingPostGoesToOneOfTwoRepliesFinishingTogether(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	b := f.binding(t, f.bot(t).ID, "c1")
	require.NoError(t, f.ds.SetDiscordPendingPost(ctx, f.owner, b.ID, f.chat, models.DiscordPostFromComposer))

	var other []uuid.UUID
	raced := false
	f.ds.dbClient.DiscordPendingPost.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if !raced && m.Op().Is(ent.OpDelete) {
				raced = true // the other reply gets in between the read and the delete
				var err error
				other, err = f.ds.ConsumeDiscordPendingPosts(ctx, f.owner, f.chat)
				require.NoError(t, err)
			}
			return next.Mutate(ctx, m)
		})
	})
	ids, err := f.ds.ConsumeDiscordPendingPosts(ctx, f.owner, f.chat)
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{b.ID}, append(ids, other...), "posted once")
}

func TestAPausedDiscordBotStaysPausedAndTakesNoPosts(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	bot := f.bot(t)
	b := f.binding(t, bot.ID, "c1")
	arm := func() error {
		return f.ds.SetDiscordPendingPost(ctx, f.owner, b.ID, f.chat, models.DiscordPostFromComposer)
	}
	set := func(st models.DiscordBotStatus) *models.DiscordBindingTarget {
		_, err := f.ds.UpdateDiscordBot(ctx, f.owner, bot.ID, models.DiscordBotPatch{Status: &st})
		require.NoError(t, err)
		target, err := f.ds.GetDiscordBindingTarget(ctx, b.ID)
		require.NoError(t, err)
		return target
	}

	assert.False(t, set(models.DiscordBotDisabled).Live())
	assert.ErrorIs(t, arm(), ErrDiscordBindingPaused)
	require.NoError(t, f.ds.SetDiscordBotStatus(ctx, bot.ID, models.DiscordBotInvalidToken, "a late refusal"))
	got, err := f.ds.GetDiscordBot(ctx, f.owner, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, models.DiscordBotDisabled, got.Status, "the relay does not undo a pause")

	assert.True(t, set(models.DiscordBotIntentDisabled).Live(), "it can still post")
	require.NoError(t, arm())
	set(models.DiscordBotActive)
	require.NoError(t, f.ds.SetDiscordBindingStatus(ctx, b.ID, models.DiscordBindingBroken, "gone"))
	assert.ErrorIs(t, arm(), ErrDiscordBindingPaused)
}

func TestDeletingABotRemovesItsBindings(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	bot := f.bot(t)
	f.binding(t, bot.ID, "c1")

	require.NoError(t, f.ds.DeleteDiscordBot(ctx, f.owner, bot.ID))
	bindings, err := f.ds.ListDiscordBindings(ctx, f.owner)
	require.NoError(t, err)
	assert.Empty(t, bindings)
}

func TestDiscordBindingAllowUnrestrictedDefaultsOffAndRoundTrips(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	bot := f.bot(t)

	b := f.binding(t, bot.ID, "chan-ack")
	assert.False(t, b.AllowUnrestricted, "a binding is not acknowledged unless asked")
	target, err := f.ds.FindDiscordBindingTarget(ctx, bot.ID, "chan-ack")
	require.NoError(t, err)
	assert.False(t, target.Binding.AllowUnrestricted, "the relay sees the same")

	yes := true
	got, err := f.ds.UpdateDiscordBinding(ctx, f.owner, b.ID, models.DiscordBindingPatch{AllowUnrestricted: &yes})
	require.NoError(t, err)
	assert.True(t, got.AllowUnrestricted)
	target, err = f.ds.GetDiscordBindingTarget(ctx, b.ID)
	require.NoError(t, err)
	assert.True(t, target.Binding.AllowUnrestricted)

	// The relay can withdraw a stale acknowledgement, and withdrawing twice is harmless.
	require.NoError(t, f.ds.WithdrawDiscordBindingAcknowledgement(ctx, b.ID))
	require.NoError(t, f.ds.WithdrawDiscordBindingAcknowledgement(ctx, b.ID))
	target, err = f.ds.GetDiscordBindingTarget(ctx, b.ID)
	require.NoError(t, err)
	assert.False(t, target.Binding.AllowUnrestricted)
	_, err = f.ds.UpdateDiscordBinding(ctx, f.owner, b.ID, models.DiscordBindingPatch{AllowUnrestricted: &yes})
	require.NoError(t, err)

	// Repointing without carrying the acknowledgement leaves it for the caller to reset;
	// a patch that omits it does not change it.
	name := "renamed"
	got, err = f.ds.UpdateDiscordBinding(ctx, f.owner, b.ID, models.DiscordBindingPatch{ChannelName: &name})
	require.NoError(t, err)
	assert.True(t, got.AllowUnrestricted)

	ack, err := f.ds.CreateDiscordBinding(ctx, f.owner, bot.ID, models.DiscordBindingCreate{
		ChatID: f.chat, GuildID: "g", ChannelID: "chan-ack2", InboundEnabled: true, AllowUnrestricted: true,
	})
	require.NoError(t, err)
	assert.True(t, ack.AllowUnrestricted)
}

// A relay thread the server creates starts with its default-off tools in the same insert, so it
// never exists with them on.
func TestCreateChat_StoresDisabledTools(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createAgentJobTestUser(t, ds)
	modelID := createAgentJobTestModel(t, ds)
	_, err := ds.dbClient.UserPreference.Create().SetUserID(userID).SetDefaultModel(modelID).Save(ctx)
	require.NoError(t, err)
	persona := createAgentJobTestPersonality(t, ds, userID)

	chat, err := ds.CreateChat(ctx, userID, models.Chat{
		Name: "Discord · #general", PersonalityID: persona, ContextScope: models.ContextScopeSandbox,
		DisabledTools: []string{"web_search", "generate_image"},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"web_search", "generate_image"}, chat.DisabledTools)
	assert.True(t, chat.IsSandboxed())
	row, err := ds.dbClient.Chat.Get(ctx, chat.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"web_search", "generate_image"}, row.DisabledTools)

	plain, err := ds.CreateChat(ctx, userID, models.Chat{Name: "plain"})
	require.NoError(t, err)
	assert.Empty(t, plain.DisabledTools)
}

func TestDiscordBatchLinksLoopDepthAndRenames(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	bot := f.bot(t)
	b := f.binding(t, bot.ID, "c1")
	start := time.Now().Add(-time.Minute)

	none, err := f.ds.LastInboundDiscordLink(ctx, b.ID, start)
	require.NoError(t, err)
	assert.Nil(t, none, "a fresh binding has no previous message")

	// One batched turn answers two messages: both links point at its saved message.
	msgID := uuid.New()
	for i, in := range []models.DiscordInbound{
		{BindingID: b.ID, DiscordMessageID: "m1", DiscordChannelID: "c1", AuthorID: "222", AuthorName: "alice"},
		{BindingID: b.ID, DiscordMessageID: "m2", DiscordChannelID: "c1", AuthorID: "333", AuthorName: "botty", AgentDepth: 2},
	} {
		link, created, err := f.ds.RecordInboundDiscordMessage(ctx, in)
		require.NoError(t, err, i)
		require.True(t, created)
		require.NoError(t, f.ds.AttachDiscordLinkMessage(ctx, link.ID, msgID))
		time.Sleep(2 * time.Millisecond) // distinct created_at
	}
	found, err := f.ds.FindInboundDiscordLink(ctx, msgID)
	require.NoError(t, err)
	require.NotNil(t, found)
	assert.Equal(t, "m2", *found.DiscordMessageID, "the reply answers the newest message")
	speaker, err := f.ds.ExternalSpeakerForMessage(ctx, f.owner, msgID)
	require.NoError(t, err)
	assert.Equal(t, "alice, botty", speaker)

	last, err := f.ds.LastInboundDiscordLink(ctx, b.ID, start)
	require.NoError(t, err)
	require.NotNil(t, last)
	assert.Equal(t, 2, last.AgentDepth, "the depth is persisted")
	last, err = f.ds.LastInboundDiscordLink(ctx, b.ID, time.Now().Add(time.Minute))
	require.NoError(t, err)
	assert.Nil(t, last, "older than the chain gap")

	require.NoError(t, f.ds.RenameDiscordChannel(ctx, bot.ID, "c1", "#lounge"))
	require.NoError(t, f.ds.RenameDiscordChannel(ctx, bot.ID, "c1", " "), "an empty name is ignored")
	require.NoError(t, f.ds.RenameDiscordChannel(ctx, uuid.New(), "c1", "elsewhere"), "another bot's binding is untouched")
	got, err := f.ds.GetDiscordBinding(ctx, f.owner, b.ID)
	require.NoError(t, err)
	assert.Equal(t, "lounge", got.ChannelName)

	assert.False(t, got.AnswerAgents, "bots are not answered by default")
	yes := true
	got, err = f.ds.UpdateDiscordBinding(ctx, f.owner, b.ID, models.DiscordBindingPatch{AnswerAgents: &yes})
	require.NoError(t, err)
	assert.True(t, got.AnswerAgents)
}

func TestDiscordSpeakersAndPeerBots(t *testing.T) {
	f := newDiscordFixture(t)
	ctx := context.Background()
	bot := f.bot(t)
	b := f.binding(t, bot.ID, "c1")
	elsewhere := f.binding(t, bot.ID, "c2")

	for _, in := range []models.DiscordInbound{
		{BindingID: b.ID, DiscordMessageID: "m1", AuthorID: "222", AuthorName: "alice"},
		{BindingID: b.ID, DiscordMessageID: "m2", AuthorID: "333", AuthorName: "botty", AgentDepth: 1},
		{BindingID: b.ID, DiscordMessageID: "m3", AuthorID: "222", AuthorName: "alice2"},
		{BindingID: elsewhere.ID, DiscordMessageID: "m4", AuthorID: "444", AuthorName: "carol"},
	} {
		_, _, err := f.ds.RecordInboundDiscordMessage(ctx, in)
		require.NoError(t, err)
		time.Sleep(2 * time.Millisecond) // distinct created_at
	}
	who, err := f.ds.RecentDiscordSpeakers(ctx, b.ID, time.Now().Add(-time.Hour))
	require.NoError(t, err)
	assert.Equal(t, []models.DiscordMentionable{{UserID: "222", Name: "alice2"}, {UserID: "333", Name: "botty", Bot: true}}, who,
		"each once, under the latest name, from this channel only")
	who, err = f.ds.RecentDiscordSpeakers(ctx, b.ID, time.Now().Add(time.Hour))
	require.NoError(t, err)
	assert.Empty(t, who)

	// Another account's bot in the same channel.
	persona, chatID := uuid.New(), uuid.New()
	createTestPersonality(t, f.ds, persona, f.other)
	createTestChat(t, f.ds, chatID, f.other)
	peer, err := f.ds.CreateDiscordBot(ctx, f.other, models.DiscordBotCreate{
		PersonalityID: persona, ApplicationID: "app2", BotUserID: "999", BotUsername: "magpie", Token: "t"})
	require.NoError(t, err)
	pb, err := f.ds.CreateDiscordBinding(ctx, f.other, peer.ID, models.DiscordBindingCreate{
		ChatID: chatID, GuildID: "g", ChannelID: "c1", InboundEnabled: true})
	require.NoError(t, err)

	peers := func(id uuid.UUID) []models.DiscordMentionable {
		got, err := f.ds.DiscordPeerBots(ctx, id)
		require.NoError(t, err)
		return got
	}
	patch := func(p models.DiscordBindingPatch) {
		_, err := f.ds.UpdateDiscordBinding(ctx, f.other, pb.ID, p)
		require.NoError(t, err)
	}
	assert.Empty(t, peers(b.ID), "a bot that does not answer bots is left out")
	yes := true
	patch(models.DiscordBindingPatch{AnswerAgents: &yes})
	assert.Equal(t, []models.DiscordMentionable{{UserID: "999", Name: "magpie", Bot: true}}, peers(b.ID))
	assert.Empty(t, peers(elsewhere.ID), "only in the same channel")

	deny := []string{"111"}
	patch(models.DiscordBindingPatch{DenyUserIDs: &deny})
	assert.Empty(t, peers(b.ID), "it would not answer this bot")

	_, err = f.ds.DiscordPeerBots(ctx, uuid.New())
	assert.ErrorIs(t, err, ErrDiscordBindingNotFound)
}
