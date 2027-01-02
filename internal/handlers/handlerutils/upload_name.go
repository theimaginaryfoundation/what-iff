package handlerutils

import (
	"path/filepath"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/utils"
)

// UploadName is the name to store an upload under: the title the person gave it, or the name of the
// file when they gave none. The name always ends in the file's type, which is what a download goes by:
// "v1.2 notes" and "notes.jpg" both become "….png" for a PNG. A title that looks like a path keeps only
// its last part.
func UploadName(fileName, title string) string {
	if title == "" {
		return fileName
	}
	title = strings.TrimSpace(filepath.Base(title))
	if title == "" {
		return fileName
	}
	ext, titleExt := filepath.Ext(fileName), filepath.Ext(title)
	if strings.EqualFold(titleExt, ext) {
		return title
	}
	if titleType, err := utils.GetFileType(title); err == nil {
		if fileType, err := utils.GetFileType(fileName); err == nil && fileType.ContentType == titleType.ContentType {
			return title
		}
		title = strings.TrimSuffix(title, titleExt)
	}
	return title + ext
}
