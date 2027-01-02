package handlerutils

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUploadName(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ fileName, title, want string }{
		{"IMG_1.png", "", "IMG_1.png"},
		{"IMG_1.png", "sunset", "sunset.png"},
		{"IMG_1.png", "sunset.png", "sunset.png"},
		{"IMG_1.jpg", "sunset.jpeg", "sunset.jpeg"},
		{"IMG_1.png", "trips/sunset", "sunset.png"},
		{"IMG_1.png", "v1.2 notes", "v1.2 notes.png"},
		{"IMG_1.png", "sunset.PNG", "sunset.PNG"},
		{"IMG_1.png", "sunset.jpg", "sunset.png"},
		{"IMG_1.jpg", "sunset.v2.png", "sunset.v2.jpg"},
		{"data.xyz", "table.xyz", "table.xyz"},
		{"LICENSE", "terms", "terms"},
	} {
		require.Equal(t, tc.want, UploadName(tc.fileName, tc.title), "%q titled %q", tc.fileName, tc.title)
	}
}
