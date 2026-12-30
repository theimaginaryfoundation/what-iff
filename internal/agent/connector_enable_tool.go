package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// enable_connectors: an approval-required tool (tool_approval.go) that attaches some of the user's
// installed connectors to the thread, so an agent that finds it can't reach a service can ask for
// the connector instead of working around it. prepare checks the ids against the user's
// connectors and shows which ones turn on (and which are already on); execute attaches them, the same
// way the thread's connector picker does, and registers their tools with the running turn so the
// agent can load and use them straight away.
//
// The person approves each call, unless every connector it turns on is set to let agents turn it
// on without asking (MCPServer.AgentCanEnable): then it runs at once (pendingApproval.preApproved).
// Turns nobody can answer (jobs, webhook and relay runs) are offered the tool only when a
// connector off in the thread has that setting, and can turn on only such connectors
// (preApprovableWithoutHuman in tool_approval.go).

const (
	// maxEnableConnectorsPerCall bounds one call; a task rarely needs more than one or two.
	maxEnableConnectorsPerCall = 10
	// otherConnectorsPageSize is how many of the user's other connectors are read per store call;
	// otherInstalledConnectors pages through them, up to maxOtherConnectorsPages pages.
	otherConnectorsPageSize = 100
	maxOtherConnectorsPages = 10
	// maxEnableReasonRunes bounds the reason shown on the card.
	maxEnableReasonRunes = 300
)

// connectorToolStore is the slice of the datastore enable_connectors needs (a test hook can
// replace it).
type connectorToolStore interface {
	ListAvailableChatMCPServers(ctx context.Context, userID, chatID uuid.UUID, pageNum, pageSize int, filters models.MCPServerFilters) (*models.PaginatedResponse, error)
	AddMCPServerToChat(ctx context.Context, userID, chatID, mcpServerID uuid.UUID) error
	AuditAgentConnectorEnable(ctx context.Context, change models.AgentConnectorEnable)
}

func (a *Agent) connectorStore() connectorToolStore {
	if a.testHooks.ConnectorStore != nil {
		return a.testHooks.ConnectorStore
	}
	if a.ds == nil {
		return nil
	}
	return a.ds
}

// otherInstalledConnectors returns the user's connectors that are not in this turn's scope (not
// attached to the thread, nor linked to an active skill), newest first. It is read once per turn
// and again after enable_connectors changes the thread's connectors. Nil when there are none, or
// in a sandboxed thread, which sees no account connectors.
func (a *Agent) otherInstalledConnectors(ctx context.Context, chatCtx *chatContext) []*models.MCPServer {
	if chatCtx == nil || chatCtx.chat == nil || chatCtx.chat.IsSandboxed() {
		return nil
	}
	if chatCtx.otherConnectorsRead {
		return chatCtx.otherConnectors
	}
	chatCtx.otherConnectorsRead = true
	chatCtx.otherConnectors = nil
	store := a.connectorStore()
	if store == nil {
		return nil
	}
	// Read every page (up to the cap): a connector left off a later page would read as "unknown"
	// to enable_connectors.
	var available []any
	for pageNum := 1; pageNum <= maxOtherConnectorsPages; pageNum++ {
		page, err := store.ListAvailableChatMCPServers(ctx, chatCtx.userID, chatCtx.chat.ID, pageNum, otherConnectorsPageSize, models.MCPServerFilters{})
		if err != nil {
			a.logger.Warn("failed to list the user's other connectors",
				zap.String("chat_id", chatCtx.chat.ID.String()),
				zap.Int("page", pageNum),
				zap.Error(err))
			if pageNum == 1 {
				return nil
			}
			break
		}
		if page == nil {
			break
		}
		available = append(available, page.Results...)
		if len(page.Results) < otherConnectorsPageSize || (page.TotalCount > 0 && len(available) >= page.TotalCount) {
			break
		}
	}
	inScope := map[uuid.UUID]struct{}{}
	if scope, err := a.mcpServersInScope(ctx, chatCtx); err == nil {
		for _, srv := range scope {
			if srv != nil {
				inScope[srv.ID] = struct{}{}
			}
		}
	}
	for _, r := range available {
		srv, ok := r.(*models.MCPServer)
		if !ok || srv == nil {
			continue
		}
		if _, ok := inScope[srv.ID]; ok {
			continue
		}
		chatCtx.otherConnectors = append(chatCtx.otherConnectors, srv)
	}
	return chatCtx.otherConnectors
}

// enableConnectorsDeveloperNote is the turn's hint (only where enable_connectors is offered) that a
// missing tool may be a connector the user forgot to turn on. It names none of them, to keep the
// per-turn cost flat: list(kind="mcp_servers") has them under other_installed. humanPresent false
// (a job, a webhook or relay run) adds that only connectors set to turn on without asking can be.
func enableConnectorsDeveloperNote(humanPresent bool) string {
	note := "Connectors: if you're trying to do something and don't see a relevant tool, check the user's connectors that are off in this thread (list(kind=\"mcp_servers\"), under other_installed); the user may have forgotten to turn one on. Ask to turn it on with " +
		agenttools.EnableConnectorsToolSpec.Name + " (load it with load_tools first if it isn't loaded) instead of working around it or saying you can't reach the service."
	if !humanPresent {
		note += " Nobody can approve a request in this run, so only connectors marked turns_on_without_asking can be turned on."
	}
	return note
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

type enableConnectorsArgs struct {
	MCPServerIDs []string `json:"mcp_server_ids"`
	Reason       string   `json:"reason"`
}

// enabledConnector is one connector in the tool's result.
type enabledConnector struct {
	ID    string   `json:"mcp_server_id"`
	Name  string   `json:"name"`
	Tools []string `json:"tools,omitempty"`
	Note  string   `json:"note,omitempty"`
}

type enableConnectorsResult struct {
	Changed     bool               `json:"changed"`
	Approved    bool               `json:"approved,omitempty"`
	PreApproved bool               `json:"pre_approved,omitempty"`
	Enabled     []enabledConnector `json:"enabled,omitempty"`
	AlreadyOn   []enabledConnector `json:"already_on,omitempty"`
	NotEnabled  []enabledConnector `json:"not_enabled,omitempty"`
	Note        string             `json:"note,omitempty"`
	Instruction string             `json:"instruction,omitempty"`
}

var errConnectorToolsSandboxed = errors.New("connectors can't be turned on in a sandboxed conversation")

// Setup freezes connector scope even when the card is cancelled. Do not offer
// tools that would be outside that scope, including pre-approved enables.
var errConnectorEnableDeferred = errors.New("connector setup has frozen this turn's connector scope; enable connectors on the next turn")

// A non-nil snapshot, including an empty one, means setup froze the scope.
// Check at preparation and execution to preserve the approval boundary.
func (c *chatContext) connectorsDeferredThisTurn() bool {
	return c != nil && c.connectorSetupScope != nil
}

// prepareEnableConnectors checks an enable_connectors call and describes it for the approval card.
func (a *Agent) prepareEnableConnectors(ctx context.Context, chatCtx *chatContext, input []byte) (*pendingApproval, error) {
	if chatCtx == nil || chatCtx.chat == nil {
		return nil, fmt.Errorf("this tool needs an active conversation")
	}
	if chatCtx.chat.IsSandboxed() {
		return nil, errConnectorToolsSandboxed
	}
	if chatCtx.connectorsDeferredThisTurn() {
		return nil, errConnectorEnableDeferred
	}
	store := a.connectorStore()
	if store == nil {
		return nil, fmt.Errorf("connectors are not available")
	}
	var args enableConnectorsArgs
	if err := json.Unmarshal(input, &args); err != nil {
		return nil, fmt.Errorf("invalid arguments: %v", err)
	}
	ids, err := parseEnableConnectorIDs(args.MCPServerIDs)
	if err != nil {
		return nil, err
	}
	reason := oneLine(args.Reason)
	if utf8.RuneCountInString(reason) > maxEnableReasonRunes {
		reason = string([]rune(reason)[:maxEnableReasonRunes-1]) + "…"
	}

	// Read both sides fresh: the person may have changed the thread's connectors since the turn
	// started.
	chatCtx.otherConnectorsRead = false
	a.refreshMCPScope(ctx, chatCtx)
	scope, err := a.mcpServersInScope(ctx, chatCtx)
	if err != nil {
		return nil, fmt.Errorf("couldn't read this thread's connectors: %w", err)
	}
	inScope := map[uuid.UUID]*models.MCPServer{}
	for _, srv := range scope {
		if srv != nil {
			inScope[srv.ID] = srv
		}
	}
	others := map[uuid.UUID]*models.MCPServer{}
	for _, srv := range a.otherInstalledConnectors(ctx, chatCtx) {
		others[srv.ID] = srv
	}

	var toEnable []*models.MCPServer
	var alreadyOn []enabledConnector
	var unknown []string
	for _, id := range ids {
		if srv, ok := inScope[id]; ok {
			alreadyOn = append(alreadyOn, enabledConnector{ID: id.String(), Name: srv.Name, Note: "Already on in this thread."})
			continue
		}
		if srv, ok := others[id]; ok {
			toEnable = append(toEnable, srv)
			continue
		}
		unknown = append(unknown, id.String())
	}
	if len(unknown) > 0 {
		return nil, fmt.Errorf("no installed connector has the id %s; use the ids under other_installed in list(kind=\"mcp_servers\")", strings.Join(unknown, ", "))
	}

	execute := func(ctx context.Context, approval approvalRecord) (string, error) {
		return a.executeEnableConnectors(ctx, chatCtx, store, toEnable, alreadyOn, approval)
	}
	if len(toEnable) == 0 {
		// Nothing to change, so nothing to ask.
		return &pendingApproval{preApproved: true, nothingToDo: true, execute: execute}, nil
	}

	preApproved := true
	names := make([]string, 0, len(toEnable))
	var warnings []string
	for _, srv := range toEnable {
		names = append(names, srv.Name)
		if !srv.AgentCanEnable {
			preApproved = false
		}
		if w := connectorStatusWarning(srv); w != "" {
			warnings = append(warnings, w)
		}
	}
	title := fmt.Sprintf("Turn on “%s” in this thread", toEnable[0].Name)
	if len(toEnable) > 1 {
		title = fmt.Sprintf("Turn on %d connectors in this thread", len(toEnable))
	}
	// The card lists only what turns on: a before → after of the whole list would strike out the
	// connectors already on, which reads as removing them. Those are named in the message instead.
	parts := []string{reason}
	if on := connectorNames(scope); len(on) > 0 {
		parts = append(parts, "Already on in this thread: "+strings.Join(on, ", ")+".")
	}
	parts = append(parts, warnings...)
	return &pendingApproval{
		title:   title,
		message: strings.TrimSpace(strings.Join(parts, "\n\n")),
		changes: []models.AgentPromptChange{{
			Field: "mcp_servers",
			Label: "Turning on",
			After: strings.Join(names, ", "),
		}},
		execute:     execute,
		preApproved: preApproved,
	}, nil
}

// executeEnableConnectors attaches the connectors once approved (or pre-approved) and makes their
// tools usable in this turn where the provider allows it.
func (a *Agent) executeEnableConnectors(ctx context.Context, chatCtx *chatContext, store connectorToolStore, toEnable []*models.MCPServer, alreadyOn []enabledConnector, approval approvalRecord) (string, error) {
	if chatCtx.connectorsDeferredThisTurn() {
		return "", errConnectorEnableDeferred
	}
	res := enableConnectorsResult{AlreadyOn: alreadyOn}
	if len(toEnable) == 0 {
		res.Note = "All of these connectors are already on in this thread."
		res.Instruction = fmt.Sprintf("Call %s with a connector's mcp_server_id and the tools you need, if they aren't loaded yet.", agenttools.LoadToolsToolSpec.Name)
		return marshalToolJSON(res)
	}
	preApproved := approval.promptID == uuid.Nil
	res.PreApproved = preApproved
	res.Approved = !preApproved

	var attached []*models.MCPServer
	for _, srv := range toEnable {
		err := store.AddMCPServerToChat(ctx, chatCtx.userID, chatCtx.chat.ID, srv.ID)
		switch {
		case err == nil:
			attached = append(attached, srv)
		case errors.Is(err, datastore.ErrMCPServerNotFound):
			res.NotEnabled = append(res.NotEnabled, enabledConnector{ID: srv.ID.String(), Name: srv.Name, Note: "This connector was removed meanwhile."})
		case errors.Is(err, datastore.ErrChatNotFound):
			return "", fmt.Errorf("this conversation no longer exists")
		default:
			a.logger.Error("enable_connectors: failed to attach a connector",
				zap.String("chat_id", chatCtx.chat.ID.String()),
				zap.String("mcp_server_id", srv.ID.String()),
				zap.Error(err))
			res.NotEnabled = append(res.NotEnabled, enabledConnector{ID: srv.ID.String(), Name: srv.Name, Note: "Couldn't turn it on; something went wrong saving it."})
		}
	}
	if len(attached) == 0 {
		res.Instruction = "Nothing was turned on. Tell the user, so they can turn the connector on from the thread's Tools panel."
		return marshalToolJSON(res)
	}
	res.Changed = true
	audit := models.AgentConnectorEnable{
		UserID:      chatCtx.userID,
		ChatID:      chatCtx.chat.ID,
		PromptID:    approval.promptID,
		PreApproved: preApproved,
	}
	for _, srv := range attached {
		audit.MCPServerIDs = append(audit.MCPServerIDs, srv.ID)
		audit.Names = append(audit.Names, srv.Name)
	}
	store.AuditAgentConnectorEnable(ctx, audit)

	chatCtx.otherConnectorsRead = false
	a.refreshMCPScope(ctx, chatCtx)
	toolsByServer, discoveryErrors, usableNow := a.registerEnabledConnectorTools(ctx, chatCtx, attached)
	for _, srv := range attached {
		ec := enabledConnector{ID: srv.ID.String(), Name: srv.Name, Tools: toolsByServer[srv.ID]}
		switch {
		case discoveryErrors[srv.ID] != "":
			ec.Note = "It's on, but listing its tools failed: " + strings.TrimSpace(discoveryErrors[srv.ID]) + ". The user may need to reconnect it in Tools > Connectors."
		case len(ec.Tools) == 0:
			ec.Note = "It's on, but it offers no tools you can use here."
		}
		res.Enabled = append(res.Enabled, ec)
	}
	if usableNow {
		res.Instruction = fmt.Sprintf("Call %s with each connector's mcp_server_id and the tools you need from its list, then carry on with the task.", agenttools.LoadToolsToolSpec.Name)
	} else {
		res.Instruction = "Its tools can be loaded from your next turn, not this one. End your turn now: tell the user the connector is on and what you'll do with it once they reply."
	}
	if approval.note != "" {
		res.Note = "The user's note: " + approval.note
	}
	return marshalToolJSON(res)
}

// registerEnabledConnectorTools discovers the tools of connectors just attached and adds them to
// the running turn: to the tools the model may call (the offered set) and to the provider
// adapter's tool list (chatContext.addLateTools), unloaded like every MCP tool until load_tools.
// usableNow is false when the turn's adapter can't take new tools; they are then left for the
// next turn, which registers them like any attached connector's.
func (a *Agent) registerEnabledConnectorTools(ctx context.Context, chatCtx *chatContext, servers []*models.MCPServer) (toolsByServer map[uuid.UUID][]string, discoveryErrors map[uuid.UUID]string, usableNow bool) {
	specs, withheld, discovery := a.discoverMCPToolsWithSpecs(ctx, chatCtx.userID, servers, sessionStateFromChatContext(chatCtx))
	// A turn nobody watches keeps the refusal reason for the newly enabled connectors' write tools
	// too, like the ones registered at the start of the turn (ADR 0x061 §2).
	if len(withheld) > 0 {
		if chatCtx.withheldMCPTools == nil {
			chatCtx.withheldMCPTools = map[string]string{}
		}
		for name, why := range withheld {
			chatCtx.withheldMCPTools[name] = why
		}
	}
	specs = keepAllowlisted(specs, chatCtx.toolAllowlist)
	allowed := make(map[string]struct{}, len(specs))
	for _, spec := range specs {
		allowed[spec.Name] = struct{}{}
	}
	toolsByServer = map[uuid.UUID][]string{}
	for _, t := range discovery.Tools {
		if _, ok := allowed[t.FullName]; ok {
			toolsByServer[t.ConnectorID] = append(toolsByServer[t.ConnectorID], t.FullName)
		}
	}
	if len(specs) == 0 {
		return toolsByServer, discovery.Errors, true
	}
	if chatCtx.addLateTools == nil || !chatCtx.addLateTools(specs) {
		return toolsByServer, discovery.Errors, false
	}
	if chatCtx.offeredTools != nil {
		for name := range allowed {
			chatCtx.offeredTools[name] = struct{}{}
		}
	}
	return toolsByServer, discovery.Errors, true
}

// parseEnableConnectorIDs checks and de-duplicates the requested ids.
func parseEnableConnectorIDs(raw []string) ([]uuid.UUID, error) {
	seen := map[uuid.UUID]struct{}{}
	var ids []uuid.UUID
	for _, s := range raw {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		id, err := uuid.Parse(s)
		if err != nil {
			return nil, fmt.Errorf("%q is not a connector id; use the ids under other_installed in list(kind=\"mcp_servers\")", s)
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("mcp_server_ids is required: the ids of the connectors to turn on")
	}
	if len(ids) > maxEnableConnectorsPerCall {
		return nil, fmt.Errorf("at most %d connectors can be turned on in one call; ask only for the ones the task needs", maxEnableConnectorsPerCall)
	}
	return ids, nil
}

// connectorStatusWarning is a line for the card when a connector is unlikely to work until the
// person fixes it.
func connectorStatusWarning(srv *models.MCPServer) string {
	switch strings.TrimSpace(srv.Status) {
	case models.MCPServerStatusRefreshError:
		return fmt.Sprintf("“%s” has a temporary problem: its tools may not work right now.", srv.Name)
	case models.MCPServerStatusInvalid, models.MCPServerStatusDisabled:
		return fmt.Sprintf("“%s” needs attention (%s): its tools may not work until you reconnect it in Tools > Connectors.", srv.Name, srv.Status)
	}
	return ""
}

func connectorNames(servers []*models.MCPServer) []string {
	out := make([]string, 0, len(servers))
	for _, srv := range servers {
		if srv != nil {
			out = append(out, srv.Name)
		}
	}
	return out
}

// otherConnectorsForList is the list tool's source for other_installed: nil (none listed) when
// the turn doesn't offer enable_connectors.
func (a *Agent) otherConnectorsForList(chatCtx *chatContext) func(context.Context) []*models.MCPServer {
	if chatCtx.connectorsDeferredThisTurn() || !chatCtx.toolOffered(agenttools.EnableConnectorsToolSpec.Name) {
		return nil
	}
	return func(ctx context.Context) []*models.MCPServer {
		return a.otherInstalledConnectors(ctx, chatCtx)
	}
}
