package tools

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// SetupConnectorToolSpec proposes setup, not a credential or a connector mutation.
// Only the interactive web client can perform the existing connector API operations.
var SetupConnectorToolSpec = FunctionToolSpec{
	Name:        "setup_connector",
	Description: "When the user asks to connect an external service, identify its official remote MCP endpoint (verify it using provider documentation or ask the user), then show the connector setup card. This does not install anything. The user reviews, creates, authenticates and attaches it themselves. Never ask for or include tokens, secrets, API keys or credentials. Do not guess an endpoint. Do not repeat the proposal after cancellation. Newly attached tools may become available on the next turn.",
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
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return models.AgentPromptPayload{}, fmt.Errorf("invalid connector proposal: %w", err)
	}
	name := strings.TrimSpace(args.Name)
	description := strings.TrimSpace(args.Description)
	endpoint := strings.TrimSpace(args.ServerURL)
	u, err := url.Parse(endpoint)
	if name == "" || len(name) > 100 || description == "" || len(description) > 500 {
		return models.AgentPromptPayload{}, fmt.Errorf("provide a connector name and short description")
	}
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || len(endpoint) > 2048 {
		return models.AgentPromptPayload{}, fmt.Errorf("provide a public HTTPS MCP endpoint without credentials, query or fragment")
	}
	return models.AgentPromptPayload{
		Kind: models.AgentPromptKindConnectorSetup, Title: name, Message: description, URL: endpoint,
	}, nil
}
