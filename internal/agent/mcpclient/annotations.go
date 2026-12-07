package mcpclient

// toolAnnotations are the hints a server gives about a tool (MCP tools/list). They are hints,
// not guarantees, so the client only ever uses them to restrict (ADR 0x061 §1).
type toolAnnotations struct {
	ReadOnlyHint    *bool `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool `json:"destructiveHint,omitempty"`
}

// readOnly is readOnlyHint, false when unset (the spec's default).
func (a *toolAnnotations) readOnly() bool {
	return a != nil && a.ReadOnlyHint != nil && *a.ReadOnlyHint
}

// nonDestructive is destructiveHint false, said explicitly: unset means destructive.
func (a *toolAnnotations) nonDestructive() bool {
	return a != nil && a.DestructiveHint != nil && !*a.DestructiveHint
}
