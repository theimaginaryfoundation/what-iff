package utils

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var quotedExt = regexp.MustCompile(`'(\.\w+)'`)

// The web app refuses a file before sending it, from a list of its own. A type missing there cannot
// be uploaded from the app although the API takes it.
func TestWebAppOffersTheUploadTypesTheAPITakes(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile("../../web/app/src/app/features/chat/chat.constants.ts")
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("the web app is not in this checkout")
	}
	require.NoError(t, err)
	_, list, found := strings.Cut(string(src), "ALLOWED_UPLOAD_EXTENSIONS = [")
	require.True(t, found)
	list, _, _ = strings.Cut(list, "]")
	var web []string
	for _, m := range quotedExt.FindAllStringSubmatch(list, -1) {
		if m[1] != ".vsdx" { // converted to .drawio before it is uploaded
			web = append(web, m[1])
		}
	}
	require.ElementsMatch(t, slices.Collect(maps.Keys(fileTypes)), web)
}
