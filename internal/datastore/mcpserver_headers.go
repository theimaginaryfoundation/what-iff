package datastore

import (
	"fmt"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
	"go.uber.org/zap"
)

// setConnectorSettings writes the settings of ADR 0x061 (unattended writes, views, custom
// headers) on a create or an update. The server carries the full custom header list with
// plaintext values; every value is encrypted again on each write. Values on a models.MCPServer
// are always plaintext, because reads decrypt them (decryptCustomHeaders), so a server loaded
// with GetMCPServer can be saved back as is without double encryption.
func (d *Datastore) setConnectorSettings(m *ent.MCPServerMutation, server *models.MCPServer) error {
	unattended, err := models.ParseMCPUnattendedWrites(server.UnattendedWrites)
	if err != nil {
		return err
	}
	m.SetUnattendedWrites(unattended)
	m.SetViewsDisabled(server.ViewsDisabled)
	headers, err := d.encryptCustomHeaders(server.CustomHeaders)
	if err != nil {
		d.logger.Error("failed to encrypt mcp custom headers", zap.Error(err))
		return err
	}
	if len(headers) == 0 {
		m.ClearCustomHeaders()
	} else {
		m.SetCustomHeaders(headers)
	}
	return nil
}

// A connector's custom headers (ADR 0x061 §4) are stored with each value encrypted the same way
// as its auth token; names stay readable so the API can list them.

func (d *Datastore) encryptCustomHeaders(headers []modeltypes.MCPCustomHeader) ([]modeltypes.MCPCustomHeader, error) {
	if len(headers) == 0 {
		return nil, nil
	}
	out := make([]modeltypes.MCPCustomHeader, len(headers))
	for i, h := range headers {
		v, err := d.encryptTokenForWrite(h.Value)
		if err != nil {
			return nil, fmt.Errorf("encrypt custom header %s: %w", h.Name, err)
		}
		out[i] = modeltypes.MCPCustomHeader{Name: h.Name, Value: v}
	}
	return out, nil
}

// decryptCustomHeaders returns the headers it could decrypt. One it cannot is left out, never
// sent as ciphertext, and reported through ok so the connector can say to enter it again.
func (d *Datastore) decryptCustomHeaders(serverID string, stored []modeltypes.MCPCustomHeader) (headers []modeltypes.MCPCustomHeader, ok bool) {
	ok = true
	for _, h := range stored {
		v, err := d.decryptTokenForRead(h.Value)
		// A saved value is never empty (ResolveMCPCustomHeaders refuses one), so an empty result
		// means the stored ciphertext is unusable, like a decryption error.
		if err != nil || v == "" {
			ok = false
			if d.logger != nil {
				d.logger.Error("failed to decrypt mcp custom header",
					zap.String("mcp_server_id", serverID),
					zap.String("header", h.Name),
					zap.Error(err))
			}
			continue
		}
		headers = append(headers, modeltypes.MCPCustomHeader{Name: h.Name, Value: v})
	}
	return headers, ok
}
