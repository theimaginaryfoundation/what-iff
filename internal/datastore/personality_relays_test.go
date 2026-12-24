package datastore

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestDeletingAPersonaStopsItsChatConnectionsOnly(t *testing.T) {
	d := newDiscordFixture(t)
	s := &slackFixture{ds: d.ds, owner: d.owner, persona: d.persona, chat: d.chat}
	z := &buzzFixture{ds: d.ds, owner: d.owner, persona: d.persona, chat: d.chat}
	ctx := context.Background()

	bot, app, agent := d.bot(t), s.app(t, "A1", "T1"), z.agent(t)
	db, sb := d.binding(t, bot.ID, "C1"), s.binding(t, app.ID, "C1")
	zb := z.binding(t, z.community(t, agent.ID).ID, "C1")
	require.NoError(t, d.ds.MarkBuzzBindingEvent(ctx, zb.ID, time.Now()))

	other := &slackFixture{ds: d.ds, owner: d.owner, persona: uuid.New(), chat: d.chat}
	createTestPersonality(t, d.ds, other.persona, d.owner)
	otherApp := other.app(t, "A2", "T1")
	otherBinding := other.binding(t, otherApp.ID, "C1")

	tx, err := d.ds.dbClient.Tx(ctx)
	require.NoError(t, err)
	require.NoError(t, stopRelaysOf(ctx, tx, d.owner, d.persona))
	require.NoError(t, tx.Commit())

	dt, err := d.ds.GetDiscordBindingTarget(ctx, db.ID)
	require.NoError(t, err)
	assert.Equal(t, models.DiscordBotDisabled, dt.Bot.Status)
	assert.Equal(t, models.DiscordBindingBroken, dt.Binding.Status)
	assert.Equal(t, PersonaDeletedError, *dt.Binding.LastError)

	st, err := d.ds.GetSlackBindingTarget(ctx, sb.ID)
	require.NoError(t, err)
	assert.Equal(t, models.SlackAppDisabled, st.App.Status)
	assert.Equal(t, models.SlackBindingBroken, st.Binding.Status)
	assert.Equal(t, PersonaDeletedError, *st.Binding.LastError)

	zt, err := d.ds.GetBuzzBindingTarget(ctx, zb.ID)
	require.NoError(t, err)
	assert.False(t, zt.Live())
	assert.Equal(t, models.BuzzBindingBroken, zt.Binding.Status)
	row, err := d.ds.dbClient.BuzzBinding.Get(ctx, zb.ID)
	require.NoError(t, err)
	assert.Nil(t, row.LastEventAt, "what was missed while it is off is not answered later")

	ot, err := d.ds.GetSlackBindingTarget(ctx, otherBinding.ID)
	require.NoError(t, err)
	assert.True(t, ot.Live(), "another persona's app goes on")
}
