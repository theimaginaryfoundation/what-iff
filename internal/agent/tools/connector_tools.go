package tools

// enable_connectors: the agent can turn on, for the current thread, MCP connectors the user has
// installed but not attached to it. It is a catalog tool marked RequiresApproval, so the person
// approves the exact connectors first, unless every one of them is set to let agents turn it on
// without asking (MCPServer.AgentCanEnable). The tool never detaches anything.

// EnableConnectorsToolDescription tells the model what enable_connectors does.
const EnableConnectorsToolDescription = `Turn on one or more of the user's installed MCP connectors for this thread.

Use it when the task needs a service that none of the connectors already on this thread reach, and the user has a connector for it installed but not turned on here. list(kind="mcp_servers") shows them under other_installed with their ids; turns_on_without_asking marks the ones the user lets you turn on without approval, the only ones that can be turned on where nobody can approve (a scheduled job, a webhook run). Don't guess at a workaround or tell the user you can't reach a service before checking for one.

Ask only for the connectors the task needs. reason is one short sentence the user sees, saying what you need it for.

The user approves first, unless they've let agents turn that connector on without asking. If they decline, or don't answer in time, nothing changes: don't call it again for the same connectors unless they ask you to.

Once a connector is on, the result lists its tools: call load_tools with its mcp_server_id and the tools you need, then use them.`

// EnableConnectorsToolSpec is the enable_connectors tool.
var EnableConnectorsToolSpec = FunctionToolSpec{
	Name:        "enable_connectors",
	Description: EnableConnectorsToolDescription,
	Properties: map[string]interface{}{
		"mcp_server_ids": map[string]interface{}{
			"type":        "array",
			"description": "The ids of the connectors to turn on, from other_installed in list(kind=\"mcp_servers\").",
			"items":       map[string]interface{}{"type": "string"},
		},
		"reason": map[string]interface{}{
			"type":        "string",
			"description": "One short sentence for the user: what you need the connectors for.",
		},
	},
	Required: []string{"mcp_server_ids", "reason"},
}
