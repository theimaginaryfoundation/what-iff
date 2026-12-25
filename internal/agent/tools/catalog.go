package tools

import (
	"strings"

	"github.com/openai/openai-go/v3/responses"
)

// FunctionToolDefinition describes one provider-agnostic function tool.
// Provider packages project these specs into SDK-specific request types.
type FunctionToolDefinition struct {
	Spec             FunctionToolSpec
	HumanDescription string
	// UserGuide is a short user-facing overview of what the tool can do and which options it
	// takes, shown as the tool's tooltip in the chat Tools tab. It tells people what they can
	// ask for; keep it in step with the spec when parameters change.
	UserGuide      string
	AgentDefault   bool
	MoodOnly       bool
	UserToggleable bool
	// SandboxPolicy is what a sandboxed chat does with the tool (see SandboxPolicy). Declare it:
	// the zero value is SandboxNever.
	SandboxPolicy SandboxPolicy
	// Loadable tools follow the MCP tools' lifecycle: the model is not sent their definition until
	// it loads them in the chat with load_tools (they are listed by name in the developer context
	// instead), they stay loaded across turns, and they unload with unload_tools or when a
	// checkpoint finds them unused. For heavy tools whose schemas cost tokens on every request but
	// that most turns never call.
	Loadable bool
	// Group is the section the chat Tools tab lists a user-toggleable tool under. Every
	// user-toggleable tool declares one (TestUserToggleableToolsHaveAGroup); a build's own tools
	// should too, or they are listed under "Other".
	Group ToolGroup
	// RequiresApproval tools change something the person must OK first (ADR 0x042, enforced
	// approvals). The dispatcher, not the tool or the model, shows the person the exact change and
	// runs the tool only once they approve it. Such a tool is offered only on a turn someone can
	// answer, and it runs only through the approval gate: a plain handler of that name is refused.
	RequiresApproval bool
}

// ToolGroup is a section of the chat Tools tab. The web app orders and labels them.
type ToolGroup string

const (
	// ToolGroupMemory: what the personality remembers and looks up (memories, notes, entity pages).
	ToolGroupMemory ToolGroup = "memory"
	// ToolGroupFiles: the user's and the personality's files and diagrams.
	ToolGroupFiles ToolGroup = "files"
	// ToolGroupActivities: things the personality does out in the world or makes (search, images,
	// code).
	ToolGroupActivities ToolGroup = "activities"
	// ToolGroupAutomation: work handed off or scheduled (sub-agents, jobs).
	ToolGroupAutomation ToolGroup = "automation"
	// ToolGroupSetup: changes to how the personality works (personalities, modes, skills,
	// connectors).
	ToolGroupSetup ToolGroup = "setup"
	// ToolGroupSystem: information about the app and the account (lists, usage, docs).
	ToolGroupSystem ToolGroup = "system"
)

var functionToolCatalog = []FunctionToolDefinition{
	{Spec: UpdateScratchpadToolSpec, HumanDescription: "Add to this personality's working notes, which carry over to every thread with this personality.", UserGuide: "Your personality keeps their own notes here: your preferences, their tone and their habits. Changes carry over to every thread with this personality (sandboxed threads keep their own). Ask to have something noted, or for a change in how they behave.", AgentDefault: true, UserToggleable: true, Group: ToolGroupMemory, SandboxPolicy: SandboxAllowed},
	{Spec: CreateMemoryToolSpec, HumanDescription: "Save useful information to memory for this thread or across future threads, and add facts about people, places and projects to their entity pages.", UserGuide: "Ask to remember a fact or preference. Say if it's only for this thread. A fact about someone or something is also added to their page under Memories > Entities; pages you edited yourself are never changed this way.", AgentDefault: true, UserToggleable: true, Group: ToolGroupMemory, SandboxPolicy: SandboxAllowed},
	// The door in a sandboxed thread's wall: offered only where the owner opened one
	// (disableLookOutsideWithoutDoor), so it is not in the Tools tab of every thread.
	{Spec: LookOutsideToolSpec, HumanDescription: "Look in your memories for something this sandboxed thread needs. Only what your rule lets in comes back.", UserGuide: "Sandboxed threads with a door only. The agent looks for something in your memories and gets what your rule lets in. Private things stay out, and what WhatIff can't tell waits for you.", AgentDefault: true, UserToggleable: false, Group: ToolGroupMemory, SandboxPolicy: SandboxAllowed},
	{Spec: ArchiveMemoryToolSpec, HumanDescription: "Archive a wrong or outdated memory so it is no longer recalled. Nothing is deleted; you can restore it.", UserGuide: "Tell your personality a memory is wrong or out of date (\"I moved out of Berlin\") and it archives it. Nothing is deleted: restore it from the Archived view, or Undo in Merge history, which shows the reason. Starred memories stay.", AgentDefault: true, UserToggleable: true, Group: ToolGroupMemory, SandboxPolicy: SandboxNever, Loadable: true},
	{Spec: ListToolSpec, HumanDescription: "Browse available models, personalities, skills, files, threads, jobs, and MCP servers.", UserGuide: "Browses your threads (including archived and imported ones), files, scheduled jobs, personalities, skills, models and this thread's MCP servers. Ask for threads about a topic, then read one with Find Context.", AgentDefault: true, UserToggleable: true, Group: ToolGroupSystem, SandboxPolicy: SandboxAllowed},
	{Spec: ListMoodsToolSpec, AgentDefault: true, MoodOnly: true, UserToggleable: false, SandboxPolicy: SandboxAllowed},
	{Spec: ChangeMoodToolSpec, AgentDefault: true, MoodOnly: true, UserToggleable: false, SandboxPolicy: SandboxAllowed},
	{Spec: RunSubagentToolSpec, HumanDescription: "Run a focused sub-agent with an optional personality, model, or skills and return its result.", UserGuide: "Hands one task to a helper, optionally with a different personality, model or skills, and brings back the answer. The helper sees only the task, not this thread. Good for a second opinion, or heavy research a smaller, cheaper model can do.", AgentDefault: true, UserToggleable: true, Group: ToolGroupAutomation, SandboxPolicy: SandboxDefaultOff, Loadable: true},
	{Spec: MoveFilesToolSpec, HumanDescription: "Sort gallery files into folders, or rename them.", UserGuide: "Moves images and other files into gallery folders such as \"charts\", or back out, and renames them. Ask it to tidy recurring files (\"put this week's charts in a charts folder\") or to give meaningless file names useful ones. Only labels change.", AgentDefault: true, UserToggleable: true, Group: ToolGroupFiles, SandboxPolicy: SandboxNever},
	{Spec: GenerateImageToolSpec, HumanDescription: "Create an image from a written description. Choose your default model.", UserGuide: "Creates up to 4 images at a time. Choose square, landscape or portrait, and low, medium or high quality (higher quality costs more). Ask for a few options or a specific style.", AgentDefault: true, UserToggleable: true, Group: ToolGroupActivities, SandboxPolicy: SandboxDefaultOff, Loadable: true},
	// Expression portraits for the thread's own personality (the Generate-expressions flow, agent side).
	// Never in a sandbox: they change the personality, which is shared with the owner's other chats.
	{Spec: GenerateExpressionsToolSpec, HumanDescription: "Generate expression portraits for this personality as candidates the user keeps or discards.", UserGuide: "Makes up to nine expression portraits (happy, sad, smug...) for this personality, in the style of its cover or an image you name. They show as a card in the chat where you keep or discard each one. Uses image credits.", AgentDefault: true, UserToggleable: true, Group: ToolGroupActivities, SandboxPolicy: SandboxNever, Loadable: true},
	{Spec: CreateAgentJobToolSpec, HumanDescription: "Create a one-time, recurring or repeated task using natural-language timing. Run it in the current or a new thread, optionally with a different model or skills.", UserGuide: "Schedules a one-time or repeating task in plain language (\"in 2 hours\", \"every weekday at 8am\", \"every 30 minutes, 5 times\"). It can post in this thread or its own, with a chosen model or skills. Manage jobs under Config > Jobs.", AgentDefault: true, UserToggleable: true, Group: ToolGroupAutomation, SandboxPolicy: SandboxNever, Loadable: true},
	{Spec: UpdateAgentJobToolSpec, HumanDescription: "Change an existing scheduled task: its timing, wording, thread, model or skills, or pause and resume it.", UserGuide: "Edits a job that already exists instead of making a new one: \"move my morning check-in to 9\", \"post that reminder in this thread instead\", \"pause the weekly summary\". You can see every change under Config > Jobs.", AgentDefault: true, UserToggleable: true, Group: ToolGroupAutomation, SandboxPolicy: SandboxNever, Loadable: true},
	// Agent files and the entity wiki (ADR 0x034). Loadable: most turns never touch them.
	{Spec: AgentFileReadToolSpec, HumanDescription: "Read a text file front to back, or pull out the section under a heading.", UserGuide: "Reads your text files and the ones your personalities keep (notes, journals, drafts) in full, a page at a time, or jumps to one section by its heading. It never changes your files.", AgentDefault: true, UserToggleable: true, Group: ToolGroupFiles, SandboxPolicy: SandboxNever, Loadable: true},
	{Spec: AgentFileWriteToolSpec, HumanDescription: "Create and change the personality's own text files: notes, journals, drafts and checklists.", UserGuide: "Lets a personality keep its own files: create, add to, edit, copy, move or delete them. They show in your gallery. Of your files, it can only edit the text of one you mention it in a comment on.", AgentDefault: true, UserToggleable: true, Group: ToolGroupFiles, SandboxPolicy: SandboxNever, Loadable: true},
	// draw.io diagrams by element (ADR 0x049); the same files, ownership and grants as agent_file_write.
	{Spec: DiagramToolSpec, HumanDescription: "Create and change draw.io diagrams by element: boxes, connectors, swimlanes and notes.", UserGuide: "Lets a personality draw diagrams you can open and edit in your files: flowcharts, process maps with swimlanes, sketches with notes. It lays out new ones itself, and of your diagrams it only changes one you mention it in a comment on.", AgentDefault: true, UserToggleable: true, Group: ToolGroupFiles, SandboxPolicy: SandboxNever, Loadable: true},
	// Comments on the user's files (ADR 0x046). Not loadable: a comment that mentions the agent
	// arrives as a message the agent should be able to answer in the thread straight away.
	{Spec: FileCommentsToolSpec, HumanDescription: "Read, reply to, add and resolve comments on your files.", UserGuide: "Lets a personality take part in the comments on your files: read the threads, reply where you mention it, comment on the text it is about, and resolve threads once they are dealt with. Comments show beside the file and as links on its messages.", AgentDefault: true, UserToggleable: true, Group: ToolGroupFiles, SandboxPolicy: SandboxNever},
	{Spec: EntityGetToolSpec, HumanDescription: "Look up entity pages about people, places and projects by name or name prefix, following their [[links]].", UserGuide: "Reads the short wiki pages your personalities keep about people, places, projects and other things, by name, or lists the names that start with a few letters. Pages link to each other, so it can follow a trail. See and edit them under Memories > Entities.", AgentDefault: true, UserToggleable: true, Group: ToolGroupMemory, SandboxPolicy: SandboxNever, Loadable: true},
	{Spec: EntityWriteToolSpec, HumanDescription: "Write, update, add to or delete an entity page about a person, place, project or other thing.", UserGuide: "Rewrites, condenses or deletes the short linked pages about people, places and projects (new facts reach them through memories). Pages follow memory pinning. A page an agent deletes is archived, and you can restore it under Memories > Entities.", AgentDefault: true, UserToggleable: true, Group: ToolGroupMemory, SandboxPolicy: SandboxNever, Loadable: true},
	{Spec: LoadToolsToolSpec, HumanDescription: "Load built-in or MCP tools into this chat. Loaded tools persist across turns until unloaded.", AgentDefault: true, UserToggleable: false, SandboxPolicy: SandboxAllowed},
	// Skills (ADR 0x035): offered only when the chat has skills in scope (see buildTurnToolPolicy);
	// never in a sandbox, which sees no account content.
	{Spec: LoadSkillToolSpec, HumanDescription: "Load a skill's instructions into this thread when a task calls for it. Loaded skills persist across turns until unloaded.", AgentDefault: true, UserToggleable: false, SandboxPolicy: SandboxNever},
	{Spec: UnloadSkillToolSpec, HumanDescription: "Unload skills loaded earlier in this thread.", AgentDefault: true, UserToggleable: false, SandboxPolicy: SandboxNever},
	{Spec: UnloadToolsToolSpec, HumanDescription: "Unload previously loaded built-in or MCP tools from this chat.", AgentDefault: true, UserToggleable: false, SandboxPolicy: SandboxAllowed},
	// First-party web search (ADR 0x021). Not user-toggleable here: GetAvailableTools already lists
	// web_search for the toggle, and fetch_page follows it. The per-turn policy hides both when no
	// backend is configured.
	{Spec: WebSearchFunctionToolSpec, AgentDefault: true, SandboxPolicy: SandboxDefaultOff, Loadable: true},
	{Spec: FetchPageToolSpec, AgentDefault: true, SandboxPolicy: SandboxDefaultOff, Loadable: true},
	// Personalities (enforced approvals): never in a sandbox, which sees no account content.
	{Spec: CreatePersonalityToolSpec, HumanDescription: "Create a new personality, after you approve its name and prompt.", UserGuide: "Ask for a new personality and describe who they should be. You see the exact name and prompt before anything is created, and nothing happens until you approve it.", AgentDefault: true, UserToggleable: true, Group: ToolGroupSetup, SandboxPolicy: SandboxNever, Loadable: true, RequiresApproval: true},
	{Spec: UpdatePersonalityToolSpec, HumanDescription: "Change this personality's own prompt, name or expression labels, after you approve the exact change.", UserGuide: "Ask the personality to change how it behaves for good, rename itself or relabel its expressions. You see a before and after of every change and nothing is saved until you approve it. Prompt changes can be undone from Memory Manager > Compaction log.", AgentDefault: true, UserToggleable: true, Group: ToolGroupSetup, SandboxPolicy: SandboxNever, Loadable: true, RequiresApproval: true},
	// Connectors: turn on an installed connector the thread lacks. Loadable like the other
	// approval tools (the developer note hints at it when a tool seems missing); never in a
	// sandbox, which sees no account connectors.
	{Spec: EnableConnectorsToolSpec, HumanDescription: "Turn on one of your installed connectors for this thread when a task needs it, after you approve.", UserGuide: "When you ask for something one of your connectors can do but it isn't on in this thread, the agent can ask to turn it on. You approve each one, unless you've set that connector to let agents turn it on without asking.", AgentDefault: true, UserToggleable: true, Group: ToolGroupSetup, SandboxPolicy: SandboxNever, Loadable: true, RequiresApproval: true},
	// Modes and skills (enforced approvals): creating one, or changing what one holds, shows the
	// person an approval card; adding to one (a context line, an attached skill, more instructions)
	// runs straight away. Never in a sandbox, which sees no account content.
	{Spec: CreateModeToolSpec, HumanDescription: "Create a new mode for this personality, after you approve it.", UserGuide: "When a thread settles into a kind of work that will come up again (cooking, system design, writing), the personality can propose a mode for it: its standing context, skills and model. You see the whole mode and nothing is created until you approve it.", AgentDefault: true, UserToggleable: true, Group: ToolGroupSetup, SandboxPolicy: SandboxNever, Loadable: true, RequiresApproval: true},
	{Spec: UpdateModeToolSpec, HumanDescription: "Add to a mode's context and skills as it learns; edits, renames and model changes need your approval.", UserGuide: "Keeps your modes current: the personality adds facts that matter in a mode (\"gluten-free household\" in Cooking) and attaches skills, and tells you. Changing or removing anything, renaming or changing the model shows you a before and after to approve.", AgentDefault: true, UserToggleable: true, Group: ToolGroupSetup, SandboxPolicy: SandboxNever, Loadable: true, RequiresApproval: true},
	{Spec: CreateSkillToolSpec, HumanDescription: "Save how you want a recurring task done as a skill, after you approve it.", UserGuide: "When you explain how you like something done (a shopping list, a Slack post, a report format), the personality can offer to save it as a skill and load it whenever that task comes up again. You see the skill and nothing is saved until you approve it.", AgentDefault: true, UserToggleable: true, Group: ToolGroupSetup, SandboxPolicy: SandboxNever, Loadable: true, RequiresApproval: true},
	{Spec: UpdateSkillToolSpec, HumanDescription: "Add to a skill's instructions when it was missing something; edits need your approval.", UserGuide: "When a skill turns out to be missing a step, the personality adds it and tells you. Rewriting or removing instructions, or renaming the skill, shows you a before and after to approve. It never changes a skill's connectors or permissions.", AgentDefault: true, UserToggleable: true, Group: ToolGroupSetup, SandboxPolicy: SandboxNever, Loadable: true, RequiresApproval: true},
	{Spec: RecallToolSpec, HumanDescription: "Search or read your memories, files, thread summaries and past threads.", UserGuide: "Ask a question about past threads, memories or files and get an answer with sources. It can also catch up on your other threads since you last talked, read a whole thread or file, look back over a time range, show bookmarks, or say where a memory came from.", AgentDefault: true, UserToggleable: true, Group: ToolGroupMemory, SandboxPolicy: SandboxAllowed},
}

func FunctionToolCatalog() []FunctionToolDefinition {
	catalog := mergedFunctionToolCatalog()
	out := make([]FunctionToolDefinition, len(catalog))
	copy(out, catalog)
	return out
}

func AgentFunctionToolSpecs(includeMoodTools bool) []FunctionToolSpec {
	catalog := mergedFunctionToolCatalog()
	specs := make([]FunctionToolSpec, 0, len(catalog))
	for _, def := range catalog {
		if !def.AgentDefault {
			continue
		}
		if def.MoodOnly && !includeMoodTools {
			continue
		}
		specs = append(specs, def.Spec)
	}
	return specs
}

// LoadableFunctionToolNames lists the catalog tools that must be loaded before the model is sent
// their definitions (see FunctionToolDefinition.Loadable), with the one-line summary the developer
// context shows for each.
func LoadableFunctionToolNames() map[string]string {
	out := map[string]string{}
	for _, def := range mergedFunctionToolCatalog() {
		if def.Loadable {
			out[def.Spec.Name] = loadableToolSummary(def)
		}
	}
	return out
}

// loadableToolSummary is the tool's human description, or else the first sentence of its model
// description.
func loadableToolSummary(def FunctionToolDefinition) string {
	if d := strings.TrimSpace(def.HumanDescription); d != "" {
		return d
	}
	d := strings.TrimSpace(def.Spec.Description)
	if i := strings.Index(d, ". "); i >= 0 {
		return d[:i+1]
	}
	return d
}

// ToolRequiresApproval reports whether the named catalog tool may only run through the approval
// gate (FunctionToolDefinition.RequiresApproval).
func ToolRequiresApproval(name string) bool {
	for _, def := range mergedFunctionToolCatalog() {
		if def.Spec.Name == name {
			return def.RequiresApproval
		}
	}
	return false
}

// ApprovalRequiredToolNames lists the catalog tools that need the person's approval to run.
func ApprovalRequiredToolNames() []string {
	var out []string
	for _, def := range mergedFunctionToolCatalog() {
		if def.RequiresApproval {
			out = append(out, def.Spec.Name)
		}
	}
	return out
}

func UserToggleableFunctionToolSpecs() []FunctionToolSpec {
	catalog := mergedFunctionToolCatalog()
	specs := make([]FunctionToolSpec, 0, len(catalog))
	for _, def := range catalog {
		if def.UserToggleable {
			specs = append(specs, def.Spec)
		}
	}
	return specs
}

func ExecutableFunctionToolSpecs() []FunctionToolSpec {
	catalog := mergedFunctionToolCatalog()
	specs := make([]FunctionToolSpec, 0, len(catalog))
	for _, def := range catalog {
		specs = append(specs, def.Spec)
	}
	return specs
}

func OpenAIFunctionTools(specs []FunctionToolSpec) []responses.ToolUnionParam {
	out := make([]responses.ToolUnionParam, 0, len(specs))
	for _, spec := range specs {
		out = append(out, OpenAIToolUnionParam(spec))
	}
	return out
}

var (
	UpdateScratchpadTool = OpenAIToolUnionParam(UpdateScratchpadToolSpec)
	CreateMemoryTool     = OpenAIToolUnionParam(CreateMemoryToolSpec)
	ListToolParam        = OpenAIToolUnionParam(ListToolSpec)
	MoveFilesToolParam   = OpenAIToolUnionParam(MoveFilesToolSpec)
	ListMoodsTool        = OpenAIToolUnionParam(ListMoodsToolSpec)
	ChangeMoodTool       = OpenAIToolUnionParam(ChangeMoodToolSpec)
	RunSubagentTool      = OpenAIToolUnionParam(RunSubagentToolSpec)
	GenerateImageTool    = OpenAIToolUnionParam(GenerateImageToolSpec)
	CreateAgentJobTool   = OpenAIToolUnionParam(CreateAgentJobToolSpec)
	RecallToolParam      = OpenAIToolUnionParam(RecallToolSpec)
)
