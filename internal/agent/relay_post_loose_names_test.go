package agent

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// People and models name a channel loosely ("Product Launch" for #product-launch) wherever it is, so
// every relay's tool finds it, and still refuses a loose name two channels share (what-iff#353).
func TestRelayPost_FindsALooselyNamedChannel(t *testing.T) {
	ctx := context.Background()
	allowSlack(t, true)
	allowBuzz(t, true)
	slack := &fakeSlackToolStore{bindings: []models.SlackBinding{slackBinding("Acme", "product-launch"), slackBinding("Acme", "team_a"), slackBinding("Acme", "team-a")}}
	buzz := &fakeBuzzToolStore{bindings: []models.BuzzBinding{buzzBinding("Acme", "product-launch"), buzzBinding("Acme", "team_a"), buzzBinding("Acme", "team-a")}}
	discord := &fakeDiscordToolStore{bindings: []models.DiscordBinding{binding("Acme", "product-launch"), binding("Acme", "team_a"), binding("Acme", "team-a")}}
	for name, tool := range map[string]struct {
		resolve func(input string) (relayPostTarget, error)
		launch  uuid.UUID
	}{
		slackPostToolName: {func(in string) (relayPostTarget, error) { return resolveSlackPost(ctx, slack, testChat(), []byte(in)) }, slack.bindings[0].ID},
		buzzPostToolName:  {func(in string) (relayPostTarget, error) { return resolveBuzzPost(ctx, buzz, testChat(), []byte(in)) }, buzz.bindings[0].ID},
		discordPostToolName: {func(in string) (relayPostTarget, error) {
			return resolveDiscordPost(ctx, discord, testChat(), []byte(in))
		}, discord.bindings[0].ID},
	} {
		t.Run(name, func(t *testing.T) {
			for _, input := range []string{`{"channel":"Product Launch"}`, `{"channel":"Product-Launch!"}`, `{"channel":"acme/product launch"}`} {
				target, err := tool.resolve(input)
				require.NoError(t, err, input)
				assert.Equal(t, tool.launch, target.bindingID, input)
			}
			_, err := tool.resolve(`{"channel":"Team A"}`)
			assert.ErrorContains(t, err, "more than one")
			_, err = tool.resolve(`{"channel":"other/product launch"}`)
			assert.ErrorContains(t, err, "unknown channel")
		})
	}
}
