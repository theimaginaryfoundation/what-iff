package mcpserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// applyConnectorSettings applies an update's connector settings (ADR 0x061) to updated; a
// setting left out of the request keeps current's value, except that custom header values don't
// follow the connector to another server URL (updated has the new one).
func applyConnectorSettings(updated, current *models.MCPServer, unattendedWrites *string, viewsDisabled *bool, rawHeaders json.RawMessage) error {
	if unattendedWrites != nil {
		v, err := models.ParseMCPUnattendedWrites(*unattendedWrites)
		if err != nil {
			return err
		}
		updated.UnattendedWrites = v
	}
	if viewsDisabled != nil {
		updated.ViewsDisabled = *viewsDisabled
	}
	moved := addressMoved(current.ServerURL, updated.ServerURL)
	if rawHeaders == nil {
		if moved && len(current.CustomHeaders) > 0 {
			return errHeadersOfOldAddress
		}
		return nil
	}
	var input []models.MCPCustomHeaderInput
	if trimmed := bytes.TrimSpace(rawHeaders); !bytes.Equal(trimmed, []byte("null")) {
		if err := json.Unmarshal(trimmed, &input); err != nil {
			return fmt.Errorf("%w: custom_headers must be a list of {name, value}", models.ErrMCPConnectorSettings)
		}
	}
	if moved && slices.ContainsFunc(input, func(h models.MCPCustomHeaderInput) bool { return h.Value == nil }) {
		return errHeadersOfOldAddress
	}
	headers, err := models.ResolveMCPCustomHeaders(input, current.CustomHeaders)
	if err != nil {
		return err
	}
	updated.CustomHeaders = headers
	updated.CustomHeaderNames = models.MCPCustomHeaderNames(headers)
	return nil
}

// connectionTestHeaders is what a connection test sends: the form's list when it sent one, a
// missing value taken from saved; otherwise saved as is. saved is empty when the test may not
// use the saved values (no connector, or a different server URL). A missing value is accepted
// only when saved holds that name, so a test against another URL can never reuse a saved value:
// the input is refused instead.
func connectionTestHeaders(input *[]models.MCPCustomHeaderInput, saved []modeltypes.MCPCustomHeader) ([]modeltypes.MCPCustomHeader, error) {
	if input == nil {
		return saved, nil
	}
	return models.ResolveMCPCustomHeaders(*input, saved)
}
