---
title: Use WhatIff from Other Agents
heading: Use WhatIff from Other Agents
summary: Give Claude Code, Cursor or an agent of your own access to your memories, entity pages and files.
description: Connect an outside AI agent, such as Claude Code or Cursor, to your WhatIff account over MCP so it can use your memories, entity pages, files and personalities.
intro: Connect another AI agent to your account, so it can look up what your personalities know and save what it learns.
section: connect-and-extend
order: 35
editions: [oss, hosted]
covers: [internal/mcptoolserver, internal/agent/tools/mcp_server_tools.go, web/app/src/app/features/integrations/integrations-webhooks-tab.component.html, web/app/src/app/core/models/webhook-token.model.ts]
---

You've built up memories, entity pages and files in WhatIff. If you also work with another agent, such as a coding assistant, it can use them too. WhatIff has an **MCP server**: MCP is the standard way for AI agents to use outside tools, and most of them speak it.

This is the opposite direction from [MCP connectors](mcp-connectors.md), which give *your personalities* tools from other services.

## Connect an Agent

1. Open **Tools** in the sidebar (the wrench icon) and choose the **Webhooks** tab.
2. Name the token after the agent, like `Claude Code`.
3. Untick **Post messages**, and tick the MCP permissions it should have (see [What It Can Do](#permissions)).
4. Select **Create Token**. The page shows the token once, with a command that connects Claude Code. Run it in your terminal.

For another agent, add an MCP server with the address shown there and this header, using your token:

```
Authorization: Bearer wht_...
```

Then try: "Look in WhatIff for what I decided about the garden."

> Agents that can only connect by signing in, such as custom connectors on claude.ai and ChatGPT, don't work with this yet. The agent has to let you set a header.

## <a id="permissions"></a>What It Can Do

<!-- table: What each MCP permission lets an outside agent do. -->
| Permission | The agent can |
| --- | --- |
| **MCP: read** | Search and read your memories, entity pages, files and past threads, and read your personalities' prompts |
| **MCP: write** | Save and archive memories, and change entity pages, scratchpads and files |
| **MCP: schedule jobs** | Create, change and pause your scheduled jobs |

Memories it saves are available to all your personalities, like any other memory that isn't tied to a thread. It can't start sub-agents, run code, make images, or change your personalities, modes, skills or connectors.

Using these tools doesn't cost credits. A job it schedules does, each time the job runs, so tick **MCP: schedule jobs** only if you want that.

## Connect as a Personality

By default the agent sees what all your personalities share. To have it act as one of them, add `?personality=` and the personality's ID to the end of the address. To find the ID, connect once without it and ask the agent to list your WhatIff personalities.

The agent then also sees what's pinned to that personality, can read its prompt and scratchpad, and can add notes and files as that personality.

## Keep It Safe

- **Treat the token like a password.** With **MCP: read**, anyone who has it can read your memories and threads.
- **Give each agent its own token**, with only the permissions it needs. Revoke one in the **Webhooks** tab and it stops working at once.
- **Check what it saves.** An agent that reads the web can be misled by a page. If it saves something wrong, archive the memory in WhatIff.
