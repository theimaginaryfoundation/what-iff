package discordplugin

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/theimaginaryfoundation/what-iff/internal/plugins"
	"github.com/theimaginaryfoundation/what-iff/internal/relaykit"
	"go.uber.org/zap"
)

// The switch takes the values the other relays' switches take.
func TestTheGatewayLeadsWithoutALockWhenToldTo(t *testing.T) {
	for v, want := range map[string]relaykit.Locker{
		"true": relaykit.SingleInstanceLocker{},
		"1":    relaykit.SingleInstanceLocker{},
		"on":   relaykit.SingleInstanceLocker{},
		"True": relaykit.SingleInstanceLocker{},
		"":     relaykit.AdvisoryLocker{Key: 80920032},
		"off":  relaykit.AdvisoryLocker{Key: 80920032},
	} {
		t.Setenv("DISCORD_GATEWAY_SINGLE_INSTANCE", v)
		assert.Equal(t, want, newOutside(plugins.Deps{}, zap.NewNop()).locker, "%q", v)
	}
}
