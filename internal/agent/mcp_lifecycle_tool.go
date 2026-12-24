package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type mcpToolLifecycleArgs struct {
	MCPServerID string   `json:"mcp_server_id,omitempty"`
	Tools       []string `json:"tools"`
}

type mcpToolLifecycleResult struct {
	ServerID      string   `json:"mcp_server_id,omitempty"`
	Loaded        []string `json:"loaded,omitempty"`
	AlreadyLoaded []string `json:"already_loaded,omitempty"`
	Unloaded      []string `json:"unloaded,omitempty"`
	NotLoaded     []string `json:"not_loaded,omitempty"`
	Withheld      []string `json:"withheld,omitempty"`
	Remaining     []string `json:"remaining_loaded,omitempty"`
	Note          string   `json:"note,omitempty"`
	Error         string   `json:"error,omitempty"`
}

func (a *Agent) loadMCPToolsTool(ctx context.Context, chatCtx *chatContext, input []byte) (string, error) {
	if chatCtx == nil || chatCtx.chat == nil {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{Error: "load_tools requires an active chat context"})
	}
	var args mcpToolLifecycleArgs
	if err := json.Unmarshal(input, &args); err != nil {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{Error: fmt.Sprintf("invalid arguments: %v", err)})
	}
	requested := normalizeRequestedTools(args.Tools)
	if len(requested.names) == 0 && !requested.all {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{ServerID: strings.TrimSpace(args.MCPServerID), Error: "tools is required and must include at least one tool name"})
	}
	if strings.TrimSpace(args.MCPServerID) == "" {
		return a.loadBuiltinTools(ctx, chatCtx, requested)
	}
	serverID, err := parseMCPServerIDArg(args.MCPServerID)
	if err != nil {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{Error: err.Error()})
	}

	scope, err := a.mcpServersInScope(ctx, chatCtx)
	if err != nil {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{ServerID: serverID.String(), Error: err.Error()})
	}
	server, err := findMCPServerInScope(scope, serverID)
	if err != nil {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{ServerID: serverID.String(), Error: err.Error()})
	}
	sessions := sessionStateFromChatContext(chatCtx)
	discovery, err := a.mcpClient.DiscoverToolsWithSessionState(ctx, chatCtx.userID, []*models.MCPServer{server}, sessions)
	if err != nil && len(discovery.Tools) == 0 {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{
			ServerID: serverID.String(),
			Error:    fmt.Sprintf("MCP discovery failed for connector %q: %v", server.Name, err),
		})
	}
	catalog := buildConnectorToolCatalog(discovery.Tools, server.ID)
	if len(catalog.byFullName) == 0 {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{
			ServerID: serverID.String(),
			Error:    fmt.Sprintf("connector %q has no discoverable tools", server.Name),
		})
	}

	targetNames, unknown := resolveRequestedToolNames(catalog, requested)
	if requested.all {
		targetNames = catalog.allFullNames
	}
	// A turn nobody watches can't load what the connector's unattended_writes setting withholds
	// from it (ADR 0x061 §2): say so, in the setting's words, rather than load a tool that can't run.
	var withheld []string
	if sessions.Unattended() {
		byFullName := make(map[string]mcpclient.ConnectorTool, len(discovery.Tools))
		for _, t := range discovery.Tools {
			byFullName[t.FullName] = t
		}
		kept := targetNames[:0:0]
		for _, name := range targetNames {
			if t, ok := byFullName[name]; ok && !t.AllowedUnattended(server.UnattendedWrites) {
				withheld = append(withheld, name)
				continue
			}
			kept = append(kept, name)
		}
		targetNames = kept
	}
	if len(targetNames) == 0 && len(withheld) > 0 {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{
			ServerID: serverID.String(),
			Withheld: withheld,
			Error:    "not loaded: " + mcpclient.UnattendedRule(server),
		})
	}
	if len(targetNames) == 0 {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{
			ServerID: serverID.String(),
			Error:    "none of the requested tools match discoverable MCP tools for this connector",
		})
	}

	loadedByServer, err := a.ds.ListChatMCPLoadedTools(ctx, chatCtx.userID, chatCtx.chat.ID)
	if err != nil {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{ServerID: serverID.String(), Error: err.Error()})
	}
	loadedSet := sliceToSet(loadedByServer[server.ID])
	var loaded []string
	var alreadyLoaded []string
	for _, fullName := range targetNames {
		if _, ok := loadedSet[fullName]; ok {
			alreadyLoaded = append(alreadyLoaded, fullName)
			continue
		}
		loadedSet[fullName] = struct{}{}
		loaded = append(loaded, fullName)
	}
	next := setToSortedSlice(loadedSet)
	if err := a.ds.SetChatMCPLoadedTools(ctx, chatCtx.userID, chatCtx.chat.ID, server.ID, next); err != nil {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{ServerID: serverID.String(), Error: err.Error()})
	}

	chatCtx.setMCPServerCache(scope, loadedByServerWithUpdate(loadedByServer, server.ID, next))
	res := mcpToolLifecycleResult{
		ServerID:      server.ID.String(),
		Loaded:        loaded,
		AlreadyLoaded: alreadyLoaded,
		Note:          loadedToolsReadyNote,
	}
	if len(unknown) > 0 {
		res.Note += fmt.Sprintf(" Ignored unknown tool names: %s", strings.Join(unknown, ", "))
	}
	if len(withheld) > 0 {
		res.Withheld = withheld
		res.Note += fmt.Sprintf(" Not loaded: %s, because %s.", strings.Join(withheld, ", "), mcpclient.UnattendedRule(server))
	}
	return marshalMCPToolLifecycleResult(res)
}

func (a *Agent) unloadMCPToolsTool(ctx context.Context, chatCtx *chatContext, input []byte) (string, error) {
	if chatCtx == nil || chatCtx.chat == nil {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{Error: "unload_tools requires an active chat context"})
	}
	var args mcpToolLifecycleArgs
	if err := json.Unmarshal(input, &args); err != nil {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{Error: fmt.Sprintf("invalid arguments: %v", err)})
	}
	requested := normalizeRequestedTools(args.Tools)
	if len(requested.names) == 0 && !requested.all {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{Error: "tools is required and must include at least one tool name"})
	}

	if requested.all && strings.TrimSpace(args.MCPServerID) == "" {
		if err := a.ds.ClearAllChatMCPLoadedTools(ctx, chatCtx.userID, chatCtx.chat.ID); err != nil {
			return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{Error: err.Error()})
		}
		chatCtx.setMCPServerCache(chatCtx.mcpServers, map[uuid.UUID][]string{})
		chatCtx.loadedTools = map[string]struct{}{}
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{Note: "Unloaded all tools for this chat."})
	}
	if strings.TrimSpace(args.MCPServerID) == "" {
		return a.unloadToolsByName(ctx, chatCtx, requested.names)
	}

	serverID, err := parseMCPServerIDArg(args.MCPServerID)
	if err != nil {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{Error: err.Error()})
	}
	loadedByServer, err := a.ds.ListChatMCPLoadedTools(ctx, chatCtx.userID, chatCtx.chat.ID)
	if err != nil {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{ServerID: serverID.String(), Error: err.Error()})
	}
	current := sliceToSet(loadedByServer[serverID])
	if len(current) == 0 {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{
			ServerID: serverID.String(),
			Note:     "No loaded MCP tools for this connector.",
		})
	}

	if requested.all {
		if err := a.ds.ClearChatMCPLoadedTools(ctx, chatCtx.userID, chatCtx.chat.ID, serverID); err != nil {
			return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{ServerID: serverID.String(), Error: err.Error()})
		}
		loadedByServer = loadedByServerWithUpdate(loadedByServer, serverID, nil)
		chatCtx.setMCPServerCache(chatCtx.mcpServers, loadedByServer)
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{
			ServerID:  serverID.String(),
			Unloaded:  setToSortedSlice(current),
			Remaining: []string{},
		})
	}

	var unloaded []string
	var notLoaded []string
	for _, name := range requested.names {
		if full, ok := loadedToolNamed(current, name); ok {
			delete(current, full)
			unloaded = append(unloaded, full)
		} else {
			notLoaded = append(notLoaded, name)
		}
	}
	next := setToSortedSlice(current)
	if len(next) == 0 {
		if err := a.ds.ClearChatMCPLoadedTools(ctx, chatCtx.userID, chatCtx.chat.ID, serverID); err != nil {
			return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{ServerID: serverID.String(), Error: err.Error()})
		}
	} else if err := a.ds.SetChatMCPLoadedTools(ctx, chatCtx.userID, chatCtx.chat.ID, serverID, next); err != nil {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{ServerID: serverID.String(), Error: err.Error()})
	}
	loadedByServer = loadedByServerWithUpdate(loadedByServer, serverID, next)
	chatCtx.setMCPServerCache(chatCtx.mcpServers, loadedByServer)

	return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{
		ServerID:  serverID.String(),
		Unloaded:  unloaded,
		NotLoaded: notLoaded,
		Remaining: next,
	})
}

// loadedToolNamed finds the tool a name means among a connector's loaded full names: the full name
// itself, or the connector-local name, which load_tools takes too. No discovery is needed, since the
// part of a full name after its connector is the local name in lower case with "_" for every other
// character.
func loadedToolNamed(loaded map[string]struct{}, name string) (string, bool) {
	if _, ok := loaded[name]; ok {
		return name, true
	}
	local := strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}), "_")
	for full := range loaded {
		if parts := strings.SplitN(full, "__", 3); len(parts) == 3 && parts[2] == local {
			return full, true
		}
	}
	return "", false
}

// unloadToolsByName is unload_tools with names and no mcp_server_id: each name is unloaded
// wherever it is loaded, from the built-in tools or from any connector. A connector-local name
// loaded from more than one connector is left alone and reported.
func (a *Agent) unloadToolsByName(ctx context.Context, chatCtx *chatContext, names []string) (string, error) {
	unloaded, err := a.unloadBuiltinTools(ctx, chatCtx, names)
	if err != nil {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{Error: err.Error()})
	}
	removed := sliceToSet(unloaded)
	loadedByServer, err := a.ds.ListChatMCPLoadedTools(ctx, chatCtx.userID, chatCtx.chat.ID)
	if err != nil {
		return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{Unloaded: unloaded, Error: err.Error()})
	}
	// What to unload from each connector, by full name.
	unloadFrom := map[uuid.UUID]map[string]struct{}{}
	var notLoaded, ambiguous []string
	for _, name := range names {
		if _, builtin := removed[name]; builtin {
			continue
		}
		matches := map[string][]uuid.UUID{}
		for serverID, loaded := range loadedByServer {
			if full, ok := loadedToolNamed(sliceToSet(loaded), name); ok {
				matches[full] = append(matches[full], serverID)
			}
		}
		if len(matches) != 1 {
			notLoaded = append(notLoaded, name)
			ambiguous = append(ambiguous, slices.Collect(maps.Keys(matches))...)
			continue
		}
		for full, serverIDs := range matches {
			for _, serverID := range serverIDs {
				if unloadFrom[serverID] == nil {
					unloadFrom[serverID] = map[string]struct{}{}
				}
				unloadFrom[serverID][full] = struct{}{}
			}
		}
	}
	for serverID, targets := range unloadFrom {
		current := sliceToSet(loadedByServer[serverID])
		for full := range targets {
			delete(current, full)
		}
		next := setToSortedSlice(current)
		if err := a.ds.SetChatMCPLoadedTools(ctx, chatCtx.userID, chatCtx.chat.ID, serverID, next); err != nil {
			return marshalMCPToolLifecycleResult(mcpToolLifecycleResult{Unloaded: setToSortedSlice(removed), Error: err.Error()})
		}
		loadedByServer = loadedByServerWithUpdate(loadedByServer, serverID, next)
		maps.Copy(removed, targets)
	}
	chatCtx.setMCPServerCache(chatCtx.mcpServers, loadedByServer)
	sort.Strings(notLoaded)
	res := mcpToolLifecycleResult{Unloaded: setToSortedSlice(removed), NotLoaded: notLoaded}
	if len(ambiguous) > 0 {
		sort.Strings(ambiguous)
		res.Note = "Some names are loaded from more than one connector; unload the one you mean by its full name: " + strings.Join(ambiguous, ", ")
	}
	return marshalMCPToolLifecycleResult(res)
}

func parseMCPServerIDArg(raw string) (uuid.UUID, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return uuid.Nil, fmt.Errorf("mcp_server_id is required")
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, fmt.Errorf("invalid mcp_server_id %q", raw)
	}
	return id, nil
}

// findMCPServerInScope picks the connector from the turn's in-scope list (thread-attached plus
// the active skills' connectors; see mcpServersInScope).
func findMCPServerInScope(servers []*models.MCPServer, serverID uuid.UUID) (*models.MCPServer, error) {
	for _, server := range servers {
		if server != nil && server.ID == serverID {
			return server, nil
		}
	}
	return nil, fmt.Errorf("mcp connector %s is not available in this chat: it is neither attached to the thread nor linked to an active skill", serverID.String())
}

type requestedTools struct {
	all   bool
	names []string
}

func normalizeRequestedTools(raw []string) requestedTools {
	out := requestedTools{names: make([]string, 0, len(raw))}
	seen := map[string]struct{}{}
	for _, name := range raw {
		n := strings.TrimSpace(name)
		if n == "" {
			continue
		}
		if n == "*" || strings.EqualFold(n, "all") {
			out.all = true
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		out.names = append(out.names, n)
	}
	return out
}

type connectorToolCatalog struct {
	byFullName   map[string]mcpclient.ConnectorTool
	byName       map[string]string
	allFullNames []string
}

func buildConnectorToolCatalog(tools []mcpclient.ConnectorTool, connectorID uuid.UUID) connectorToolCatalog {
	catalog := connectorToolCatalog{
		byFullName:   make(map[string]mcpclient.ConnectorTool, len(tools)),
		byName:       make(map[string]string, len(tools)),
		allFullNames: make([]string, 0, len(tools)),
	}
	for _, tool := range tools {
		if tool.ConnectorID != connectorID {
			continue
		}
		full := strings.TrimSpace(tool.FullName)
		if full == "" {
			continue
		}
		catalog.byFullName[full] = tool
		localKey := strings.ToLower(strings.TrimSpace(tool.Name))
		if localKey != "" {
			catalog.byName[localKey] = full
		}
		catalog.allFullNames = append(catalog.allFullNames, full)
	}
	sort.Strings(catalog.allFullNames)
	return catalog
}

func resolveRequestedToolNames(catalog connectorToolCatalog, requested requestedTools) ([]string, []string) {
	if requested.all {
		return slices.Clone(catalog.allFullNames), nil
	}
	out := make([]string, 0, len(requested.names))
	unknown := make([]string, 0)
	seen := map[string]struct{}{}
	for _, req := range requested.names {
		r := strings.TrimSpace(req)
		if r == "" {
			continue
		}
		if _, ok := catalog.byFullName[r]; ok {
			if _, dup := seen[r]; !dup {
				seen[r] = struct{}{}
				out = append(out, r)
			}
			continue
		}
		if full, ok := catalog.byName[strings.ToLower(r)]; ok {
			if _, dup := seen[full]; !dup {
				seen[full] = struct{}{}
				out = append(out, full)
			}
			continue
		}
		unknown = append(unknown, req)
	}
	sort.Strings(out)
	sort.Strings(unknown)
	return out, unknown
}

func sliceToSet(items []string) map[string]struct{} {
	out := make(map[string]struct{}, len(items))
	for _, item := range items {
		n := strings.TrimSpace(item)
		if n == "" {
			continue
		}
		out[n] = struct{}{}
	}
	return out
}

func setToSortedSlice(set map[string]struct{}) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func loadedByServerWithUpdate(src map[uuid.UUID][]string, serverID uuid.UUID, names []string) map[uuid.UUID][]string {
	dst := make(map[uuid.UUID][]string, len(src))
	for id, tools := range src {
		dst[id] = slices.Clone(tools)
	}
	if len(names) == 0 {
		delete(dst, serverID)
	} else {
		dst[serverID] = slices.Clone(names)
	}
	return dst
}

func marshalMCPToolLifecycleResult(res mcpToolLifecycleResult) (string, error) {
	b, err := json.Marshal(res)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
