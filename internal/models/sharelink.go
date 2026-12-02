package models

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// ShareLink is a public link to one of the user's files, as its owner sees it (ADR 0x051).
type ShareLink struct {
	// Key is the link's own part: the share site's /s/<key>.
	Key    string    `json:"key"`
	FileID uuid.UUID `json:"file_id"`
	// FileName and Folder are the shared file's now.
	FileName string `json:"file_name"`
	Folder   string `json:"folder,omitempty"`
	FileType string `json:"file_type"`
	// WebApp is true when the link shares the page's folder as a web app (it was made as one, and
	// the file is still a page in a folder); Folder is then the project's root.
	WebApp bool `json:"web_app"`
	// Unavailable is true for a web app whose page moved up or out of the folder it was shared
	// from: visitors are told the link no longer opens it (410), and only a new link shares it.
	Unavailable      bool   `json:"unavailable,omitempty"`
	PasscodeRequired bool   `json:"passcode_required"`
	Passcode         string `json:"passcode,omitempty"`
	// PasscodeUnreadable is true when the stored passcode could not be decrypted (the token key
	// changed): the link still works for nobody, and the owner makes a new passcode or stops it.
	PasscodeUnreadable bool      `json:"passcode_unreadable,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// ShareScope is what sharing a file shares, worked out from the file's original (a chat copy has no
// folder of its own), so the owner is told before sharing (ADR 0x051 §1).
type ShareScope struct {
	FileName string `json:"file_name"`
	// WebApp is true when the file is shared with its folder; Folder is that folder.
	WebApp bool   `json:"web_app"`
	Folder string `json:"folder,omitempty"`
}

// SharedItem is what a share link opens, found by its key (ADR 0x051 §5): never shown as it is to
// a visitor, who sees only what the share site needs.
type SharedItem struct {
	Key     string
	OwnerID uuid.UUID
	File    *FileAttachment
	// PasscodeCiphertext is the encrypted passcode; empty when the link needs none.
	PasscodeCiphertext string
	PasscodeGeneration int
	// RootFolder is the folder a web app was shared from: nothing outside it is served. Empty for
	// a link made for a single file, which never serves more than its file.
	RootFolder string
}

// WebApp reports whether the link serves a web app: it was made as one (it has a RootFolder), and
// its file is still a page in a folder. A link made for a single file stays one wherever its file
// moves and whatever it is renamed to.
func (s *SharedItem) WebApp() bool {
	return LinkSharesWebApp(s.RootFolder, s.File)
}

// InBounds reports whether a web app link's page is still inside the folder it was shared from.
func (s *SharedItem) InBounds() bool {
	return s.File != nil && FolderIsWithin(s.File.Folder, s.RootFolder)
}

// LinkSharesWebApp reports whether a link bound to root serves f as a web app (SharedItem.WebApp).
func LinkSharesWebApp(root string, f *FileAttachment) bool {
	return root != "" && SharesAsWebApp(f)
}

// ErrShareLinkNotFound is returned when a file has no share link, or a key names none.
var ErrShareLinkNotFound = errors.New("share link not found")

// ErrShareNotShareable is returned for a file that cannot be shared (a skill's file).
var ErrShareNotShareable = errors.New("this file cannot be shared")

// SharesAsWebApp reports whether a file is shared as a web app: a web page (IsHTMLFile) in a
// gallery folder (ADR 0x051 §1). A page at the top level is shared as a single file.
func SharesAsWebApp(f *FileAttachment) bool {
	return f != nil && f.Folder != "" && IsHTMLFile(f.Name, f.FileType)
}
