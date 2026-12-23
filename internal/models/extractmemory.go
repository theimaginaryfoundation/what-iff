package models

type ExtractedMemory struct {
	Content    string           `json:"content" jsonschema_description:"The content of the memory"`
	Scope      string           `json:"scope" jsonschema_description:"The scope of the memory. e.g. 'User' or 'Chat'" jsonschema:"enum=User,enum=Chat"`
	Confidence MemoryConfidence `json:"confidence" jsonschema_description:"How confident you are that this memory is factually correct and durable." jsonschema:"enum=low,enum=medium,enum=high"`
	// Speaker is set only by the relay-thread extraction variant (ExtractedRelayMemory): the
	// display name of the person the memory came from. It is not part of the default schema.
	Speaker string `json:"-"`
	// About is set only by checkpoint extraction (ExtractedCheckpointMemory): the subjects whose
	// entity pages the fact is filed under (ADR 0x059). It is not part of the default schema.
	About []string `json:"-"`
}

type ExtractedMemoryResponse struct {
	Memories []ExtractedMemory `json:"memories"`
}

// ExtractedCheckpointMemory is the extraction schema variant used at a checkpoint of an ordinary
// chat, where a fact can also go on entity pages (ADR 0x058 Tier 2). It adds the fact's subjects. A
// relay thread, a sandboxed chat and an import touch no page, so their schemas do not ask.
type ExtractedCheckpointMemory struct {
	Content    string           `json:"content" jsonschema_description:"The content of the memory"`
	Scope      string           `json:"scope" jsonschema_description:"The scope of the memory. e.g. 'User' or 'Chat'" jsonschema:"enum=User,enum=Chat"`
	Confidence MemoryConfidence `json:"confidence" jsonschema_description:"How confident you are that this memory is factually correct and durable." jsonschema:"enum=low,enum=medium,enum=high"`
	About      []string         `json:"about" jsonschema_description:"Up to 3 names of the specific people, places, projects or things this memory is about, as you would title a page about each (for example 'Dana Lee' or 'Project Orchard'). The fact is also added to each one's page. Never the user or yourself, and not general topics. Empty when it is about nobody and nothing in particular, or when the scope is Chat."`
}

// ExtractedCheckpointMemoryResponse is the response of the checkpoint extraction variant.
type ExtractedCheckpointMemoryResponse struct {
	Memories []ExtractedCheckpointMemory `json:"memories"`
}

// ToExtracted converts the checkpoint variant to ExtractedMemory, keeping the subjects.
func (r ExtractedCheckpointMemoryResponse) ToExtracted() []ExtractedMemory {
	out := make([]ExtractedMemory, 0, len(r.Memories))
	for _, m := range r.Memories {
		out = append(out, ExtractedMemory{
			Content:    m.Content,
			Scope:      m.Scope,
			Confidence: m.Confidence,
			About:      m.About,
		})
	}
	return out
}

// ExtractedRelayMemory is the extraction schema variant used in a relay thread (Discord, Buzz or
// Slack), where the people talking are labelled by name ("alice (Slack, #general): ..."), not the
// account owner. It adds the speaker each memory came from.
type ExtractedRelayMemory struct {
	Content    string           `json:"content" jsonschema_description:"The content of the memory"`
	Scope      string           `json:"scope" jsonschema_description:"The scope of the memory. e.g. 'User' or 'Chat'" jsonschema:"enum=User,enum=Chat"`
	Confidence MemoryConfidence `json:"confidence" jsonschema_description:"How confident you are that this memory is factually correct and durable." jsonschema:"enum=low,enum=medium,enum=high"`
	Speaker    string           `json:"speaker" jsonschema_description:"The display name of the person this memory came from, exactly as labelled before the parenthesis in their message (alice in 'alice (Slack, #general): ...'). Use an empty string when it is unclear or the memory is your own observation."`
}

// ExtractedRelayMemoryResponse is the response of the relay-thread extraction variant.
type ExtractedRelayMemoryResponse struct {
	Memories []ExtractedRelayMemory `json:"memories"`
}

// ToExtracted converts the relay variant to ExtractedMemory, keeping the speaker.
func (r ExtractedRelayMemoryResponse) ToExtracted() []ExtractedMemory {
	out := make([]ExtractedMemory, 0, len(r.Memories))
	for _, m := range r.Memories {
		out = append(out, ExtractedMemory{
			Content:    m.Content,
			Scope:      m.Scope,
			Confidence: m.Confidence,
			Speaker:    m.Speaker,
		})
	}
	return out
}

// RetrievalPlan is the extended context depth's planning output (ADR 0x056 §4): the memory query
// plus hints for the other sources, from the same single utility call. Standard depth keeps
// MemoryQuery, so its call is unchanged.
type RetrievalPlan struct {
	Query         string   `json:"query" jsonschema_description:"The semantic search query for memories and past conversation summaries; empty when should_enrich is false"`
	ShouldEnrich  bool     `json:"should_enrich" jsonschema_description:"Whether the message would benefit from recalled memories and past conversations"`
	Names         []string `json:"names" jsonschema_description:"Names of specific people, places, pets, projects, files or other things the message refers to, as written; empty when none"`
	AboutDocument bool     `json:"about_document" jsonschema_description:"Whether the message is about a document or file the user shared"`
	RefersBack    bool     `json:"refers_back" jsonschema_description:"Whether the message refers back to something said earlier in this conversation"`
}

type MemoryQuery struct {
	Query        string `json:"query" jsonschema_description:"The query to search for memories"`
	ShouldEnrich bool   `json:"should_enrich" jsonschema_description:"Whether to message the message context with the memories based on the user message"`
}
