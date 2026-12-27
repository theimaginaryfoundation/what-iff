package modeltypes

import "time"

// BrowserActivity is what the agent last did in a shared browser (ADR 0x066), shown over the live
// view. X and Y are page viewport coordinates, set when Point is.
type BrowserActivity struct {
	Label string    `json:"label"`
	Point bool      `json:"point,omitempty"`
	X     float64   `json:"x,omitempty"`
	Y     float64   `json:"y,omitempty"`
	At    time.Time `json:"at"`
}
