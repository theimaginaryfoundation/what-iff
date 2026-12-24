package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/netguard"
	"github.com/theimaginaryfoundation/what-iff/internal/utils"
	"go.uber.org/zap"
)

// getSubagentMCPFunctionToolSpecs returns the MCP tools of the given skills' connectors for a
// sub-agent, and those connectors (the chat's own connectors are not included). The parent turn's allowlist (withSubagentToolAllowlist) filters
// the tools; one that names no MCP tool leaves the connectors uncontacted.
func (a *Agent) getSubagentMCPFunctionToolSpecs(ctx context.Context, userID uuid.UUID, ritualIDs []uuid.UUID) ([]agenttools.FunctionToolSpec, []*models.MCPServer) {
	allowed := subagentToolAllowlist(ctx)
	if len(ritualIDs) == 0 || !allowlistAdmitsMCP(allowed) {
		return nil, nil
	}
	servers, err := a.ds.ListRitualMCPServers(ctx, userID, ritualIDs)
	if err != nil {
		a.logger.Warn("failed to load ritual mcp servers for subagent",
			zap.String("user_id", userID.String()),
			zap.Error(err))
		return nil, nil
	}
	// A subagent is never offered or able to load a withheld tool, so its reasons aren't kept: a
	// guessed name gets the generic refusal (known gap, noted on the PR).
	specs, _ := a.discoverMCPFunctionToolSpecs(ctx, userID, servers, nil)
	return keepAllowlisted(specs, allowed), servers
}

// prepareTurnMCPToolSpecs returns all discoverable MCP tool definitions for this
// conversation turn. The adapter holds them all, but each request carries only the loaded ones
// (chatContext.loadedToolFilter), so load_tools/unload_tools changes are effective on the next
// agent-loop iteration without waiting for a new turn and unloaded tools cost no tokens.
// Execution is gated separately in dispatchMCPToolUse via chatCtx.loadedMCPTools.
func (a *Agent) prepareTurnMCPToolSpecs(ctx context.Context, chatCtx *chatContext, userID, chatID uuid.UUID, ritualIDs []uuid.UUID) []agenttools.FunctionToolSpec {
	servers := a.getChatMCPServers(ctx, userID, chatID, ritualIDs)
	if chatCtx != nil {
		chatCtx.mcpRitualIDs = ritualIDs
		servers = chatCtx.filterConnectorSetupScope(servers)
	}
	loadedByServer := map[uuid.UUID][]string{}
	if a.ds != nil {
		loaded, err := a.ds.ListChatMCPLoadedTools(ctx, userID, chatID)
		if err != nil {
			a.logger.Warn("failed to load chat mcp loaded tool state",
				zap.String("user_id", userID.String()),
				zap.String("chat_id", chatID.String()),
				zap.Error(err))
		} else if loaded != nil {
			loadedByServer = loaded
		}
	}
	if chatCtx != nil {
		chatCtx.setMCPServerCache(servers, loadedByServer)
	}
	// Register all discoverable MCP tool definitions for the turn so that
	// load_tools/unload_tools changes take effect on the next loop round.
	specs, withheld := a.discoverMCPFunctionToolSpecs(ctx, userID, servers, sessionStateFromChatContext(chatCtx))
	if chatCtx != nil {
		chatCtx.withheldMCPTools = withheld
	}
	return specs
}

// getChatMCPServers returns the connectors in scope for a turn, logging and returning nil when
// the thread's own connectors cannot be read.
func (a *Agent) getChatMCPServers(ctx context.Context, userID, chatID uuid.UUID, ritualIDs []uuid.UUID) []*models.MCPServer {
	servers, err := a.resolveChatMCPServers(ctx, userID, chatID, ritualIDs)
	if err != nil {
		a.logger.Warn("failed to load chat mcp servers for tool registration",
			zap.String("user_id", userID.String()),
			zap.String("chat_id", chatID.String()),
			zap.Error(err))
		return nil
	}
	return servers
}

// mcpServersInScope is the single answer to "which connectors may this turn use": the cache
// prepareTurnMCPToolSpecs filled for the turn, or (cache miss) a fresh resolve over the same
// thread-attached + active-skill sources. list(kind="mcp_servers"), load/unload_tools and
// dispatchMCPToolUse all use it so a connector that is registered is also findable, loadable
// and callable. A turn whose allowlist names no MCP tool has no connector in scope.
func (a *Agent) mcpServersInScope(ctx context.Context, chatCtx *chatContext) ([]*models.MCPServer, error) {
	if !allowlistAdmitsMCP(chatCtx.toolAllowlist) {
		return nil, nil
	}
	if chatCtx.connectorSetupScope != nil || len(chatCtx.mcpServers) > 0 {
		return chatCtx.filterConnectorSetupScope(chatCtx.mcpServers), nil
	}
	return a.resolveChatMCPServers(ctx, chatCtx.userID, chatCtx.chat.ID, chatCtx.mcpRitualIDs)
}

// filterConnectorSetupScope keeps a setup card from expanding the active turn's MCP
// inventory through a cache miss, context rebuild or skill refresh.
func (c *chatContext) filterConnectorSetupScope(servers []*models.MCPServer) []*models.MCPServer {
	if c.connectorSetupScope == nil {
		return servers
	}
	var allowed []*models.MCPServer
	for _, server := range servers {
		if server != nil {
			if _, ok := c.connectorSetupScope[server.ID]; ok {
				allowed = append(allowed, server)
			}
		}
	}
	return allowed
}

// resolveChatMCPServers merges the thread-attached connectors with those linked to the given
// skills/rituals (the active Mode's skill, a /skill call, or an agent job's skills). A failure
// to read the skills' connectors is logged and skipped; a failure to read the thread's own is
// returned.
func (a *Agent) resolveChatMCPServers(ctx context.Context, userID, chatID uuid.UUID, ritualIDs []uuid.UUID) ([]*models.MCPServer, error) {
	servers, err := a.ds.ListChatMCPServers(ctx, userID, chatID)
	if err != nil {
		return nil, err
	}
	if len(ritualIDs) > 0 {
		ritualServers, err := a.ds.ListRitualMCPServers(ctx, userID, ritualIDs)
		if err != nil {
			a.logger.Warn("failed to load ritual mcp servers for tool registration",
				zap.String("user_id", userID.String()),
				zap.String("chat_id", chatID.String()),
				zap.Error(err))
		} else {
			seen := make(map[uuid.UUID]struct{}, len(servers))
			for _, server := range servers {
				if server == nil {
					continue
				}
				seen[server.ID] = struct{}{}
			}
			for _, server := range ritualServers {
				if server == nil {
					continue
				}
				if _, exists := seen[server.ID]; exists {
					continue
				}
				servers = append(servers, server)
				seen[server.ID] = struct{}{}
			}
		}
	}

	return servers, nil
}

// discoverMCPFunctionToolSpecs is the tools the turn's connectors offer, and the ones withheld
// from a turn nobody watches (full name -> why), recording each connector's health.
func (a *Agent) discoverMCPFunctionToolSpecs(ctx context.Context, userID uuid.UUID, servers []*models.MCPServer, sessions mcpclient.SessionState) ([]agenttools.FunctionToolSpec, map[string]string) {
	specs, withheld, _ := a.discoverMCPToolsWithSpecs(ctx, userID, servers, sessions)
	return specs, withheld
}

// discoverMCPToolsWithSpecs is discoverMCPFunctionToolSpecs that also returns the discovery itself
// (which connector each tool belongs to, and each failed connector's error).
func (a *Agent) discoverMCPToolsWithSpecs(ctx context.Context, userID uuid.UUID, servers []*models.MCPServer, sessions mcpclient.SessionState) ([]agenttools.FunctionToolSpec, map[string]string, mcpclient.DiscoveryResult) {
	if a.mcpClient == nil || len(servers) == 0 {
		return nil, nil, mcpclient.DiscoveryResult{}
	}
	out, discoverErr := a.mcpClient.DiscoverToolsWithSessionState(ctx, servers, sessions)
	if discoverErr != nil {
		a.logger.Warn("mcp tool discovery encountered only connector failures",
			zap.String("user_id", userID.String()),
			zap.Int("connector_count", len(servers)),
			zap.Error(discoverErr))
	}
	now := time.Now().UTC()
	specs := make([]agenttools.FunctionToolSpec, 0, len(out.Tools))
	countByConnector := map[uuid.UUID]int{}
	byID := make(map[uuid.UUID]*models.MCPServer, len(servers))
	for _, s := range servers {
		if s != nil {
			byID[s.ID] = s
		}
	}
	unattended := sessions.Unattended()
	withheld := map[string]string{}
	for _, t := range out.Tools {
		// The connector's status counts every tool; a turn nobody watches is offered only what
		// the connector's unattended_writes setting allows (ADR 0x061 §2). A call to one left
		// out is refused by the client as well.
		countByConnector[t.ConnectorID]++
		if s := byID[t.ConnectorID]; unattended && s != nil && !t.AllowedUnattended(s.UnattendedWrites) {
			withheld[t.FullName] = mcpclient.UnattendedRefusal(s, t.Name).Error()
			continue
		}
		props := t.Properties
		if props == nil {
			props = map[string]any{}
		}
		specs = append(specs, agenttools.FunctionToolSpec{
			Name:        t.FullName,
			Description: t.Description,
			Properties:  props,
			Required:    t.Required,
		})
	}

	for _, s := range servers {
		if s == nil || s.ID == uuid.Nil {
			continue
		}
		if a.ds == nil {
			continue
		}
		record := func(status, reason string, toolCount int, healthyAt *time.Time) {
			// A failure's reason can quote the server, so it may hold bytes the database refuses.
			reason = utils.StorableText(reason)
			if err := a.ds.UpdateMCPServerRuntimeState(ctx, userID, s.ID, status, reason, toolCount, &now, healthyAt); err != nil {
				a.logger.Warn("failed to record a connector's health",
					zap.String("mcp_server_id", s.ID.String()), zap.String("status", status), zap.Error(err))
			}
		}
		if scopes, ok := out.NeedScopes[s.ID]; ok {
			// The server wants more access even to list its tools (step-up): not a broken
			// connector, unless the access was already asked for and refused.
			up := a.stepUpMCPAccess(ctx, userID, s, &mcpclient.InsufficientScopeError{ServerID: s.ID, Scopes: scopes})
			if up.marked {
				continue
			}
			record(models.MCPServerStatusInvalid, up.reason, 0, nil)
			continue
		}
		if errMsg := strings.TrimSpace(out.Errors[s.ID]); errMsg != "" {
			status, reason := discoveryFailureStatus(s, errMsg), errMsg
			if saved := a.savedAfterRefusal(ctx, userID, s, errMsg); saved != nil {
				if connectedAnew(s, saved) {
					continue // the refusal is about the connector as it was
				}
				if tokenRefreshFailed(saved) {
					status, reason = saved.Status, saved.StatusReason
				}
			}
			record(status, reason, 0, nil)
			continue
		}
		if out.Cached[s.ID] {
			// Nothing was asked, so whatever was recorded since the tools were listed stands.
			continue
		}
		// The connector answered, which is healthy even when it lists no tools.
		status, reason := models.MCPServerStatusActive, cutToolListReason(out.Cut[s.ID])
		if s.Status == models.MCPServerStatusNeedsMoreAccess {
			// Listing works, but a tool asked for more access: that stands until a sign-in.
			status, reason = s.Status, s.StatusReason
		}
		record(status, reason, countByConnector[s.ID], &now)
	}

	return specs, withheld, out
}

// cutToolListReason is the connector's status reason when its tools/list stopped at a cap (ADR
// 0x061 §5): the connector works, but not every tool the server has is offered.
func cutToolListReason(kept int) string {
	if kept == 0 {
		return ""
	}
	return fmt.Sprintf("The server lists more tools than can be used; only the first %d are offered.", kept)
}

// sessionStateFromChatContext is the turn's MCP sessions, claiming what the turn can do (ADR
// 0x042 §4): everything on an attended turn, nothing on one nobody can answer. Every discovery and
// tool call of the turn goes through here, so a session is never opened with other claims.
func sessionStateFromChatContext(chatCtx *chatContext) mcpclient.SessionState {
	if chatCtx == nil {
		return nil
	}
	if chatCtx.mcpSessions == nil {
		chatCtx.mcpSessions = make(map[string]string)
	}
	sessions := mcpclient.SessionState(chatCtx.mcpSessions)
	features := mcpclient.ClientFeatures{}
	if chatCtx.attended() {
		features = mcpclient.AttendedFeatures
	}
	sessions.SetClientFeatures(features)
	return sessions
}

func claudeFunctionTools(specs []agenttools.FunctionToolSpec) []anthropic.ToolUnionParam {
	out := make([]anthropic.ToolUnionParam, 0, len(specs))
	for _, spec := range specs {
		out = append(out, provider.ClaudeFunctionTool(spec.Name, spec.Description, spec.Properties, spec.Required, agenttools.ClaudeToolStrict(spec)))
	}
	return out
}

func openAIChatCompletionFunctionTools(specs []agenttools.FunctionToolSpec) []openai.ChatCompletionToolUnionParam {
	out := make([]openai.ChatCompletionToolUnionParam, 0, len(specs))
	for _, spec := range specs {
		out = append(out, provider.OpenAIChatCompletionFunctionTool(spec.Name, spec.Description, spec.Properties, spec.Required))
	}
	return out
}

func geminiFunctionTools(specs []agenttools.FunctionToolSpec) []openai.ChatCompletionToolUnionParam {
	return openAIChatCompletionFunctionTools(specs)
}

func filterMCPToolSpecsByLoaded(specs []agenttools.FunctionToolSpec, loadedByServer map[uuid.UUID][]string) []agenttools.FunctionToolSpec {
	// Intentional behavior: MCP tools are opt-in per chat.
	// If no loaded state exists yet, expose zero MCP tools until load_mcp_tools is called.
	if len(specs) == 0 || len(loadedByServer) == 0 {
		return nil
	}
	loadedSet := make(map[string]struct{}, len(specs))
	for _, names := range loadedByServer {
		for _, name := range names {
			n := strings.TrimSpace(name)
			if n == "" {
				continue
			}
			loadedSet[n] = struct{}{}
		}
	}
	if len(loadedSet) == 0 {
		return nil
	}
	out := make([]agenttools.FunctionToolSpec, 0, len(specs))
	for _, spec := range specs {
		if _, ok := loadedSet[spec.Name]; ok {
			out = append(out, spec)
		}
	}
	return out
}

func discoveryFailureStatus(server *models.MCPServer, errMsg string) string {
	current := strings.TrimSpace(server.Status)
	if current == "" {
		current = models.MCPServerStatusActive
	}
	// Discovery reports "connector status ... not eligible" for disabled/invalid
	// connectors; preserve their state instead of escalating to another status.
	if !statusEligibleForDiscovery(current) {
		return current
	}
	if server.AuthMode == models.MCPServerAuthModeOAuth && server.OAuthHasAccessToken && server.OAuthAccessToken == "" {
		// The saved token can't be read, for example because the app runs with the wrong encryption
		// secret. The connector works again with the right one, so its status stays.
		return current
	}
	if server.AuthMode == models.MCPServerAuthModeOAuth && server.OAuthHasRefreshToken && newAccessTokenMayHelp(server, errMsg) {
		// The refresh sweep picks up refresh errors but not invalid connectors, and marks this one
		// invalid itself when the provider refuses.
		return models.MCPServerStatusRefreshError
	}
	if isPermanentDiscoveryError(errMsg) {
		return models.MCPServerStatusInvalid
	}
	return models.MCPServerStatusRefreshError
}

// savedAfterRefusal returns a connector whose access token was refused as it is saved now, since the
// try to renew the token took a while and may have changed it. Otherwise it returns nil.
func (a *Agent) savedAfterRefusal(ctx context.Context, userID uuid.UUID, server *models.MCPServer, errMsg string) *models.MCPServer {
	if server.AuthMode != models.MCPServerAuthModeOAuth || !server.OAuthHasRefreshToken || !accessTokenRefused(errMsg) {
		return nil
	}
	current, err := a.ds.GetMCPServer(ctx, userID, server.ID)
	if err != nil {
		return nil
	}
	return current
}

// connectedAnew reports whether the person moved a connector or signed in again after before was read.
// A renewed token is not a new sign-in.
func connectedAnew(before, now *models.MCPServer) bool {
	was, is := before.OAuthAuthenticatedAt, now.OAuthAuthenticatedAt
	signedInAgain := is != nil && (was == nil || !is.Equal(*was))
	return signedInAgain || strings.TrimSpace(before.ServerURL) != strings.TrimSpace(now.ServerURL)
}

// tokenRefreshFailed reports whether the last try to renew a connector's token failed, perhaps moments
// ago in this turn. What that recorded says more than the refusal it led to.
func tokenRefreshFailed(server *models.MCPServer) bool {
	if server.StatusReason == "" || (server.OAuthRefreshFailCount == 0 && server.OAuthRefreshRetries == 0) {
		return false
	}
	switch server.Status {
	case models.MCPServerStatusRefreshError, models.MCPServerStatusInvalid, models.MCPServerStatusNeedsMoreAccess:
		return true
	default:
		return false
	}
}

func statusEligibleForDiscovery(status string) bool {
	switch strings.TrimSpace(status) {
	case models.MCPServerStatusActive, models.MCPServerStatusExpiring, models.MCPServerStatusRefreshError:
		return true
	default:
		return false
	}
}

// newAccessTokenMayHelp reports whether discovery failed because the access token ran out or was
// refused, and a new one has not been tried since. A server can refuse every token of a sign-in (a
// closed account) while the sign-in server goes on handing out new ones, so a connector whose last
// check failed, and whose refreshed token is then refused as well, needs the person.
func newAccessTokenMayHelp(server *models.MCPServer, errMsg string) bool {
	if !accessTokenRefused(errMsg) {
		return false
	}
	if accessTokenRanOut(errMsg) {
		return true
	}
	// A failed check leaves LastHealthyAt empty.
	refreshedSinceFailedCheck := server.LastHealthyAt == nil && server.LastCheckedAt != nil &&
		server.OAuthLastRefreshAt != nil && server.OAuthLastRefreshAt.After(*server.LastCheckedAt)
	return !refreshedSinceFailedCheck
}

func accessTokenRanOut(errMsg string) bool {
	return strings.Contains(strings.ToLower(errMsg), "oauth access token is expired")
}

func accessTokenRefused(errMsg string) bool {
	return accessTokenRanOut(errMsg) || strings.Contains(strings.ToLower(errMsg), "returned status 401")
}

func isPermanentDiscoveryError(errMsg string) bool {
	msg := strings.ToLower(strings.TrimSpace(errMsg))
	switch {
	case strings.Contains(msg, "returned status 400"),
		strings.Contains(msg, "returned status 401"),
		strings.Contains(msg, "returned status 403"),
		strings.Contains(msg, "returned status 404"),
		strings.Contains(msg, "oauth connector is not authenticated"),
		strings.Contains(msg, "oauth access token is expired"),
		strings.Contains(msg, "server_url host could not be resolved"),
		// netguard refusals: the address or redirect target is not allowed, so retrying cannot help
		// (a connector saved before save-time validation existed lands here). Only the persisted
		// message is available here, not the error, so this matches the sentinel's text.
		strings.Contains(msg, netguard.ErrNonPublicAddress.Error()),
		strings.Contains(msg, "refusing redirect from"),
		strings.Contains(msg, "invalid mcp"),
		strings.Contains(msg, "invalid oauth"),
		strings.Contains(msg, "connector status"):
		return true
	default:
		return false
	}
}
