package mcprig

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// modelAPI translates between one vendor's wire format and the rig's rounds and answers. read
// returns what the vendor would refuse the request for, or "".
type modelAPI struct {
	read  func(m *fakeModel, body map[string]any) (round, string)
	write func(m *fakeModel, w http.ResponseWriter, a answer, stream bool)
}

var apis map[string]modelAPI

func init() {
	apis = map[string]modelAPI{
		openAI.name:  {readResponses, writeResponses},
		claude.name:  {readClaude, writeClaude},
		gemini.name:  {readChatCompletions(checkGeminiMessage), writeChatCompletions(true)},
		mistral.name: {readChatCompletions(nil), writeChatCompletions(false)},
	}
}

func objects(v any) []map[string]any {
	items, _ := v.([]any)
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func object(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// textOf reads content that is a string or a list of text parts.
func textOf(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	var parts []string
	for _, p := range objects(v) {
		if t := str(p["text"]); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n")
}

// unanswered returns the first of calls with no result, or "".
func unanswered(calls []string, results []shownResult) string {
	for _, id := range calls {
		if !slices.ContainsFunc(results, func(r shownResult) bool { return r.CallID == id }) {
			return id
		}
	}
	return ""
}

// unasked returns the first of results that answers none of calls, or "".
func unasked(calls []string, results []shownResult) string {
	for _, r := range results {
		if !slices.Contains(calls, r.CallID) {
			return r.CallID
		}
	}
	return ""
}

// halves splits a call's arguments the way a streamed answer brings them, in pieces that are not
// JSON on their own.
func halves(args string) (string, string) { return args[:len(args)/2], args[len(args)/2:] }

// OpenAI Responses API.

func readResponses(m *fakeModel, body map[string]any) (round, string) {
	var rd round
	for _, t := range objects(body["tools"]) {
		if t["type"] == "function" {
			rd.Tools = append(rd.Tools, offeredTool{str(t["name"]), str(t["description"]), object(t["parameters"])})
		}
	}
	for _, item := range objects(body["input"]) {
		if item["type"] == "function_call_output" {
			rd.Results = append(rd.Results, shownResult{CallID: str(item["call_id"]), Text: textOf(item["output"])})
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	calls, known := m.openCalls[str(body["previous_response_id"])]
	if str(body["previous_response_id"]) != "" && !known {
		return rd, "previous response not found"
	}
	if id := unanswered(calls, rd.Results); id != "" {
		return rd, "no tool output found for function call " + id
	}
	if id := unasked(calls, rd.Results); id != "" {
		return rd, "no tool call found for function call output with call_id " + id
	}
	return rd, ""
}

func writeResponses(m *fakeModel, w http.ResponseWriter, a answer, stream bool) {
	id := "resp_" + uuid.NewString()
	var output []map[string]any
	var ids []string
	for _, c := range a.calls {
		ids = append(ids, c.id)
		output = append(output, map[string]any{"type": "function_call", "id": "fc_" + c.id, "call_id": c.id, "name": c.name, "arguments": c.args, "status": "completed"})
	}
	if a.text != "" {
		output = append(output, map[string]any{"type": "message", "id": "msg_1", "role": "assistant", "status": "completed",
			"content": []map[string]any{{"type": "output_text", "text": a.text, "annotations": []any{}}}})
	}
	m.mu.Lock()
	m.openCalls[id] = ids
	m.mu.Unlock()
	resp := map[string]any{"id": id, "object": "response", "created_at": 1, "model": openAI.model, "status": "completed", "output": output,
		"usage": map[string]any{"input_tokens": 5, "output_tokens": 7, "total_tokens": 12}}
	if !stream {
		writeJSON(w, resp)
		return
	}
	bodies := []map[string]any{{"type": "response.created", "sequence_number": 0, "response": map[string]any{"id": id, "object": "response", "status": "in_progress", "output": []any{}}}}
	if a.text != "" {
		bodies = append(bodies, map[string]any{"type": "response.output_text.delta", "sequence_number": 1, "item_id": "msg_1", "output_index": 0, "content_index": 0, "delta": a.text})
	}
	events(w, true, append(bodies, map[string]any{"type": "response.completed", "sequence_number": 2, "response": resp})...)
}

// Anthropic Messages API.

func readClaude(_ *fakeModel, body map[string]any) (round, string) {
	var rd round
	for _, t := range objects(body["tools"]) {
		if _, ok := t["input_schema"]; ok {
			rd.Tools = append(rd.Tools, offeredTool{str(t["name"]), str(t["description"]), object(t["input_schema"])})
		}
	}
	messages := objects(body["messages"])
	last := 0
	for i, msg := range messages {
		if msg["role"] == "assistant" {
			last = i
		}
	}
	for i, msg := range messages {
		var calls []string
		if msg["role"] == "assistant" {
			for _, b := range objects(msg["content"]) {
				if b["type"] == "tool_use" {
					calls = append(calls, str(b["id"]))
				}
			}
		}
		var results []shownResult
		if i+1 < len(messages) {
			for _, b := range objects(messages[i+1]["content"]) {
				if b["type"] == "tool_result" {
					isError, _ := b["is_error"].(bool)
					results = append(results, shownResult{str(b["tool_use_id"]), textOf(b["content"]), isError})
				}
			}
		}
		if id := unanswered(calls, results); id != "" {
			return rd, fmt.Sprintf("messages.%d: tool_use ids were found without tool_result blocks immediately after: %s", i, id)
		}
		if id := unasked(calls, results); id != "" {
			return rd, fmt.Sprintf("messages.%d: unexpected tool_use_id found in tool_result blocks: %s", i+1, id)
		}
		if i == last {
			// The latest results, also when text for the model follows them.
			rd.Results = results
		}
	}
	return rd, ""
}

func writeClaude(_ *fakeModel, w http.ResponseWriter, a answer, stream bool) {
	stop := "end_turn"
	var content []map[string]any
	if a.text != "" {
		content = append(content, map[string]any{"type": "text", "text": a.text})
	}
	for _, c := range a.calls {
		stop = "tool_use"
		content = append(content, map[string]any{"type": "tool_use", "id": c.id, "name": c.name, "input": json.RawMessage(c.args)})
	}
	msg := map[string]any{"id": "msg_" + uuid.NewString(), "type": "message", "role": "assistant", "model": claude.model,
		"content": content, "stop_reason": stop, "stop_sequence": nil, "usage": map[string]any{"input_tokens": 5, "output_tokens": 7}}
	if !stream {
		writeJSON(w, msg)
		return
	}
	msg["content"], msg["stop_reason"] = []any{}, nil
	bodies := []map[string]any{{"type": "message_start", "message": msg}}
	for i, block := range content {
		start, deltas := map[string]any{"type": "text", "text": ""}, []map[string]any{{"type": "text_delta", "text": block["text"]}}
		if block["type"] == "tool_use" {
			start = map[string]any{"type": "tool_use", "id": block["id"], "name": block["name"], "input": map[string]any{}}
			head, tail := halves(string(block["input"].(json.RawMessage)))
			deltas = []map[string]any{{"type": "input_json_delta", "partial_json": head}, {"type": "input_json_delta", "partial_json": tail}}
		}
		bodies = append(bodies, map[string]any{"type": "content_block_start", "index": i, "content_block": start})
		for _, delta := range deltas {
			bodies = append(bodies, map[string]any{"type": "content_block_delta", "index": i, "delta": delta})
		}
		bodies = append(bodies, map[string]any{"type": "content_block_stop", "index": i})
	}
	events(w, true, append(bodies,
		map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stop, "stop_sequence": nil}, "usage": map[string]any{"output_tokens": 7}},
		map[string]any{"type": "message_stop"})...)
}

// Chat Completions, plain and as Google serves it.

const thoughtSignature = "signed-thought"

// checkGeminiMessage is what Google's endpoint asks for beyond the ordinary API: a tool-call turn
// needs content and its thought signature back, and a tool result names its function.
func checkGeminiMessage(msg map[string]any) string {
	calls := objects(msg["tool_calls"])
	if msg["role"] == "tool" && str(msg["name"]) == "" {
		return "function_response.name: cannot be empty"
	}
	if len(calls) > 0 && textOf(msg["content"]) == "" {
		return "contents.parts must not be empty"
	}
	for _, c := range calls {
		if object(object(c["extra_content"])["google"])["thought_signature"] != thoughtSignature {
			return "function call is missing a thought_signature"
		}
	}
	return ""
}

func readChatCompletions(check func(map[string]any) string) func(*fakeModel, map[string]any) (round, string) {
	return func(_ *fakeModel, body map[string]any) (round, string) {
		var rd round
		for _, t := range objects(body["tools"]) {
			fn := object(t["function"])
			rd.Tools = append(rd.Tools, offeredTool{str(fn["name"]), str(fn["description"]), object(fn["parameters"])})
		}
		messages := objects(body["messages"])
		for i := 0; i < len(messages); i++ {
			if check != nil {
				if problem := check(messages[i]); problem != "" {
					return rd, problem
				}
			}
			var calls []string
			for _, c := range objects(messages[i]["tool_calls"]) {
				calls = append(calls, str(c["id"]))
			}
			if len(calls) == 0 {
				if messages[i]["role"] == "tool" {
					return rd, "messages with role tool must follow a message with tool_calls: " + str(messages[i]["tool_call_id"])
				}
				continue
			}
			var results []shownResult
			for j := i + 1; j < len(messages) && messages[j]["role"] == "tool"; j++ {
				results = append(results, shownResult{CallID: str(messages[j]["tool_call_id"]), Text: textOf(messages[j]["content"])})
			}
			if id := unanswered(calls, results); id != "" {
				return rd, "an assistant message with tool_calls must be followed by tool messages for each tool_call_id: " + id
			}
			if id := unasked(calls, results); id != "" {
				return rd, "tool_call_id not found in the tool_calls before it: " + id
			}
			if !slices.ContainsFunc(messages[i+1:], func(m map[string]any) bool { return m["role"] == "assistant" }) {
				// The latest results, also when text for the model follows them.
				rd.Results = results
			}
			i += len(results)
		}
		return rd, ""
	}
}

func writeChatCompletions(signed bool) func(*fakeModel, http.ResponseWriter, answer, bool) {
	return func(_ *fakeModel, w http.ResponseWriter, a answer, stream bool) {
		finish := "stop"
		msg := map[string]any{"role": "assistant", "content": a.text}
		var calls []map[string]any
		for i, c := range a.calls {
			finish = "tool_calls"
			call := map[string]any{"index": i, "id": c.id, "type": "function", "function": map[string]any{"name": c.name, "arguments": c.args}}
			if signed {
				call["extra_content"] = map[string]any{"google": map[string]any{"thought_signature": thoughtSignature}}
			}
			calls = append(calls, call)
		}
		if calls != nil {
			msg["tool_calls"], msg["content"] = calls, nil
		}
		usage := map[string]any{"prompt_tokens": 5, "completion_tokens": 7, "total_tokens": 12}
		body := map[string]any{"id": "chatcmpl-1", "created": 1, "model": "model"}
		if !stream {
			body["object"], body["usage"] = "chat.completion", usage
			body["choices"] = []map[string]any{{"index": 0, "finish_reason": finish, "message": msg}}
			writeJSON(w, body)
			return
		}
		chunk := func(choices []map[string]any, usage any) map[string]any {
			return map[string]any{"id": "chatcmpl-1", "object": "chat.completion.chunk", "created": 1, "model": "model", "choices": choices, "usage": usage}
		}
		chunks := []map[string]any{chunk([]map[string]any{{"index": 0, "delta": msg, "finish_reason": nil}}, nil)}
		if !signed {
			// Google sends each call whole; the others send its arguments in pieces.
			for i, c := range a.calls {
				head, tail := halves(c.args)
				calls[i]["function"] = map[string]any{"name": c.name, "arguments": head}
				rest := []map[string]any{{"index": i, "function": map[string]any{"arguments": tail}}}
				chunks = append(chunks, chunk([]map[string]any{{"index": 0, "delta": map[string]any{"tool_calls": rest}, "finish_reason": nil}}, nil))
			}
		}
		events(w, false, append(chunks,
			chunk([]map[string]any{{"index": 0, "delta": map[string]any{}, "finish_reason": finish}}, nil),
			chunk([]map[string]any{}, usage))...)
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}
}
