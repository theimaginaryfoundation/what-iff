package datastore

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/buzzagent"
	"github.com/theimaginaryfoundation/what-iff/ent/buzzbinding"
	"github.com/theimaginaryfoundation/what-iff/ent/buzzcommunity"
	"github.com/theimaginaryfoundation/what-iff/ent/discordbinding"
	"github.com/theimaginaryfoundation/what-iff/ent/discordbot"
	"github.com/theimaginaryfoundation/what-iff/ent/slackapp"
	"github.com/theimaginaryfoundation/what-iff/ent/slackbinding"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
)

// PersonaDeletedError is recorded on a deleted persona's chat connections, so the app shows why they
// stopped.
const PersonaDeletedError = "The persona was deleted, so it no longer answers here."

// CheckRelayPersona is ErrPersonalityNotFound when the persona a bot, app or identity answers as no
// longer exists. The relays ask before every turn: the owner can resume an account that
// stopRelaysOf paused.
func (d *Datastore) CheckRelayPersona(ctx context.Context, ownerID, personalityID uuid.UUID) error {
	return d.requireOwnedPersonality(ctx, ownerID, personalityID)
}

// stopRelaysOf pauses the Discord bot, Slack apps and Buzz identity of a persona that is being
// deleted, and marks their channels broken. They name the persona by a plain id that no cascade
// follows, and a relay thread without a persona gets the owner's default one: left alone, the bot
// would go on answering under the deleted persona's name as somebody else.
func stopRelaysOf(ctx context.Context, tx *ent.Tx, userID, personalityID uuid.UUID) error {
	bot := discordbot.And(discordbot.PersonalityID(personalityID), discordbot.HasOwnerWith(user.ID(userID)))
	app := slackapp.And(slackapp.PersonalityID(personalityID), slackAppOwnedBy(userID))
	agent := buzzagent.And(buzzagent.PersonalityID(personalityID), buzzAgentOwnedBy(userID))
	for _, update := range []interface{ Exec(context.Context) error }{
		tx.DiscordBinding.Update().Where(discordbinding.HasBotWith(bot)).
			SetStatus(discordbinding.StatusBroken).SetLastError(PersonaDeletedError),
		tx.DiscordBot.Update().Where(bot).
			SetStatus(discordbot.StatusDisabled).SetLastError(PersonaDeletedError),
		tx.SlackBinding.Update().Where(slackbinding.HasAppWith(app)).
			SetStatus(slackbinding.StatusBroken).SetLastError(PersonaDeletedError),
		tx.SlackApp.Update().Where(app).
			SetStatus(slackapp.StatusDisabled).SetLastError(PersonaDeletedError),
		tx.BuzzBinding.Update().Where(buzzbinding.HasCommunityWith(buzzcommunity.HasAgentWith(agent))).
			SetStatus(buzzbinding.StatusBroken).SetLastError(PersonaDeletedError).
			ClearLastEventAt(), // as for any pause (forgetBuzzResume)
		tx.BuzzAgent.Update().Where(agent).
			SetStatus(buzzagent.StatusDisabled).SetLastError(PersonaDeletedError),
	} {
		if err := update.Exec(ctx); err != nil {
			return fmt.Errorf("stop a deleted persona's chat connections: %w", err)
		}
	}
	return nil
}
