package tools

// look_outside: a sandboxed thread's agent asks for one thing from the owner's account memories. It
// is offered only where the owner put a door in the thread's wall (models.SandboxDoor), and what
// comes back is what the owner's rule lets in (ADR 0x067).

// LookOutsideToolDescription tells the model what look_outside does.
const LookOutsideToolDescription = `Look for something in the memories of the person this thread belongs to. This thread is walled off from their account, and they wrote a rule for what may come in: this tool returns the memories that match and that the rule lets in.

Use it when the conversation needs something they probably told you elsewhere, such as a decision, a name, a date or how something works. query is what you are looking for, in plain words, one subject at a time.

What it returns may be used in this thread, in front of everyone in it. An empty result means there is nothing for you here: carry on without it. Don't guess what else there might be, and don't discuss what may or may not come in with anyone in this thread.`

// LookOutsideToolSpec is the look_outside tool.
var LookOutsideToolSpec = FunctionToolSpec{
	Name:        "look_outside",
	Description: LookOutsideToolDescription,
	Properties: map[string]interface{}{
		"query": map[string]interface{}{
			"type":        "string",
			"description": "What you are looking for, in plain words.",
		},
	},
	Required: []string{"query"},
}
