package discordplugin

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/connectorrig"
	"github.com/theimaginaryfoundation/what-iff/internal/discordrelay"
	"github.com/theimaginaryfoundation/what-iff/internal/discordrelay/gateway"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/plugins"
	"go.uber.org/zap"
)

// These scenarios drive whole messages through the real server: see internal/connectorrig.

// discordRig is a persona, Vix, connected to #general of a server where Alice and Bob talk.
type discordRig struct {
	*connectorrig.World
	t          *testing.T
	discord    *connectorrig.Discord
	bot        *connectorrig.DiscordBot
	botID      uuid.UUID
	persona    uuid.UUID
	channel    string
	binding    models.DiscordBinding
	alice, bob string
	taken      connectorrig.Taken
	// joins decides whether a listening persona joins a conversation.
	joins joiner
}

// joiner answers the listening check in place of the account's simple background model.
type joiner struct{ says string }

func (j *joiner) CallSimple(context.Context, models.BackgroundCall) (string, error) {
	return j.says, nil
}

// takenEvents notes the messages the relay has dealt with.
type takenEvents struct {
	inbound
	taken *connectorrig.Taken
}

func (e takenEvents) HandleInbound(ctx context.Context, botID uuid.UUID, botUserID string, m discordrelay.InboundMessage) {
	e.inbound.HandleInbound(ctx, botID, botUserID, m)
	e.taken.Add(m.ID)
}

func (e takenEvents) HandleEdit(ctx context.Context, botID uuid.UUID, botUserID string, m discordrelay.InboundMessage) {
	e.inbound.HandleEdit(ctx, botID, botUserID, m)
	e.taken.Add(m.ID)
}

func (e takenEvents) HandleDelete(ctx context.Context, botID uuid.UUID, d discordrelay.DeletedMessages) {
	e.inbound.HandleDelete(ctx, botID, d)
	for _, id := range d.IDs {
		e.taken.Add(id)
	}
}

func newDiscordRig(t *testing.T, binding map[string]any) *discordRig {
	t.Helper()
	r := &discordRig{t: t, discord: connectorrig.NewDiscord(t)}
	r.bot = r.discord.AddBot("Vix", true)
	r.alice, r.bob = r.discord.AddPerson("Alice"), r.discord.AddPerson("Bob")
	r.channel = r.discord.AddChannel("general", r.bot.ID, r.alice, r.bob)

	lock := &connectorrig.LeaderLock{}
	real := newOutside
	t.Cleanup(func() { newOutside = real })
	newOutside = func(_ plugins.Deps, logger *zap.Logger) outside {
		client := &http.Client{Transport: r.discord.Transport(), Timeout: 20 * time.Second}
		rest, files := discordrelay.NewREST(), discordrelay.NewCDNFetcher()
		rest.Client = client
		files.Client.Transport = r.discord.Transport()
		return outside{
			rest: rest, files: files, locker: lock,
			dial: gateway.DiscordgoDialer(logger, func(s *discordgo.Session) {
				s.Client, s.Dialer = client, r.discord.Dialer()
			}),
			retryLockEvery: 20 * time.Millisecond,
			tune: func(s *discordrelay.Service) {
				s.PollEvery, s.RetryBackoff, s.Policy.Gather = 20*time.Millisecond, 10*time.Millisecond, 50*time.Millisecond
				lull := 50 * time.Millisecond
				s.Listening = discordrelay.ListenTiming{LullRecent: lull, MaxRecent: lull, LullQuiet: lull, MaxQuiet: lull, Gap: time.Millisecond}
				s.Background = &r.joins
			},
			events: func(to inbound) inbound { return takenEvents{to, &r.taken} },
		}
	}
	r.World = connectorrig.NewWorld(t)
	r.Lock = lock
	r.persona = r.CreatePersona("Vix")
	r.botID, r.binding = r.connect(r.persona, r.bot, binding)
	return r
}

// connect gives a persona a bot, bound to #general with the settings in extra.
func (r *discordRig) connect(persona uuid.UUID, bot *connectorrig.DiscordBot, extra map[string]any) (uuid.UUID, models.DiscordBinding) {
	r.t.Helper()
	var added models.DiscordBot
	r.Call(http.MethodPost, "/discord/bots", map[string]any{"personality_id": persona, "token": bot.Token}, &added)
	body := map[string]any{"bot_id": added.ID, "guild_id": r.discord.GuildID(), "guild_name": connectorrig.DiscordGuild,
		"channel_id": r.channel, "channel_name": "general"}
	for k, v := range extra {
		body[k] = v
	}
	var b models.DiscordBinding
	r.Call(http.MethodPost, "/discord/bindings", body, &b)
	connectorrig.Eventually(r.t, "the bot's connection", func() bool { return r.discord.Connections(bot) == 1 })
	return added.ID, b
}

// say posts text as someone; {vix} in it is a mention of the bot.
func (r *discordRig) say(p connectorrig.DiscordPost) string {
	return r.sayIn(r.channel, p)
}

func (r *discordRig) sayIn(channel string, p connectorrig.DiscordPost) string {
	p.Text = r.tagged(p.Text)
	id := r.discord.Say(channel, p)
	if r.Up() {
		r.taken.Wait(r.t, id, 1)
	}
	return id
}

func (r *discordRig) tagged(text string) string {
	return strings.ReplaceAll(text, "{vix}", "<@"+r.bot.ID+">")
}

func (r *discordRig) postsIn(bot *connectorrig.DiscordBot, channel string) []connectorrig.Post {
	var out []connectorrig.Post
	for _, m := range r.discord.Posts(bot, channel) {
		out = append(out, connectorrig.Post{Text: m.Text, Under: m.ReplyTo})
	}
	return out
}

// relay is the rig as the shared scenarios drive it.
func (r *discordRig) relay() *connectorrig.Relay {
	return &connectorrig.Relay{
		World: r.World, Thread: r.binding.ChatID, Persona: r.persona, Binding: "/discord/bindings/" + r.binding.ID.String(),
		Account: "/discord/bots/" + r.botID.String(),
		Tag:     func(text string) string { return r.say(connectorrig.DiscordPost{User: r.alice, Text: "{vix} " + text}) },
		ReplyUnder: func(id, text string) {
			for _, m := range r.discord.Posts(r.bot, r.channel) {
				if m.ReplyTo == id {
					r.say(connectorrig.DiscordPost{User: r.alice, Text: text, ReplyTo: m.ID})
					return
				}
			}
			require.Fail(r.t, "the persona did not reply to "+id)
		},
		SayAsPersona: func(text string) { r.say(connectorrig.DiscordPost{User: r.bot.ID, Text: "{vix} " + text}) },
		Redeliver: func(id string) {
			r.taken.WaitAgain(r.t, id, func() { r.discord.Redeliver(r.channel, id) })
		},
		Posts:     func() []connectorrig.Post { return r.postsIn(r.bot, r.channel) },
		Connected: func() bool { return r.discord.Connections(r.bot) == 1 },
		Recycle:   func() { r.discord.AskToReconnect(r.bot) },
		Silence:   func() { r.discord.GoQuiet(r.bot) },
		Break:     func(f connectorrig.Fault) { r.discord.Fail(f) },
		PostCalls: r.discord.PostCalls,
		Revoke:    func() { r.discord.Revoke(r.bot) },
		Problem: func() string {
			var bots []models.DiscordBot
			var bindings []models.DiscordBinding
			r.Call(http.MethodGet, "/discord/bots", nil, &bots)
			r.Call(http.MethodGet, "/discord/bindings", nil, &bindings)
			return deref(bots[0].LastError) + deref(bindings[0].LastError)
		},
		PostTool: "post_to_discord", PostToolArgs: `{"channel":"#general"}`,
		Longest: discordrelay.MaxMessageRunes, Notice: discordrelay.NoticeFailed,
		Skip: map[string]string{
			"a tag sent while the server restarts is answered":           "a new Discord session starts from now, and the relay does not read back what it missed",
			"a turn cut off by a restart is not lost silently":           "the restart ends the turn and nothing tells the person",
			"tags waiting for a turn at a restart are not lost silently": "waiting tags are held in memory only",
			"a reply being posted at a restart still arrives":            "a post ends with the server and nothing takes it up again",
		},
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func TestDiscordRelayScenarios(t *testing.T) {
	connectorrig.TestRelay(t, func(t *testing.T) *connectorrig.Relay { return newDiscordRig(t, nil).relay() })
}

func TestDiscordFileIsReadWithTheTag(t *testing.T) {
	r := newDiscordRig(t, nil)
	relay := r.relay()
	r.Model.On("read this").Say("It says hello.")

	r.say(connectorrig.DiscordPost{User: r.alice, Text: "{vix} read this", Files: map[string][]byte{"note.txt": []byte("hello from the file")}})

	assert.Equal(t, []string{"It says hello."}, connectorrig.Texts(relay.Settle()))
	assert.Contains(t, r.Model.Asked()[0].Text(), "hello from the file")
}

// What the model writes notifies nobody but the person it answers.
func TestDiscordReplyPingsOnlyWhoAsked(t *testing.T) {
	r := newDiscordRig(t, nil)
	r.Model.On("tell them").Say("@everyone and @here, <@" + r.bob + "> and <@&4242> should know.")

	r.relay().Tag("tell them")

	r.relay().Settle()
	post := r.discord.Posts(r.bot, r.channel)[0]
	assert.Contains(t, post.Text, "should know.")
	assert.False(t, post.Everyone, "@everyone")
	assert.Empty(t, post.Roles)
	assert.Equal(t, []string{r.alice}, post.Pings())
}

func TestDiscordPostsWhenTheRateLimitIsOver(t *testing.T) {
	r := newDiscordRig(t, nil)
	r.Model.On("not so fast").Say("Here you go.")
	r.discord.Fail(connectorrig.RateLimited)

	r.relay().Tag("not so fast")

	assert.Equal(t, []string{"Here you go."}, connectorrig.Texts(r.relay().Settle()))
}

func TestDiscordEditOfATagThatWaitsIsWhatIsAnswered(t *testing.T) {
	r := newDiscordRig(t, nil)
	relay := r.relay()
	first := r.Model.On("first question").Wait("First answer.")
	relay.Tag("first question")
	first.WaitReached(t)
	id := relay.Tag("what is the capital of Frnace?")

	r.taken.WaitAgain(t, id, func() { r.discord.Edit(r.channel, id, r.tagged("{vix} what is the capital of France?")) })
	first.Release()

	relay.Settle()
	assert.Contains(t, r.Model.Prompts()[1], "the capital of France?")
	assert.NotContains(t, r.Model.Prompts()[1], "Frnace")
}

func TestDiscordTagAddedByAnEditIsAnswered(t *testing.T) {
	r := newDiscordRig(t, nil)
	relay := r.relay()
	r.Model.On("anyone know").Say("I do.")
	id := r.say(connectorrig.DiscordPost{User: r.alice, Text: "anyone know the time?"})

	r.taken.WaitAgain(t, id, func() { r.discord.Edit(r.channel, id, r.tagged("{vix} anyone know the time?")) })

	assert.Equal(t, []connectorrig.Post{{Text: "I do.", Under: id}}, relay.Settle())
}

func TestDiscordTagDeletedWhileItWaitsIsNotAnswered(t *testing.T) {
	r := newDiscordRig(t, nil)
	relay := r.relay()
	first := r.Model.On("first question").Wait("First answer.")
	relay.Tag("first question")
	first.WaitReached(t)
	id := relay.Tag("never mind this")

	r.taken.WaitAgain(t, id, func() { r.discord.Delete(r.channel, id) })
	first.Release()

	assert.Equal(t, []string{"First answer."}, connectorrig.Texts(relay.Settle()))
	assert.NotContains(t, strings.Join(r.Model.Prompts(), "\n"), "never mind this")
}

func TestDiscordListeningPersonaJoinsAConversation(t *testing.T) {
	r := newDiscordRig(t, map[string]any{"listen": true})
	r.joins.says = "JOIN"
	r.Model.On("best tea").Say("Oolong, surely.")

	r.say(connectorrig.DiscordPost{User: r.alice, Text: "what is the best tea?"})

	r.relay().WaitForPost("Oolong, surely.")
	assert.Equal(t, []connectorrig.Post{{Text: "Oolong, surely."}}, r.relay().Posts(), "it is not a reply, which would ping Alice")
}

func TestDiscordListeningPersonaHeardTheConversationItIsTaggedIn(t *testing.T) {
	r := newDiscordRig(t, map[string]any{"listen": true})
	relay := r.relay()
	r.joins.says = "WAIT"
	r.Model.On("who is right").Say("Alice is.")
	r.say(connectorrig.DiscordPost{User: r.alice, Text: "tea is better than coffee"})
	r.say(connectorrig.DiscordPost{User: r.bob, Text: "no, coffee is better"})

	relay.Tag("who is right?")

	assert.Equal(t, []string{"Alice is."}, connectorrig.Texts(relay.Settle()))
	assert.Contains(t, r.Model.Prompts()[0], "tea is better than coffee")
}

func TestDiscordOwnersDirectMessages(t *testing.T) {
	r := newDiscordRig(t, nil)
	dm := r.discord.OpenDM(r.alice, r.bot)
	var link DMLinkResponse
	r.Call(http.MethodPost, "/discord/bots/"+r.botID.String()+"/dm-link", nil, &link)
	r.Model.On("just us").Say("Just us.")

	r.sayIn(dm, connectorrig.DiscordPost{User: r.alice, Text: link.Code})
	connectorrig.Eventually(t, "the link", func() bool { return len(r.postsIn(r.bot, dm)) == 1 })
	id := r.sayIn(dm, connectorrig.DiscordPost{User: r.alice, Text: "is it just us?"})

	connectorrig.Eventually(t, "the answer", func() bool { return len(r.postsIn(r.bot, dm)) == 2 })
	assert.Equal(t, []connectorrig.Post{{Text: discordrelay.NoticeDMLinked, Under: r.postsIn(r.bot, dm)[0].Under}, {Text: "Just us.", Under: id}}, r.postsIn(r.bot, dm))
}

func TestDiscordStrangersDirectMessageIsNotAnswered(t *testing.T) {
	r := newDiscordRig(t, nil)
	dm := r.discord.OpenDM(r.bob, r.bot)

	r.sayIn(dm, connectorrig.DiscordPost{User: r.bob, Text: "psst, who owns you?"})

	r.relay().Settle()
	assert.Empty(t, r.postsIn(r.bot, dm))
	assert.Len(t, r.Model.Prompts(), 1)
}

func TestDiscordPersonasTagEachOtherAndStop(t *testing.T) {
	r := newDiscordRig(t, map[string]any{"answer_agents": true})
	nova := r.discord.AddBot("Nova", true)
	r.discord.Join(r.channel, nova.ID)
	r.connect(r.CreatePersona("Nova"), nova, map[string]any{"answer_agents": true})
	r.Model.On("ask Nova").Say("@Nova what do you think?")
	r.Model.On("what do you think").Say("I think yes.")

	r.say(connectorrig.DiscordPost{User: r.alice, Text: "{vix} ask Nova"})

	connectorrig.Eventually(t, "Nova's answer", func() bool { return len(r.postsIn(nova, r.channel)) == 1 })
	assert.Equal(t, "I think yes.", r.postsIn(nova, r.channel)[0].Text)
	assert.Equal(t, []string{"<@" + nova.ID + "> what do you think?"}, connectorrig.Texts(r.relay().Settle()), "nobody was tagged back, so it ends")
	assert.Len(t, r.postsIn(nova, r.channel), 1)
}
