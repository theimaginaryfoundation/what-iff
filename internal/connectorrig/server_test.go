package connectorrig

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The rig's own ground: a real turn typed in the app is answered by the scripted model, and the
// reply is saved.
func TestATurnTypedInTheAppIsAnswered(t *testing.T) {
	w := NewWorld(t)
	w.Model.On("hello rig").Say("Hello, owner.")
	thread := w.CreateThread(w.CreatePersona("Vix"))

	w.Type(thread, "hello rig")

	Eventually(t, "the saved reply", func() bool { return len(w.Replies(thread)) == 1 })
	require.Equal(t, "Hello, owner.", w.Replies(thread)[0])
	require.Len(t, w.Model.Prompts(), 1)
}
