package handlerutils

import (
	"strconv"
	"strings"
)

func ParseIntParam(v string, d int) int {
	if strings.TrimSpace(v) == "" {
		return d
	}

	i, err := strconv.Atoi(v)
	if err != nil {
		return d
	}

	return i
}

// ClampIntParam parses v as an integer (returning d when blank or non-numeric)
// and clamps the result to [min, max]. Use this for query parameters like
// "limit" where unbounded values would cause excessive DB load.
func ClampIntParam(v string, d, min, max int) int {
	n := ParseIntParam(v, d)
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}

// MaxPageSize is the most rows one page of a list returns. The app asks for up to 200.
const MaxPageSize = 200

// MaxPage keeps a page's offset (page times page size) in range.
const MaxPage = 10_000_000

// PageParam reads a 1-based page number: 1 when it is missing, not a number or below 1.
func PageParam(v string) int {
	return ClampIntParam(v, 1, 1, MaxPage)
}

// PageSizeParam reads a page size: def when it is missing, not a number or below 1, and at most
// limit, so one request can't load every row an account has.
func PageSizeParam(v string, def, limit int) int {
	n := ParseIntParam(v, def)
	if n < 1 {
		return def
	}
	return min(n, limit)
}
