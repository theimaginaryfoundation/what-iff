package handlerutils

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPageParam(t *testing.T) {
	for v, want := range map[string]int{"": 1, "x": 1, "-3": 1, "0": 1, "7": 7, "9223372036854775807": MaxPage} {
		require.Equal(t, want, PageParam(v), v)
	}
}

func TestPageSizeParam(t *testing.T) {
	for v, want := range map[string]int{"": 10, "x": 10, "-1": 10, "0": 10, "1": 1, "200": 200, "201": 200, "100000000": 200} {
		require.Equal(t, want, PageSizeParam(v, 10, MaxPageSize), v)
	}
	require.Equal(t, 500, PageSizeParam("100000000", 10, 500))
}
