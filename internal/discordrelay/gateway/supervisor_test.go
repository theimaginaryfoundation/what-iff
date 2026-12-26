package gateway

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/discordrelay"
	"go.uber.org/zap"
)

type fakeSource struct {
	mu   sync.Mutex
	bots []Bot
	err  error
}

func (f *fakeSource) ActiveBots(context.Context) ([]Bot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Bot(nil), f.bots...), f.err
}

func (f *fakeSource) set(bots ...Bot) {
	f.mu.Lock()
	f.bots = bots
	f.mu.Unlock()
}

type fakeConn struct {
	mu     sync.Mutex
	closed bool
}

func (c *fakeConn) Close() error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	return nil
}

func (c *fakeConn) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

type fakeDialer struct {
	mu      sync.Mutex
	dials   map[uuid.UUID]int
	conns   map[uuid.UUID]*fakeConn
	deliver map[uuid.UUID]Handlers
	fail    map[uuid.UUID]bool
}

func newFakeDialer() *fakeDialer {
	return &fakeDialer{
		dials:   map[uuid.UUID]int{},
		conns:   map[uuid.UUID]*fakeConn{},
		deliver: map[uuid.UUID]Handlers{},
		fail:    map[uuid.UUID]bool{},
	}
}

func (d *fakeDialer) dial(_ context.Context, bot Bot, on Handlers) (Conn, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dials[bot.ID]++
	if d.fail[bot.ID] {
		return nil, errors.New("bad token")
	}
	c := &fakeConn{}
	d.conns[bot.ID] = c
	d.deliver[bot.ID] = on
	return c, nil
}

func (d *fakeDialer) conn(id uuid.UUID) *fakeConn {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.conns[id]
}

func (d *fakeDialer) dialCount(id uuid.UUID) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dials[id]
}

type recordingSink struct {
	mu   sync.Mutex
	seen []string
}

func (r *recordingSink) HandleInbound(_ context.Context, bot Bot, msg discordrelay.InboundMessage) {
	r.mu.Lock()
	r.seen = append(r.seen, bot.BotUserID+":"+msg.ID)
	r.mu.Unlock()
}

func (r *recordingSink) HandleEdit(_ context.Context, bot Bot, msg discordrelay.InboundMessage) {
	r.mu.Lock()
	r.seen = append(r.seen, bot.BotUserID+":edit:"+msg.ID)
	r.mu.Unlock()
}

func (r *recordingSink) HandleDelete(_ context.Context, bot Bot, d discordrelay.DeletedMessages) {
	r.mu.Lock()
	r.seen = append(r.seen, bot.BotUserID+":delete:"+strings.Join(d.IDs, ","))
	r.mu.Unlock()
}

func (r *recordingSink) ChannelRenamed(_ context.Context, bot Bot, channelID, name string) {
	r.mu.Lock()
	r.seen = append(r.seen, bot.BotUserID+":rename:"+channelID+"="+name)
	r.mu.Unlock()
}

func (r *recordingSink) ChannelsSeen(_ context.Context, bot Bot, channels map[string]string) {
	r.mu.Lock()
	for id, name := range channels {
		r.seen = append(r.seen, bot.BotUserID+":seen:"+id+"="+name)
	}
	r.mu.Unlock()
}

func newSupervisor(src BotSource, d *fakeDialer, sink Sink, locker Locker) *Supervisor {
	return &Supervisor{
		Locker:         locker,
		Source:         src,
		Sink:           sink,
		Dial:           d.dial,
		Logger:         zap.NewNop(),
		ReconcileEvery: 10 * time.Millisecond,
		RetryEvery:     10 * time.Millisecond,
	}
}

func TestReconcileOpensNewBotsAndClosesRemovedOnes(t *testing.T) {
	a, b := Bot{ID: uuid.New(), Token: "ta"}, Bot{ID: uuid.New(), Token: "tb"}
	src := &fakeSource{bots: []Bot{a, b}}
	d := newFakeDialer()
	s := newSupervisor(src, d, &recordingSink{}, SingleInstanceLocker{})

	s.Reconcile(context.Background())
	assert.ElementsMatch(t, []uuid.UUID{a.ID, b.ID}, s.Connected())

	src.set(a)
	s.Reconcile(context.Background())
	assert.ElementsMatch(t, []uuid.UUID{a.ID}, s.Connected())
	assert.True(t, d.conn(b.ID).isClosed())
	assert.Equal(t, 1, d.dialCount(a.ID), "an unchanged bot is not reconnected")
}

func TestReconcileReconnectsWhenTheTokenOrIntentChanges(t *testing.T) {
	a := Bot{ID: uuid.New(), Token: "old"}
	src := &fakeSource{bots: []Bot{a}}
	d := newFakeDialer()
	s := newSupervisor(src, d, &recordingSink{}, SingleInstanceLocker{})
	s.Reconcile(context.Background())
	first := d.conn(a.ID)

	a.Token = "new"
	src.set(a)
	s.Reconcile(context.Background())
	assert.True(t, first.isClosed())
	assert.Equal(t, 2, d.dialCount(a.ID))

	a.MessageContent = true
	src.set(a)
	s.Reconcile(context.Background())
	assert.Equal(t, 3, d.dialCount(a.ID))
}

func TestReconcileRetriesAFailedConnectNextTime(t *testing.T) {
	a := Bot{ID: uuid.New(), Token: "t"}
	d := newFakeDialer()
	d.fail[a.ID] = true
	s := newSupervisor(&fakeSource{bots: []Bot{a}}, d, &recordingSink{}, SingleInstanceLocker{})

	s.Reconcile(context.Background())
	assert.Empty(t, s.Connected())

	d.mu.Lock()
	d.fail[a.ID] = false
	d.mu.Unlock()
	s.Reconcile(context.Background())
	assert.ElementsMatch(t, []uuid.UUID{a.ID}, s.Connected())
}

func TestReconcileKeepsConnectionsWhenListingFails(t *testing.T) {
	a := Bot{ID: uuid.New(), Token: "t"}
	src := &fakeSource{bots: []Bot{a}}
	d := newFakeDialer()
	s := newSupervisor(src, d, &recordingSink{}, SingleInstanceLocker{})
	s.Reconcile(context.Background())

	src.mu.Lock()
	src.err = errors.New("db down")
	src.mu.Unlock()
	s.Reconcile(context.Background())
	assert.ElementsMatch(t, []uuid.UUID{a.ID}, s.Connected())
}

func TestEventsReachTheSinkWithTheirBot(t *testing.T) {
	a := Bot{ID: uuid.New(), Token: "t", BotUserID: "111"}
	d := newFakeDialer()
	sink := &recordingSink{}
	s := newSupervisor(&fakeSource{bots: []Bot{a}}, d, sink, SingleInstanceLocker{})
	s.Reconcile(context.Background())

	d.deliver[a.ID].Message(discordrelay.InboundMessage{ID: "m1"})
	d.deliver[a.ID].ChannelRenamed("c1", "lounge")
	d.deliver[a.ID].Edited(discordrelay.InboundMessage{ID: "m1"})
	d.deliver[a.ID].Deleted(discordrelay.DeletedMessages{ChannelID: "c1", IDs: []string{"m1", "m2"}})
	assert.Equal(t, []string{"111:m1", "111:rename:c1=lounge", "111:edit:m1", "111:delete:m1,m2"}, sink.seen)
}

func TestChannelsSeenReachTheSinkWithTheirBot(t *testing.T) {
	a := Bot{ID: uuid.New(), OwnerID: uuid.New(), Token: "t", BotUserID: "111"}
	d := newFakeDialer()
	sink := &recordingSink{}
	s := newSupervisor(&fakeSource{bots: []Bot{a}}, d, sink, SingleInstanceLocker{})
	s.Reconcile(context.Background())

	d.deliver[a.ID].ChannelsSeen(map[string]string{"c1": "agent-speakeasy"})
	assert.Equal(t, []string{"111:seen:c1=agent-speakeasy"}, sink.seen)
}

// A server's channel list maps bindable channels to their names; threads follow their parent.
func TestGuildChannelNames(t *testing.T) {
	g := &discordgo.Guild{Channels: []*discordgo.Channel{
		{ID: "c1", Name: "agent-speakeasy", Type: discordgo.ChannelTypeGuildText},
		{ID: "c2", Name: "news", Type: discordgo.ChannelTypeGuildNews},
		{ID: "t1", Name: "a thread", Type: discordgo.ChannelTypeGuildPublicThread},
		{ID: "c3", Name: "", Type: discordgo.ChannelTypeGuildText},
		nil,
	}}
	assert.Equal(t, map[string]string{"c1": "agent-speakeasy", "c2": "news"}, GuildChannelNames(g))
	assert.Nil(t, GuildChannelNames(nil))
}

// flakyLock reports healthy until told otherwise.
type flakyLock struct {
	mu       sync.Mutex
	healthy  bool
	released bool
}

func (l *flakyLock) IsHealthy(context.Context) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.healthy, nil
}

func (l *flakyLock) Release(context.Context) error {
	l.mu.Lock()
	l.released = true
	l.mu.Unlock()
	return nil
}

type oneShotLocker struct {
	mu    sync.Mutex
	lock  *flakyLock
	taken bool
}

func (o *oneShotLocker) TryAcquire(context.Context) (Lock, bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.taken {
		return nil, false, nil
	}
	o.taken = true
	return o.lock, true, nil
}

func TestRunClosesEverythingAndReleasesWhenTheLockIsLost(t *testing.T) {
	a := Bot{ID: uuid.New(), Token: "t"}
	d := newFakeDialer()
	lock := &flakyLock{healthy: true}
	s := newSupervisor(&fakeSource{bots: []Bot{a}}, d, &recordingSink{}, &oneShotLocker{lock: lock})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()

	require.Eventually(t, func() bool { return len(s.Connected()) == 1 }, time.Second, 5*time.Millisecond)

	lock.mu.Lock()
	lock.healthy = false
	lock.mu.Unlock()

	require.Eventually(t, func() bool {
		lock.mu.Lock()
		defer lock.mu.Unlock()
		return lock.released
	}, time.Second, 5*time.Millisecond)
	assert.Empty(t, s.Connected())
	assert.True(t, d.conn(a.ID).isClosed())

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

func TestRunStopsOnCancelAndReleases(t *testing.T) {
	a := Bot{ID: uuid.New(), Token: "t"}
	d := newFakeDialer()
	lock := &flakyLock{healthy: true}
	s := newSupervisor(&fakeSource{bots: []Bot{a}}, d, &recordingSink{}, &oneShotLocker{lock: lock})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	require.Eventually(t, func() bool { return len(s.Connected()) == 1 }, time.Second, 5*time.Millisecond)

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not return after cancel")
	}
	assert.True(t, lock.released)
	assert.True(t, d.conn(a.ID).isClosed())
}

func TestToInboundMapsAMessage(t *testing.T) {
	m := &discordgo.Message{
		ID: "m", GuildID: "g", ChannelID: "c", Content: "<@111> hi",
		Author:   &discordgo.User{ID: "222", Username: "alice_", GlobalName: "Alice"},
		Member:   &discordgo.Member{Nick: "Al"},
		Mentions: []*discordgo.User{{ID: "111"}},
		ReferencedMessage: &discordgo.Message{
			ID: "r", Content: "earlier", Author: &discordgo.User{ID: "111", Username: "vix", Bot: true},
		},
	}

	in := ToInbound(nil, m)

	assert.Equal(t, discordrelay.InboundMessage{
		ID: "m", GuildID: "g", ChannelID: "c", Content: "<@111> hi",
		AuthorID: "222", AuthorName: "Al",
		MentionUserIDs:      []string{"111"},
		ReferencedMessageID: "r", ReferencedAuthorID: "111", ReferencedAuthorName: "vix", ReferencedContent: "earlier",
		ReferencedAuthorIsBot: true,
	}, in)
}

func TestToInboundCarriesTheBotsNamesForTheNameTrigger(t *testing.T) {
	s := &discordgo.Session{State: discordgo.NewState()}
	s.State.User = &discordgo.User{ID: "111", Username: "vixbot"}
	require.NoError(t, s.State.GuildAdd(&discordgo.Guild{ID: "g"}))
	require.NoError(t, s.State.MemberAdd(&discordgo.Member{GuildID: "g", User: &discordgo.User{ID: "111"}, Nick: "Vix"}))

	in := ToInbound(s, &discordgo.Message{ID: "m", GuildID: "g", ChannelID: "c", Content: "hi vix", Author: &discordgo.User{ID: "222", Username: "alice"}})
	assert.Equal(t, []string{"vixbot", "Vix"}, in.BotNames)

	dm := ToInbound(s, &discordgo.Message{ID: "m", ChannelID: "dm", Content: "hi", Author: &discordgo.User{ID: "222", Username: "alice"}})
	assert.Equal(t, []string{"vixbot"}, dm.BotNames, "no server, no nickname")
	assert.Empty(t, ToInbound(nil, &discordgo.Message{ID: "m"}).BotNames, "no session, no names")
	elsewhere := ToInbound(s, &discordgo.Message{ID: "m", GuildID: "other", ChannelID: "c", Content: "hi", Author: &discordgo.User{ID: "222", Username: "alice"}})
	assert.Equal(t, []string{"vixbot"}, elsewhere.BotNames, "no member in the state cache, no nickname")
}

func TestARenamedBotNoLongerGoesByItsOldUsername(t *testing.T) {
	s := &discordgo.Session{State: discordgo.NewState()}
	s.State.User = &discordgo.User{ID: "111", Username: "vixbot"}
	m := &discordgo.Message{ID: "m", ChannelID: "c", Content: "hi", Author: &discordgo.User{ID: "222", Username: "alice"}}

	recordBotUser(s.State, &discordgo.User{ID: "222", Username: "alice"})
	assert.Equal(t, []string{"vixbot"}, ToInbound(s, m).BotNames, "another user's change is not the bot's")
	recordBotUser(s.State, &discordgo.User{ID: "111", Username: "echo"})
	assert.Equal(t, []string{"echo"}, ToInbound(s, m).BotNames)
}

// Run with -race: a nickname change updates the cached member in place while messages are read.
func TestReadingTheNicknameDoesNotRaceANicknameChange(t *testing.T) {
	s := &discordgo.Session{State: discordgo.NewState()}
	s.State.User = &discordgo.User{ID: "111", Username: "vixbot"}
	require.NoError(t, s.State.GuildAdd(&discordgo.Guild{ID: "g"}))
	require.NoError(t, s.State.MemberAdd(&discordgo.Member{GuildID: "g", User: &discordgo.User{ID: "111"}, Nick: "Vix"}))

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 200 {
			_ = s.State.MemberAdd(&discordgo.Member{GuildID: "g", User: &discordgo.User{ID: "111"}, Nick: fmt.Sprint("Vix", i)})
		}
	}()
	for range 200 {
		in := ToInbound(s, &discordgo.Message{ID: "m", GuildID: "g", ChannelID: "c", Content: "hi", Author: &discordgo.User{ID: "222", Username: "alice"}})
		require.Len(t, in.BotNames, 2)
	}
	<-done
}

func TestToInboundMarksDirectMessages(t *testing.T) {
	dm := ToInbound(nil, &discordgo.Message{ID: "m", ChannelID: "dm", Content: "hi", Author: &discordgo.User{ID: "222", Username: "alice"}})
	assert.True(t, dm.DirectMessage, "a message without a server is a DM")
	server := ToInbound(nil, &discordgo.Message{ID: "m", GuildID: "g", ChannelID: "c", Content: "hi", Author: &discordgo.User{ID: "222", Username: "alice"}})
	assert.False(t, server.DirectMessage)
}

func TestOnlyWrittenMessagesAreAnswerableInADM(t *testing.T) {
	assert.True(t, Answerable(&discordgo.Message{Type: discordgo.MessageTypeDefault}))
	assert.True(t, Answerable(&discordgo.Message{Type: discordgo.MessageTypeReply}))
	assert.False(t, Answerable(&discordgo.Message{Type: discordgo.MessageTypeChannelPinnedMessage}), "a pin in a DM is not a message to answer")
	assert.False(t, Answerable(&discordgo.Message{Type: discordgo.MessageTypeCall}))
	assert.True(t, Answerable(&discordgo.Message{GuildID: "g", Type: discordgo.MessageTypeChannelPinnedMessage}), "server messages are unchanged")
}

func TestToInboundCarriesAttachments(t *testing.T) {
	m := &discordgo.Message{
		ID: "m", ChannelID: "c", Content: "<@111> look",
		Attachments: []*discordgo.MessageAttachment{
			{Filename: "cat.png", ContentType: "image/png", URL: "https://cdn.discordapp.com/a/cat.png", Size: 1234},
			{Filename: "nourl.png"}, // nothing to fetch
			nil,
		},
	}

	in := ToInbound(nil, m)

	assert.Equal(t, []discordrelay.Attachment{
		{Filename: "cat.png", ContentType: "image/png", URL: "https://cdn.discordapp.com/a/cat.png", Size: 1234},
	}, in.Attachments)
}

func TestToInboundCarriesTheBoundChannelsCurrentName(t *testing.T) {
	state := discordgo.NewState()
	require.NoError(t, state.GuildAdd(&discordgo.Guild{ID: "g"}))
	require.NoError(t, state.ChannelAdd(&discordgo.Channel{ID: "c", GuildID: "g", Name: "lounge", Type: discordgo.ChannelTypeGuildText}))
	require.NoError(t, state.ChannelAdd(&discordgo.Channel{ID: "th", GuildID: "g", ParentID: "c", Name: "a thread", Type: discordgo.ChannelTypeGuildPublicThread}))
	s := &discordgo.Session{State: state}

	tests := map[string]struct {
		channel    string
		wantParent string
	}{
		"in the channel":  {channel: "c"},
		"in its thread":   {channel: "th", wantParent: "c"},
		"unknown channel": {channel: "x"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			in := ToInbound(s, &discordgo.Message{ID: "m", GuildID: "g", ChannelID: tt.channel})
			assert.Equal(t, tt.wantParent, in.ParentChannelID)
			if tt.channel == "x" {
				assert.Empty(t, in.BindingChannelName)
			} else {
				assert.Equal(t, "lounge", in.BindingChannelName, "the bound channel's name, not the thread's")
			}
		})
	}
}
