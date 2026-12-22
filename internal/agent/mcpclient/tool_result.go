package mcpclient

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

const toolErrorFallback = "MCP tool reported an error"

// structuredContentLabel introduces a result's structuredContent where the model reads it.
const structuredContentLabel = "Structured content:\n"

// CallToolResult retains MCP tool status, structured data and generated media.
// Output is the model-facing text; structured content is folded into it only when the result
// carries no text of its own.
type CallToolResult struct {
	Output               string
	IsError              bool
	StructuredContent    json.RawMessage
	GeneratedAttachments []*models.FileAttachment
	// Raw is the result as the server sent it, for an MCP App's view (ADR 0x042).
	Raw json.RawMessage
	// ToolName is the tool's own name on its server; UIResourceURI its MCP App view, if any.
	ToolName      string
	UIResourceURI string
	ServerID      uuid.UUID
	// structuredInOutput is whether Output already carries StructuredContent, so it is added at most
	// once: by parseToolCallResult when the server sent no text, else by withViewData for a tool
	// with a view.
	structuredInOutput bool
}

// ToolReportedError is a failure the MCP server reported in a successful reply (isError: true),
// as opposed to a transport or protocol error. It is the model's to read and recover from, not
// a fault in this system, so callers can tell it apart (errors.As) and log it accordingly. Its
// message is whatever the server wrote and can echo user data: do not log it.
type ToolReportedError struct {
	Message string
}

func (e *ToolReportedError) Error() string { return e.Message }

// Err reports a tool-level failure separately from transport and protocol errors, as a
// *ToolReportedError. Detailed invocation methods return these failures in CallToolResult, not
// their error value. The message is trimmed; Output is left as it is.
func (r CallToolResult) Err() error {
	if !r.IsError {
		return nil
	}
	output := strings.TrimSpace(r.Output)
	if output == "" {
		return &ToolReportedError{Message: toolErrorFallback}
	}
	return &ToolReportedError{Message: output}
}

func (c *Client) parseToolCallResult(result json.RawMessage) (CallToolResult, bool) {
	var parsed struct {
		Content           []map[string]any `json:"content"`
		IsError           bool             `json:"isError"`
		StructuredContent json.RawMessage  `json:"structuredContent"`
	}
	if err := json.Unmarshal(result, &parsed); err != nil {
		return CallToolResult{}, false
	}
	// A JSON null is no structured content at all.
	structured := bytes.TrimSpace(parsed.StructuredContent)
	if bytes.Equal(structured, []byte("null")) {
		structured = nil
	}

	callResult := CallToolResult{
		IsError:              parsed.IsError,
		StructuredContent:    structured,
		GeneratedAttachments: make([]*models.FileAttachment, 0),
	}
	var textParts []string
	// hasText is whether the server sent text of its own. Lines this client writes about other
	// blocks (a link, an attachment) are not that, and do not stand in for structured content.
	hasText := false
	// notShown counts blocks by type that reached neither the text nor an attachment, so a
	// result is never quietly emptied (ADR 0x042 §4).
	notShown := map[string]int{}
	for _, block := range parsed.Content {
		blockType := strings.ToLower(strings.TrimSpace(anyString(block["type"])))
		switch blockType {
		case "text":
			if text := strings.TrimSpace(anyString(block["text"])); text != "" {
				textParts = append(textParts, text)
				hasText = true
			}
		case "image", "audio", "blob":
			if att := c.attachmentFromContentBlock(blockType, block); att != nil {
				callResult.GeneratedAttachments = append(callResult.GeneratedAttachments, att)
			} else {
				notShown[blockType]++
			}
		case "resource":
			text, att, ok := c.embeddedResource(block)
			switch {
			case !ok:
				notShown[blockType]++
			case att != nil:
				callResult.GeneratedAttachments = append(callResult.GeneratedAttachments, att)
				textParts = append(textParts, text)
			default:
				textParts = append(textParts, text)
			}
		case "resource_link":
			if line := resourceLinkLine(block); line != "" {
				textParts = append(textParts, line)
			} else {
				notShown[blockType]++
			}
		default:
			if blockType == "" {
				blockType = "unknown"
			}
			notShown[blockType]++
		}
	}
	// The spec has a tool that returns structuredContent also return it serialized in a text
	// block, and servers that render for the model (mcp-ts-core, for one) send a formatted summary
	// instead. Either way the text is what the model should read, so appending the JSON as well
	// only duplicates it (2x to 9x the tokens on real replies). Use it only when the server sent no
	// text block; it stays available on CallToolResult.StructuredContent either way. A tool with an
	// MCP App view is the exception: its text is often only a title, so the caller adds the data
	// (withViewData).
	if len(structured) > 0 && !hasText {
		textParts = append(textParts, structuredContentLabel+string(structured))
		callResult.structuredInOutput = true
	}
	callResult.Output = strings.Join(textParts, "\n")
	if callResult.IsError && callResult.Output == "" {
		callResult.Output = toolErrorFallback
	}
	if callResult.Output == "" && len(callResult.GeneratedAttachments) == 0 {
		// Nothing usable: the caller shows the raw result instead, which leaves nothing out.
		return CallToolResult{}, false
	}
	if note := notShownNote(notShown); note != "" {
		callResult.Output = appendText(callResult.Output, "\n", note)
	}
	return callResult, true
}

// embeddedResource reads a "resource" block (an embedded resource). Text contents become
// model-visible text under a label naming the resource; blob contents become an attachment, with a
// line telling the model it was attached. ok is false when the block holds neither.
// A ui:// resource is an MCP App's interface, which is HTML for a view to run, not something to
// read: the model gets a line naming it instead (its view, if the tool has one, is loaded by URI).
// A blob goes through attachmentFromContentBlock as a synthetic "blob" block, so it gets the same
// decoding, size limit and naming as a top-level blob; a change to one changes both.
func (c *Client) embeddedResource(block map[string]any) (text string, att *models.FileAttachment, ok bool) {
	res, _ := block["resource"].(map[string]any)
	if res == nil {
		return "", nil, false
	}
	uri := strings.TrimSpace(anyString(res["uri"]))
	mimeType := strings.TrimSpace(anyString(res["mimeType"]))
	label := describeResource("Resource", uri, mimeType)
	if strings.HasPrefix(uri, "ui://") {
		return label + " is an app interface; its contents are left out of this result.", nil, true
	}
	if body, isText := res["text"].(string); isText && strings.TrimSpace(body) != "" {
		return label + ":\n" + strings.TrimRight(body, "\n"), nil, true
	}
	if blob := strings.TrimSpace(anyString(res["blob"])); blob != "" {
		if att := c.attachmentFromContentBlock("blob", map[string]any{"data": blob, "mimeType": mimeType}); att != nil {
			return label + " was attached as a file.", att, true
		}
	}
	return "", nil, false
}

// resourceLinkLine lists a "resource_link" block for the model. The client does not read it
// (resources/read), and the line says so, so the model does not assume it saw the contents.
// Whatever the wording, it must never suggest the link was opened.
func resourceLinkLine(block map[string]any) string {
	uri := strings.TrimSpace(anyString(block["uri"]))
	if uri == "" {
		return ""
	}
	name := strings.TrimSpace(anyString(block["title"]))
	if name == "" {
		name = strings.TrimSpace(anyString(block["name"]))
	}
	prefix := "Resource link"
	if name != "" {
		prefix += " " + fmt.Sprintf("%q", name)
	}
	return describeResource(prefix, uri, strings.TrimSpace(anyString(block["mimeType"]))) + " (not opened; its contents are not in this result)"
}

// describeResource is "<prefix> <uri> (<mime type>)", leaving out what is empty.
func describeResource(prefix, uri, mimeType string) string {
	out := prefix
	if uri != "" {
		out += " " + uri
	}
	if mimeType != "" {
		out += " (" + mimeType + ")"
	}
	return out
}

// notShownNote tells the model which content blocks it is not seeing, by type; "" when none.
func notShownNote(counts map[string]int) string {
	if len(counts) == 0 {
		return ""
	}
	types := make([]string, 0, len(counts))
	for t := range counts {
		types = append(types, t)
	}
	sort.Strings(types)
	parts := make([]string, 0, len(types))
	for _, t := range types {
		noun := "block"
		if counts[t] != 1 {
			noun = "blocks"
		}
		parts = append(parts, fmt.Sprintf("%d content %s of type %q", counts[t], noun, t))
	}
	return "(The tool returned " + strings.Join(parts, ", ") + " that could not be shown here.)"
}
