package models

import (
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// BrowserActivity is what the agent last did in a shared browser.
type BrowserActivity = modeltypes.BrowserActivity

// Who may act in a shared browser. BrowserControlAgent does not lock the person out: both act.
// BrowserControlUser stops the agent, looking included.
const (
	BrowserControlAgent = "agent"
	BrowserControlUser  = "user"
)

// BrowserSession is a thread's open shared browser (ADR 0x066). HostSessionID, ContextID and
// TargetID say where it is, so any API instance can attach to it.
type BrowserSession struct {
	ID     uuid.UUID
	UserID uuid.UUID
	ChatID uuid.UUID
	// Host names the browser host that opened it, and only that host can reach it.
	Host          string
	HostSessionID string
	ContextID     string
	// TargetID is the tab in front.
	TargetID string
	// DocumentID is the document the agent last read; element references belong to it.
	DocumentID string
	Control    string
	// ApprovedSites are the sites the person has let agents act on, in this browser or one before it.
	ApprovedSites []string
	Activity      *BrowserActivity
	CreatedAt     time.Time
	LastUsedAt    time.Time
}

// SiteApproved reports whether the person has let the agent act on site.
func (s *BrowserSession) SiteApproved(site string) bool {
	return site != "" && slices.Contains(s.ApprovedSites, site)
}
