package attemptlimit

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLimiterCountsEachKeyInItsOwnWindow(t *testing.T) {
	l := New(2, time.Minute)
	now := time.Now()
	l.Now = func() time.Time { return now }
	allowed := func(key string) bool {
		_, ok := l.Take(key)
		return ok
	}

	require.True(t, allowed("a"))
	now = now.Add(20 * time.Second)
	require.True(t, allowed("a"))
	wait, ok := l.Take("a")
	require.False(t, ok)
	require.Equal(t, 40*time.Second, wait, "the window starts with the first attempt")
	require.True(t, allowed("b"))

	l.GiveBack("a")
	require.True(t, allowed("a"), "one that did not count makes room for another")
	require.False(t, allowed("a"))

	now = now.Add(40 * time.Second)
	require.True(t, allowed("a"))
}

func TestLimiterMemoryIsBounded(t *testing.T) {
	l := New(1, time.Minute)
	for i := range maxTrackedKeys + 100 {
		l.Take(fmt.Sprint(i))
	}
	require.LessOrEqual(t, len(l.windows), maxTrackedKeys)
}
