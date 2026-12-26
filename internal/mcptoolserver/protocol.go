package mcptoolserver

import (
	"encoding/json"
	"slices"
)

// protocolVersions are the MCP revisions this server answers, newest first. What it uses of the
// protocol (initialize, tools, one JSON response per request) is the same in all of them.
var protocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26"}

const (
	protocolVersionHeader = "MCP-Protocol-Version"

	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternal       = -32603
	// codeRefused is this server's own: the request is well formed but the account or token may not
	// make it (the HTTP status says which).
	codeRefused = -32001
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// isNotification reports whether the client expects no answer: notifications carry no id, and
// neither do responses to requests, which this server never makes.
func (r rpcRequest) isNotification() bool { return len(r.ID) == 0 }

// validID reports whether the id is one JSON-RPC allows in MCP: a string or a number.
func (r rpcRequest) validID() bool {
	var id any
	if json.Unmarshal(r.ID, &id) != nil {
		return false
	}
	switch id.(type) {
	case string, float64:
		return true
	}
	return false
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type implementation struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version"`
}

type initializeResult struct {
	ProtocolVersion string         `json:"protocolVersion"`
	Capabilities    map[string]any `json:"capabilities"`
	ServerInfo      implementation `json:"serverInfo"`
	Instructions    string         `json:"instructions,omitempty"`
}

type toolDefinition struct {
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description"`
	InputSchema map[string]any  `json:"inputSchema"`
	Annotations toolAnnotations `json:"annotations"`
}

// toolAnnotations are sent in full: a hint left out means its default, and the defaults are
// "destructive" and "open world".
type toolAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

type listToolsResult struct {
	Tools []toolDefinition `json:"tools"`
}

type callToolParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type callToolResult struct {
	Content []content `json:"content"`
	IsError bool      `json:"isError"`
}

type content struct {
	Type     string  `json:"type"`
	Text     *string `json:"text,omitempty"`
	Data     string  `json:"data,omitempty"`
	MIMEType string  `json:"mimeType,omitempty"`
}

func textContent(s string) content { return content{Type: "text", Text: &s} }

// negotiateVersion answers the client's version when this server speaks it, and its own newest
// otherwise; the client then decides whether to go on.
func negotiateVersion(requested string) string {
	if slices.Contains(protocolVersions, requested) {
		return requested
	}
	return protocolVersions[0]
}
