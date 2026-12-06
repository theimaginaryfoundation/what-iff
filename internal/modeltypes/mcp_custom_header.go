package modeltypes

// MCPCustomHeader is one extra HTTP header an MCP connector sends on every request to its
// server (ADR 0x05A §4), for servers that authenticate with something other than
// Authorization (X-API-Key, for example). Values are secrets: stored encrypted, decrypted only
// for use, and never returned by the API.
type MCPCustomHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}
