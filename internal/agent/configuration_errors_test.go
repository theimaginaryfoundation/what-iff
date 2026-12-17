package agent

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestConfigurationFailureLogsSafePhase(t *testing.T) {
	for _, tc := range []struct {
		phase, want string
	}{
		{"begin", "begin"},
		{"lookup", "lookup"},
		{"write", "write"},
		{"readback", "readback"},
		{"commit", "commit"},
		{"private-phase-text", "unknown"},
	} {
		t.Run(tc.phase, func(t *testing.T) {
			core, logs := observer.New(zap.WarnLevel)
			a := &Agent{logger: zap.New(core)}
			err := fmt.Errorf("private wrapper: %w", &datastore.AgentConfigurationStorageError{
				Phase: datastore.AgentConfigurationStoragePhase(tc.phase),
				Cause: errors.New("private-driver-text"),
			})
			a.logConfigurationFailure(err)
			entries := logs.All()
			require.Len(t, entries, 1)
			fields := entries[0].ContextMap()
			require.Equal(t, tc.want, fields["storage_phase"])
			require.Contains(t, fields, "error_type")
			require.Len(t, fields, 2)
			require.NotContains(t, fmt.Sprint(entries), "private-driver-text")
			require.NotContains(t, fmt.Sprint(entries), "private wrapper")
		})
	}
}

func TestConfigurationSaveErrorPhaseClassification(t *testing.T) {
	a := &Agent{}
	for _, tc := range []struct {
		phase datastore.AgentConfigurationStoragePhase
		safe  bool
	}{
		{datastore.AgentConfigurationPhaseBegin, true},
		{datastore.AgentConfigurationPhaseLookup, true},
		{datastore.AgentConfigurationPhaseWrite, true},
		{datastore.AgentConfigurationPhaseReadback, true},
		{datastore.AgentConfigurationPhaseCommit, false},
		{"private-unknown", false},
	} {
		t.Run(string(tc.phase), func(t *testing.T) {
			err := &datastore.AgentConfigurationStorageError{Phase: tc.phase, Cause: errors.New("private-driver-text")}
			got := a.configurationSaveError(err).Error()
			if tc.safe {
				require.Contains(t, got, "nothing was written")
			} else {
				require.Contains(t, got, "could not confirm")
			}
			require.NotContains(t, got, "private")
			require.NotContains(t, err.Error(), "private")
		})
	}
}
