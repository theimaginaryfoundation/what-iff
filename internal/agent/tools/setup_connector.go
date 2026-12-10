package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// SetupConnectorToolSpec proposes setup, not a credential or a connector mutation.
// Only the interactive web client can perform the existing connector API operations.
var SetupConnectorToolSpec = FunctionToolSpec{
	Name:        "setup_connector",
	Description: "When the user asks to connect an external service, identify its official remote MCP endpoint (verify it using provider documentation or ask the user), then show the connector setup card. This does not install anything. The user reviews, creates, authenticates and attaches it themselves. Never ask for or include tokens, secrets, API keys or credentials. Do not guess an endpoint. After cancellation, do not repeat the proposal unless the user explicitly requests setup again. Newly attached tools and enable_connectors are deferred until the next turn.",
	Properties: map[string]interface{}{
		"name": map[string]interface{}{
			"type": "string", "description": "Service or connector name.",
		},
		"description": map[string]interface{}{
			"type": "string", "description": "Short description of the tools the service offers; no credentials.",
		},
		"server_url": map[string]interface{}{
			"type": "string", "description": "Official public HTTPS MCP server endpoint, without credentials, query or fragment.",
		},
	},
	Required: []string{"name", "description", "server_url"},
}

// ParseSetupConnectorArgs only validates the proposal's shape. The existing MCP API
// independently validates all network addresses before discovery or creation.
func ParseSetupConnectorArgs(raw []byte) (models.AgentPromptPayload, error) {
	var args struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		ServerURL   string `json:"server_url"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		// Do not reflect unknown property names or raw input: either may contain secrets.
		if strings.HasPrefix(err.Error(), "json: unknown field ") {
			return models.AgentPromptPayload{}, fmt.Errorf("connector proposal contains unexpected fields; use only name, description and server_url")
		}
		return models.AgentPromptPayload{}, fmt.Errorf("connector proposal must be a valid JSON object with string fields")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return models.AgentPromptPayload{}, fmt.Errorf("connector proposal must contain exactly one JSON object")
	}
	name := strings.TrimSpace(args.Name)
	description := strings.TrimSpace(args.Description)
	endpoint := strings.TrimSpace(args.ServerURL)
	u, err := url.Parse(endpoint)
	// len on a decoded Go string counts UTF-8 bytes, not runes; these limits bound stored payload size.
	switch {
	case name == "":
		return models.AgentPromptPayload{}, fmt.Errorf("connector name is required")
	case len(name) > 100:
		return models.AgentPromptPayload{}, fmt.Errorf("connector name exceeds 100 bytes")
	case description == "":
		return models.AgentPromptPayload{}, fmt.Errorf("connector description is required")
	case len(description) > 500:
		return models.AgentPromptPayload{}, fmt.Errorf("connector description exceeds 500 bytes")
	case len(endpoint) > 2048:
		return models.AgentPromptPayload{}, fmt.Errorf("connector URL exceeds 2048 bytes")
	}
	switch {
	case err != nil || u.Hostname() == "":
		return models.AgentPromptPayload{}, fmt.Errorf("connector URL must be a valid absolute URL with a hostname")
	case u.Scheme != "https":
		return models.AgentPromptPayload{}, fmt.Errorf("connector URL must use HTTPS")
	case u.User != nil:
		return models.AgentPromptPayload{}, fmt.Errorf("connector URL must not contain credentials")
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		return models.AgentPromptPayload{}, fmt.Errorf("connector URL must not contain a query or fragment")
	}
	// Normalize only the host's case. Keep the parsed path's case, existing valid
	// escaping and trailing slash: providers can route these differently.
	u.Host = strings.ToLower(u.Host)
	return models.AgentPromptPayload{
		Kind: models.AgentPromptKindConnectorSetup, Title: name, Message: description, URL: u.String(),
	}, nil
}
