package handlerutils

import (
	"path/filepath"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/utils"
)

// UploadName is the name to store an upload under: the title the person gave it, or the name of the
// file when they gave none. A title without a known file extension gets the file's, so "v1.2
// notes" stays recognisable as a PNG. One that looks like a path keeps only its last part.
func UploadName(fileName, title string) string {
	if title == "" {
		return fileName
	}
	title = strings.TrimSpace(filepath.Base(title))
	if title == "" {
		return fileName
	}
	if _, err := utils.GetFileType(title); err == nil {
		return title
	}
	ext := filepath.Ext(fileName)
	if strings.EqualFold(filepath.Ext(title), ext) {
		return title
	}
	return title + ext
}
