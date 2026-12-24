// Package mcprig holds whole-turn scenarios for MCP connectors. It has no code of its own: the
// scenarios are tests, run by the ordinary `go test ./...`.
//
// Each scenario adds a connector over the HTTP API, sends chat messages and checks what the MCP
// server received, what the model was shown and what was saved. Only the two ends are fake: the MCP
// server with its sign-in (mcpclient/mcptest) and the model vendors' APIs (model_test.go).
// Everything between them is the code that runs in production.
//
// See docs/mcp-connector-verification.md for how to add one.
package mcprig
