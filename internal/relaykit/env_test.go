package relaykit

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
)

func TestEnvFlag(t *testing.T) {
	for v, want := range map[string]bool{
		"true": true, " TRUE ": true, "1": true, "on": true,
		"": false, "false": false, "0": false, "off": false, "yes": false,
	} {
		t.Setenv("TEST_RELAY_SWITCH", v)
		assert.Equal(t, want, EnvFlag("TEST_RELAY_SWITCH"), "%q", v)
	}
}

func TestLockerFromEnv(t *testing.T) {
	for _, tt := range []struct {
		name, single, key string
		want              Locker
	}{
		{name: "unset", want: AdvisoryLocker{Key: 7}},
		{name: "another key", key: " 42 ", want: AdvisoryLocker{Key: 42}},
		{name: "a key that is no number", key: "nope", want: AdvisoryLocker{Key: 7}},
		{name: "one process", single: "true", key: "42", want: SingleInstanceLocker{}},
	} {
		t.Setenv("TEST_GATEWAY_SINGLE_INSTANCE", tt.single)
		t.Setenv("TEST_GATEWAY_LOCK_KEY", tt.key)
		assert.Equal(t, tt.want, LockerFromEnv("TEST_GATEWAY", nil, 7, zap.NewNop()), tt.name)
	}
}
