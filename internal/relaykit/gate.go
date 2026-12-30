package relaykit

import (
	"errors"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// RelayThreadOpenWithoutAcknowledgement reports whether a thread may be driven from another
// chat service without the owner's acknowledgement: only a sandboxed one that is on its own.
// Anything else can read the owner's account (their name, memories, other conversations, files,
// scratchpad) on behalf of whoever may tag the persona, and a thread in a shared sandbox can read and
// change the notes the owner's other threads there go by (ADR 0x069).
func RelayThreadOpenWithoutAcknowledgement(chat *models.Chat) bool {
	return chat.IsSandboxed() && !chat.SharesSandbox()
}

const (
	sharedSandboxBindMsg = "That thread is in a shared sandbox, so anyone allowed to mention the persona could read and change " +
		"the scratchpad its other threads use. Connect a sandboxed thread of its own, or confirm with allow_unrestricted."
	// pausedPrefix starts every warning ThreadOpen records, whatever version of the wording it was written with.
	pausedPrefix         = "Paused: this thread is "
	sharedSandboxWarning = pausedPrefix + "in a shared sandbox, so mentions are not answered. " +
		"Connect a sandboxed thread of its own, or acknowledge that anyone allowed to mention the persona may read and change " +
		"the scratchpad the sandbox's threads share."
)

// UnacknowledgedBindMsg is the 400 for binding chat without the acknowledgement it needs: notSandboxed,
// the service's own wording, or what a shared sandbox means.
func UnacknowledgedBindMsg(chat *models.Chat, notSandboxed string) string {
	if chat.SharesSandbox() {
		return sharedSandboxBindMsg
	}
	return notSandboxed
}

// Gate is one binding's bound thread, as ThreadOpen needs it, with the callbacks that record
// what it decides on the binding.
type Gate struct {
	// Chat is the bound thread as read just now, or ChatErr why it could not be read.
	Chat    *models.Chat
	ChatErr error
	// PersonaErr is why the persona the bot, app or identity answers as could not be read, nil when
	// it exists.
	PersonaErr error
	// Acknowledged is the binding's stored "not sandboxed is fine" acknowledgement.
	Acknowledged bool
	// Broken is whether the binding is already marked broken; LastError its recorded error.
	Broken    bool
	LastError *string
	// Warning is recorded on the binding while tags are dropped because the thread is not
	// sandboxed (a thread in a shared sandbox gets its own wording). It starts with pausedPrefix, by
	// which it is found and cleared later. DeletedError is recorded when the thread no longer exists.
	Warning      string
	DeletedError string

	// MarkBroken marks the binding broken with a reason.
	MarkBroken func(reason string)
	// SetLastError records (or with "" clears) the binding's error, keeping its status.
	SetLastError func(msg string)
	// Withdraw clears the binding's acknowledgement.
	Withdraw func()
}

// ThreadOpen is the relays' fail-closed check that a bound thread may be driven from outside:
// it must be sandboxed on its own, or the owner must have acknowledged the binding. The thread's CURRENT
// sandbox flag is used (it can be switched off in the app after binding), and any doubt
// (thread or persona missing, lookup failing) means closed.
//
// The persona must exist too: a thread without one is answered by the owner's default persona,
// under the deleted one's name.
//
// It also keeps the binding's record honest: a deleted thread or persona marks the binding
// broken; a thread that needs no acknowledgement withdraws a stale one, so switching the sandbox off
// later pauses the binding instead of silently re-opening it (datastore.UpdateChat withdraws the one
// given for a shared sandbox when the thread leaves it); and a thread that needs one it doesn't have
// records why (nothing is posted to the channel).
func ThreadOpen(g Gate) bool {
	if g.ChatErr != nil || g.Chat == nil {
		if errors.Is(g.ChatErr, datastore.ErrChatNotFound) && !g.Broken && g.MarkBroken != nil {
			g.MarkBroken(g.DeletedError)
		}
		return false
	}
	if g.PersonaErr != nil {
		if errors.Is(g.PersonaErr, datastore.ErrPersonalityNotFound) && !g.Broken && g.MarkBroken != nil {
			g.MarkBroken(datastore.PersonaDeletedError)
		}
		return false
	}
	warning := g.Warning
	if g.Chat.SharesSandbox() {
		warning = sharedSandboxWarning
	}
	clearWarning := func() {
		if g.LastError != nil && strings.HasPrefix(*g.LastError, pausedPrefix) && g.SetLastError != nil {
			g.SetLastError("")
		}
	}
	if RelayThreadOpenWithoutAcknowledgement(g.Chat) {
		clearWarning()
		if g.Acknowledged && g.Withdraw != nil {
			g.Withdraw()
		}
		return true
	}
	if g.Acknowledged {
		clearWarning()
		return true
	}
	if (g.LastError == nil || *g.LastError != warning) && g.SetLastError != nil {
		g.SetLastError(warning)
	}
	return false
}
