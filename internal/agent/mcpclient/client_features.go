package mcpclient

import (
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// ClientFeatures is what a turn can actually do with what a server sends back, and so what the
// client may claim in initialize (ADR 0x042 §4). A capability is a promise: a server that sees
// elicitation or the MCP Apps extension may hand work to a form or a view instead of doing it,
// so claiming one nobody will show makes the work silently not happen.
type ClientFeatures struct {
	// Elicitation: someone can answer a server's form or link request during a tool call.
	Elicitation bool
	// Views: an MCP App's ui:// view returned by a tool will be shown to someone.
	Views bool
}

// AttendedFeatures is a turn a person is watching and can answer (a web chat turn).
var AttendedFeatures = ClientFeatures{Elicitation: true, Views: true}

// featuresKey holds the turn's features in its SessionState. Other keys are a server's id or URL,
// optionally after a "name:" prefix, so this name cannot collide with one.
const featuresKey = "client-features"

// SetClientFeatures records what this turn can do, before any session is opened with it. The zero
// value (and a SessionState never given features) is an unattended turn: nothing is claimed.
// On a nil SessionState it records nothing, and that state also counts as unattended. This is
// deliberate: callers pass nil for unattended work (subagent discovery), so a missing state fails
// closed to claiming nothing rather than claiming what no one can honour.
// Changing the features of a SessionState that already holds sessions forgets them, so no session
// keeps capabilities it was initialized with that no longer hold.
func (s SessionState) SetClientFeatures(f ClientFeatures) {
	if s == nil {
		return
	}
	encoded := f.encode()
	if s[featuresKey] == encoded {
		return
	}
	for k := range s {
		delete(s, k)
	}
	s[featuresKey] = encoded
}

// ClientFeatures is what SetClientFeatures recorded (the zero value when nothing was).
func (s SessionState) ClientFeatures() ClientFeatures {
	if s == nil {
		return ClientFeatures{}
	}
	var f ClientFeatures
	for _, token := range strings.Split(s[featuresKey], ",") {
		switch token {
		case featureElicitation:
			f.Elicitation = true
		case featureViews:
			f.Views = true
		}
	}
	return f
}

// Feature tokens in the encoding, matched exactly.
const (
	featureElicitation = "elicitation"
	featureViews       = "views"
)

func (f ClientFeatures) encode() string {
	var parts []string
	if f.Elicitation {
		parts = append(parts, featureElicitation)
	}
	if f.Views {
		parts = append(parts, featureViews)
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ",")
}

// serverFeatures is what a turn claims to one connector: the turn's features, without views when
// the connector's owner turned them off (ADR 0x05A §3).
func serverFeatures(server *models.MCPServer, sessions SessionState) ClientFeatures {
	f := sessions.ClientFeatures()
	if server != nil && server.ViewsDisabled {
		f.Views = false
	}
	return f
}

// clientCapabilities is what the client tells servers it supports in initialize: elicitation in
// both modes when someone can answer, and the MCP Apps extension (ui:// HTML resources rendered
// in the chat) when a view will be shown. An unattended turn claims neither.
func clientCapabilities(f ClientFeatures) map[string]any {
	caps := map[string]any{}
	if f.Elicitation {
		caps["elicitation"] = map[string]any{
			"form": map[string]any{},
			"url":  map[string]any{},
		}
	}
	if f.Views {
		caps["extensions"] = map[string]any{
			MCPAppsExtension: map[string]any{
				"mimeTypes": []string{MCPAppMIMEType},
			},
		}
	}
	return caps
}
