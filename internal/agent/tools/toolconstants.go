package tools

import "github.com/theimaginaryfoundation/what-iff/internal/models"

// Tool name constants used for disabled-tool matching.
const (
	ToolNameWebSearch = "web_search"
)

// Short descriptions of the web_search toggle for the /api/tools listing and the first-chat
// greeting. Full FunctionToolSpec descriptions are written for the model, not the user. The
// copy depends on which web search is running (ADR 0x021): first-party search can also read
// pages, while vendor-native search depends on the chat's model.
const (
	WebSearchDescriptionFirstParty = "Look up current information (news, scores, prices, releases) and read web pages you share or it finds."
	WebSearchDescriptionNative     = "Look up current information on the web. Works with models whose provider has built-in search."
)

// User guides for the web_search tooltip, by web search mode (see FunctionToolDefinition.UserGuide).
// Only first-party search takes recency and site options and can read pages.
const (
	WebSearchGuideFirstParty = "Ask for recent results only (past day, week, month or year), or limit it to certain sites. It can also read a page you paste in, or one it finds."
	WebSearchGuideNative     = "Uses the model provider's own web search, so it's only available on models whose provider has one. Ask to look something up or check the latest news."
)

// WebSearchToggleGuide returns the user guide for the active web search.
func WebSearchToggleGuide(firstParty bool) string {
	if firstParty {
		return WebSearchGuideFirstParty
	}
	return WebSearchGuideNative
}

// WebSearchToggleDescription returns the user-facing web_search description for the active
// web search: first-party (PARALLEL_API_KEY set) or vendor-native.
func WebSearchToggleDescription(firstParty bool) string {
	if firstParty {
		return WebSearchDescriptionFirstParty
	}
	return WebSearchDescriptionNative
}

// FunctionToolSpec captures provider-agnostic function tool metadata.
// Both OpenAI and Claude tool registration should use these shared specs
// to avoid drift in names, descriptions, and parameter schemas.
type FunctionToolSpec struct {
	Name        string
	Description string
	Properties  map[string]interface{}
	Required    []string
}

const GenerateImageToolDescription = `Generate one or more images and attach them to the assistant's NEXT message in this chat.

Use this tool when the user asks for images (e.g., logos, memes, illustrations) or when an image would significantly improve the response.
Be selective when deciding to generate images on your own; prefer generating only when a visual adds clear value (clarity/comprehension).
Respect safety/content policies. If the request is disallowed, explain instead of calling this tool.

Notes:
- This tool returns metadata only. The actual image bytes will be attached to the assistant message automatically.
- Prefer concise but specific prompts (subject, style, composition, colors, lighting). Include exact text if the image should render text.
- Default count is 1 unless the user asks for variations/options.
- Quality controls cost and detail. Choose the level appropriate to the request; higher quality yields more detail.
- Use aspect_ratio to match the subject: square for icons/avatars/logos, landscape for scenes/banners, portrait for characters/posters. Defaults to square.
- To create multiple variations, either set count > 1 or call this tool multiple times with different prompts.
- Use folder to file the images in a gallery folder (e.g. "charts/oura") instead of leaving them at the top level of the gallery. Folders are created as you use them. Use it for recurring output you do not want cluttering the gallery.

Editing and reference images:
- To change an existing image, build on one, or follow a sketch, pass reference_images: images you can see in this conversation, by file name (including ones you generated earlier in this turn). Give each a role:
  - base: the image to edit. The result keeps it except where asked to change. At most one.
  - markup: a copy of the image the user drew on (circles, arrows, scribbles, notes) to show where and what to change. The marks are instructions; the tool tells the image model never to draw them.
  - sketch: the user's rough drawing. The result follows its composition, rendered properly.
  - reference: a subject, character or style to carry over.
- mask_image: a mask for the base image, white where it may change and black where it must stay. Use it when the user painted an area to change (files described as a mask). A reference with role "mask" works the same. Always pass the image the mask belongs to as the base: the mask's description names it, and if that image is not in the conversation, ask the user to attach it.
- The result's inputs list every image as it was sent, mask included; check it matches what you meant.
- Files the user made in the markup tool say what they are in their description (for example "Mask for photo.png" or "photo.png with the user's markup drawn on it").
- For an edit, write the prompt as the change to make ("replace the sky with a starry night"), not a description of the whole image. Without aspect_ratio an edit keeps the base image's shape.
- Not every image provider can edit. If the result says the user's provider cannot, tell the user how to switch (Settings → Image generation) instead of retrying.`

const CreateAgentJobToolDescription = `Schedule a future reminder / follow-up / check-in / task for the current user.

This tool schedules exactly ONE job per tool call. When it fires, the job runs as a turn in a conversation the user sees, so write its prompt so that turn makes sense to them.

When to use
Schedule a job whenever one would be useful to the user: when they ask for one, and when it follows naturally from what you're doing together. For example:
- "Remind me in an hour to stretch."
- "Send me a message tomorrow about the report."
- "Every day at 7am, remind me to do Y."
- They say the results come in on Friday: a Friday check-in to go over them.
- You've started something that needs a look later (a deploy, a long-running task, a reply they're waiting on): a follow-up when it's due.

When the user asked for it, schedule it. When it's your idea, or the time, the wording or how often it should run is unclear, ask first: with ask_user when you have it (an approval saying what you'd schedule and when, or a question with the likely times as options), otherwise in your reply. Don't pester: offer a job when it would really help, not after every message.

If the request is clearly about later but has no time (e.g., "remind me about this later"), ask for one, or offer a sensible default.

If the what is unclear (e.g., "remind me later about this" with no context), infer a short summary from the conversation and put it in the prompt.

Be careful with jobs that make jobs:
- When you are running as a scheduled job yourself, don't create another job unless that job's instructions ask for it (a snooze, a follow-up it was set up to arrange).
- Never write a job prompt that tells the future run to schedule further jobs; to repeat something, create one recurring or repeated job instead of a chain of one-off jobs.
- Before creating a job, check list (kind="jobs") for one that already covers it, and change that one (update_agent_job) instead of adding a duplicate.

When a reminder you created fires and the user replies with "remind me again in X" or "snooze this to Y", use this tool again to schedule the new reminder.

Multiple or recurring times
If the user clearly requests a recurring pattern (e.g., "every weekday at 8am", "once a month on the 1st"), you may pass that natural language pattern in schedule_input.
When the user wants a set number of runs (e.g., "every 30 minutes, 5 times", "3 times, an hour apart, starting now"), pass the count in schedule_input too: the job runs that many times, then completes on its own. Don't create an open-ended recurring job and plan to stop it, or a pile of one-off jobs. The first run comes one interval from now unless the user says when it starts. Failed runs count towards the number.
Minimum recurring interval is 5 minutes:
- Do NOT create recurring schedules that run more often than every 5 minutes.
- If the user asks for something more frequent (e.g., every 1-4 minutes, every 2 minutes in a time window), ask them to choose 5 minutes or longer before calling this tool.

If they mention more than one distinct time (e.g., "remind me tomorrow and again next week"), either:
- choose the clearest intended schedule if it’s obvious, OR
- ask a brief clarification before scheduling.

If a time phrase like "at 7" or "tonight" is ambiguous relative to the current time, you may ask the user to clarify "today or tomorrow?" before scheduling.

What to send
When you decide to schedule, you must provide:

title – Short, human-readable summary of the reminder.
- Keep titles brief (under ~10 words), neutral tone, no emojis.

schedule_input – The user's original natural language timing, copied as-is or very close.

prompt – A clear instruction that will be injected as the user message when the job fires. It should:
- Remind the assistant what was requested, and
- Prompt an appropriate follow-up question or action.
- 1–3 sentences, clear and direct.

skill_ids (optional) – Array of skill UUIDs, or slugs from the skills index, to attach. When the job fires, each skill's content is prepended to the prompt and its MCP servers are available. Use list (kind="skills") to discover available skills.

model_override (optional) – UUID or name of the model to use when the job runs, overriding the chat default. Use list (kind="models") to discover options.

use_current_thread (optional, boolean) – When true, run the job in the current conversation thread. When false or omitted, the job creates a dedicated thread on first run (default).

Example:
User: "Remind me in an hour to take a break from coding." →
{
 "title": "Break reminder from coding",
 "schedule_input": "in an hour",
 "prompt": "Reminder from your earlier request: you asked to be reminded to take a break from coding now. Ask how the coding is going and help them pause or switch tasks."
}

Schedule times are interpreted using the user's saved timezone (no timezone argument needed).


Parameters
Only when the user asks for a configurable job (one with inputs they want to change without rewriting the prompt, or one meant to be shared): write {{name}} placeholders in the prompt, define each in parameters, and fill them with parameter_values. A job with a parameter that has no value is saved with status "needs_values" and won't run until the user fills it in.`

var UpdateScratchpadToolSpec = FunctionToolSpec{
	Name:        "update_scratchpad",
	Description: UpdateScratchpadDescription,
	Properties: map[string]interface{}{
		"content": map[string]interface{}{
			"type":        "string",
			"description": "The note to add to the end of the scratchpad. Only the new note: existing content is kept as it is.",
		},
	},
	Required: []string{"content"},
}

// CreateMemoryAboutDescription tells a model how to name a memory's subjects. Chat's create_memory and
// both checkpoint extractions use this one text, so all three file facts on entity pages alike.
const CreateMemoryAboutDescription = "Optional: the specific people, places, projects or things this fact is about, by their fullest common name (e.g. ['Dana Lee']), not general topics. Not the user (facts about them need no subject) or yourself. The fact is added to each one's entity page, which is created if needed; only User-scope facts go on pages, so leave this out for Chat scope. At most 3."

// CreateMemoryAboutProperty is the about argument wherever a tool saves a memory. Read-only: specs share it.
var CreateMemoryAboutProperty = map[string]interface{}{
	"type":        "array",
	"description": CreateMemoryAboutDescription,
	"items":       map[string]interface{}{"type": "string"},
	"maxItems":    3,
}

// MemoryConfidenceProperty is the optional confidence argument of the tools that write a memory. It
// steers "high" to what a person said, or a model marks nearly everything high. Read-only: specs
// share it.
var MemoryConfidenceProperty = map[string]interface{}{
	"type":        "string",
	"enum":        []string{string(models.MemoryConfidenceLow), string(models.MemoryConfidenceMedium), string(models.MemoryConfidenceHigh)},
	"description": "Optional: how sure you are that this is true and will stay true. high: the person it is about said it plainly or confirmed it, and it is unlikely to change. medium: probably true, but may change. low: your own guess or inference, or likely short-lived. Leave it out if you can't tell; that counts as medium.",
}

var CreateMemoryToolSpec = FunctionToolSpec{
	Name:        "create_memory",
	Description: CreateMemoryDescription,
	Properties: map[string]interface{}{
		"content": map[string]interface{}{
			"type":        "string",
			"description": "The memory: one specific, durable fact, preference or piece of context, written so it makes sense on its own later. Not a log of the session. Refer to a person, place or project that has (or deserves) an entity in the entity wiki as [[Name]] (its entity name); the user sees it as a link to that entity's page.",
		},
		"scope": map[string]interface{}{
			"type":        "string",
			"description": "The scope of the memory. Use 'User' for information that applies globally across all conversations (e.g., preferences, personal facts). Use 'Chat' for information specific to this conversation (e.g., project-specific context, conversation goals).",
			"enum":        []string{MemoryScopeUser, MemoryScopeChat},
		},
		"about":      CreateMemoryAboutProperty,
		"confidence": MemoryConfidenceProperty,
		"speaker": map[string]interface{}{
			"type":        "string",
			"description": "Optional, and only in a conversation relayed from Discord, Buzz or Slack: the display name of the person this memory came from, as labelled before the parenthesis in their message (alice in \"alice (Slack, #general): ...\"). Defaults to the author of the message you are answering. Omit it everywhere else.",
		},
	},
	Required: []string{"content", "scope"},
}

var GenerateImageToolSpec = FunctionToolSpec{
	Name:        "generate_image",
	Description: GenerateImageToolDescription,
	Properties: map[string]interface{}{
		"prompt": map[string]interface{}{
			"type":        "string",
			"description": "A high-quality prompt for the image model. Be specific about style and composition.",
		},
		"count": map[string]interface{}{
			"type":        "integer",
			"description": "Number of images to generate (1-4).",
			"minimum":     1,
			"maximum":     4,
		},
		"quality": map[string]interface{}{
			"type":        "string",
			"description": "Image quality level. low is cheapest and fastest; medium and high add progressively more detail.",
			"enum":        []string{"low", "medium", "high"},
		},
		"aspect_ratio": map[string]interface{}{
			"type":        "string",
			"description": "Image aspect ratio: square (1:1), landscape (about 3:2) or portrait (about 2:3). Exact pixel sizes depend on the image provider. Defaults to square.",
			"enum":        []string{"square", "landscape", "portrait"},
		},
		"filename_prefix": map[string]interface{}{
			"type":        "string",
			"description": "Optional prefix to use for image filenames (e.g., 'logo_concept').",
		},
		"folder": map[string]interface{}{
			"type":        "string",
			"description": "Optional gallery folder to file the images in, e.g. 'charts' or 'charts/oura' ('/' nests; case-insensitive). Omit to leave them at the top level.",
		},
		"reference_images": map[string]interface{}{
			"type":        "array",
			"description": "Optional input images (up to 3) that turn the request into an edit or a generation from references. See the tool description for roles.",
			"maxItems":    3,
			"items": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"image": map[string]interface{}{"type": "string", "description": "The image's file name as shown in this conversation (or its id)."},
					"role":  map[string]interface{}{"type": "string", "enum": []string{"base", "markup", "sketch", "reference", "mask"}, "description": "What the image is for. Defaults to reference. mask is the same as passing the image as mask_image."},
				},
				"required": []string{"image"},
			},
		},
		"mask_image": map[string]interface{}{
			"type":        "string",
			"description": "Optional file name of a mask for the base image: white marks the area that may change, black the area to keep.",
		},
	},
	Required: []string{"prompt"},
}

// jobParametersSchema / jobParameterValuesSchema describe job parameters (ADR 0x044) for the
// create and update job tools.
var jobParametersSchema = map[string]interface{}{
	"type":        "array",
	"description": "Definitions for the prompt's {{name}} placeholders. Every placeholder in the prompt needs one; a definition the prompt doesn't use is allowed.",
	"items": map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"name":        map[string]interface{}{"type": "string", "description": "The placeholder name: a letter or underscore, then letters, digits or underscores."},
			"label":       map[string]interface{}{"type": "string", "description": "What the job's form shows; defaults to the name."},
			"description": map[string]interface{}{"type": "string", "description": "Optional help text for the field."},
			"type": map[string]interface{}{
				"type":        "string",
				"enum":        []string{"single_select", "multi_select", "text", "list"},
				"description": "single_select: one of options. multi_select: one or more of options. text: one free value. list: any number of free values.",
			},
			"options": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "The choices, for single_select and multi_select."},
			"format": map[string]interface{}{
				"type":        "string",
				"enum":        []string{"comma", "bullets"},
				"description": "multi_select and list only: comma joins the values on one line (default for multi_select); bullets makes a Markdown bullet list (default for list).",
			},
		},
		"required": []string{"name", "type"},
	},
}

var jobParameterValuesSchema = map[string]interface{}{
	"type":        "array",
	"description": "Values for the job's parameters, by name: value for text and single_select, items for multi_select and list. A job can't run until every parameter has a value.",
	"items": map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"name":  map[string]interface{}{"type": "string"},
			"value": map[string]interface{}{"type": "string", "description": "For text and single_select (one of the options)."},
			"items": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "For multi_select (options) and list."},
		},
		"required": []string{"name"},
	},
}

var CreateAgentJobToolSpec = FunctionToolSpec{
	Name:        "create_agent_job",
	Description: CreateAgentJobToolDescription,
	Properties: map[string]interface{}{
		"title": map[string]interface{}{
			"type":        "string",
			"description": "Optional short title for the scheduled job (e.g., 'Email follow-up reminder').",
		},
		"schedule_input": map[string]interface{}{
			"type":        "string",
			"description": "The schedule in natural language exactly as the user requested (e.g., 'in an hour', 'every weekday at 8 AM', 'every 30 minutes, 5 times'). For recurring and repeated schedules, do not provide patterns more frequent than every 5 minutes.",
		},
		"prompt": map[string]interface{}{
			"type":        "string",
			"description": "The prompt to run when the job fires. This will be used as the injected user message to kick off execution in the job chat.",
		},
		"skill_ids": map[string]interface{}{
			"type":        "array",
			"description": "Optional array of skill UUIDs or slugs to attach to the job. When the job fires, each skill's content is appended to the prompt and its MCP servers are available. Use list (kind=\"skills\") to discover available skills.",
			"items": map[string]interface{}{
				"type": "string",
			},
		},
		"model_override": map[string]interface{}{
			"type":        "string",
			"description": "Optional: UUID or name of the model to use when the job runs, overriding the chat default.",
		},
		"use_current_thread": map[string]interface{}{
			"type":        "boolean",
			"description": "Same as thread_id=\"current\". Prefer thread_id.",
		},
		"thread_id": map[string]interface{}{
			"type":        "string",
			"description": "Where the job runs: \"current\" for this conversation, the id of another conversation (from list kind=\"conversations\"; not a sandboxed one), or \"new\" (the default when omitted) for a dedicated thread made on its first run.",
		},
		"follow_user_timezone": map[string]interface{}{
			"type":        "boolean",
			"description": "Only when the user asks for it: true makes a recurring job follow them when they travel, running at the same local time in whatever timezone they are in now (an 8am check-in stays at 8am on a trip). Leave it out otherwise; never set it on your own.",
		},
		"parameters":       jobParametersSchema,
		"parameter_values": jobParameterValuesSchema,
	},
	Required: []string{"schedule_input", "prompt"},
}

const UpdateAgentJobToolDescription = `Change a scheduled job that already exists, instead of deleting it and creating a new one.

Use it when the user wants an existing reminder or recurring task changed: a new time ("move my 8am check-in to 9"), different wording, a different thread to post in, a different model or skills, or to pause or resume it. To snooze a reminder that just fired, prefer a new create_agent_job.

Notes:
- job_id is the id list (kind="jobs") shows. Pass include_completed=true to also see paused, finished and failed jobs.
- list shows only the start of each prompt. Before rewriting one, read the job in full with list (kind="jobs", filter=<the job's id>).
- Only the fields you pass change; leave the rest out.
- thread_id: "current" for this conversation, the id of another conversation (from list kind="conversations"; not a sandboxed one), or "new" for a dedicated thread made on the next run.
- schedule_input is re-read in natural language, like when creating. A new schedule reactivates a finished one-off job.
- model_override: a model name or id; "" goes back to the default model.
- skill_ids replaces the job's skills with exactly this list of skill ids, or slugs from the skills index; [] removes them all.
- status: "paused" stops the job from running until it is set back to "active".
- follow_user_timezone: set only when the user asks for a job to follow them (or stop following them) when they travel.
- parameters replaces the job's parameter definitions. parameter_values sets the named values and keeps the others; an empty value clears one.
- A job with a parameter that has no value has status "needs_values" and can't run or be set to "active" until it gets one.
- The result shows the job as it now stands.`

var UpdateAgentJobToolSpec = FunctionToolSpec{
	Name:        "update_agent_job",
	Description: UpdateAgentJobToolDescription,
	Properties: map[string]interface{}{
		"job_id": map[string]interface{}{
			"type":        "string",
			"description": "Id of the job to change, from list (kind=\"jobs\").",
		},
		"title": map[string]interface{}{
			"type":        "string",
			"description": "New short title; \"\" clears it.",
		},
		"prompt": map[string]interface{}{
			"type":        "string",
			"description": "New prompt to run when the job fires.",
		},
		"schedule_input": map[string]interface{}{
			"type":        "string",
			"description": "New schedule in natural language (e.g. 'every weekday at 9 AM', 'tomorrow at noon', 'every hour, 4 times'). Not more often than every 5 minutes. A repeated job keeps the runs it has already made, so a new count must be higher than repeat_runs_done.",
		},
		"model_override": map[string]interface{}{
			"type":        "string",
			"description": "Model name or id to run the job with; \"\" for the default model.",
		},
		"thread_id": map[string]interface{}{
			"type":        "string",
			"description": "Where the job runs: \"current\", a conversation id from list (kind=\"conversations\"), or \"new\" for a dedicated thread.",
		},
		"skill_ids": map[string]interface{}{
			"type":        "array",
			"description": "The job's skills, replacing the current ones: skill UUIDs, or slugs from the skills index (from list kind=\"skills\"); [] removes them all.",
			"items":       map[string]interface{}{"type": "string"},
		},
		"status": map[string]interface{}{
			"type":        "string",
			"enum":        []string{"active", "paused"},
			"description": "\"paused\" to stop the job running, \"active\" to resume it.",
		},
		"follow_user_timezone": map[string]interface{}{
			"type":        "boolean",
			"description": "Only when the user asks: true makes the job follow them when they travel (same local time in their current timezone), false pins it to its own timezone again.",
		},
		"parameters":       jobParametersSchema,
		"parameter_values": jobParameterValuesSchema,
	},
	Required: []string{"job_id"},
}

const RunSubagentToolDescription = `Synchronously run a focused subagent call and return only its output.

Inputs:
- message (required): The exact prompt for the subagent.
- personality_id (optional): UUID of the personality to use; defaults to the current chat personality.
- model (optional): UUID or name (case-insensitive) of the model to use; defaults to the current chat model. Use list (kind="models") to see available options.
- skill_ids (optional): Array of skill UUIDs, or slugs from the skills index, whose content should be appended to the subagent message. Use list (kind="skills") to discover available skills.

Context rules:
- The subagent receives only system prompt + scratchpad from the selected personality and the provided message.
- Chat history, checkpoint summary, and memory context are excluded.
- This tool returns the subagent output as the tool result.
- This tool does not directly trigger scratchpad updates, memory creation, or thread summarization.`

var RunSubagentToolSpec = FunctionToolSpec{
	Name:        "run_subagent",
	Description: RunSubagentToolDescription,
	Properties: map[string]interface{}{
		"message": map[string]interface{}{
			"type":        "string",
			"description": "The prompt to send to the subagent.",
		},
		"personality_id": map[string]interface{}{
			"type":        "string",
			"description": "Optional UUID of the personality to use for this subagent run.",
		},
		"model": map[string]interface{}{
			"type":        "string",
			"description": "Optional UUID or name (case-insensitive) of the model to use for this subagent run. Use list (kind=\"models\") to discover available models.",
		},
		"skill_ids": map[string]interface{}{
			"type":        "array",
			"description": "Optional array of skill UUIDs or slugs whose content will be appended to the subagent message. Use list (kind=\"skills\") to discover available skills.",
			"items": map[string]interface{}{
				"type": "string",
			},
		},
	},
	Required: []string{"message"},
}

// ToolNameFetchPage is the first-party page-reading tool that pairs with web_search (ADR 0x021).
const ToolNameFetchPage = "fetch_page"

// WebSearchFunctionToolSpec is the first-party web search tool (ADR 0x021). It reuses the
// web_search name so the user's web search toggle and saved tool-call history stay the same
// whichever backend runs; the agent never offers it alongside a vendor-native web_search.
var WebSearchFunctionToolSpec = FunctionToolSpec{
	Name: ToolNameWebSearch,
	Description: "Search the web for current or factual information you don't already know. " +
		"Returns a short list of results with title, URL, snippet and published date (often missing). " +
		"Prefer the snippets; use fetch_page only on the one or two URLs your answer depends on. " +
		"Cite the URLs you rely on.",
	Properties: map[string]interface{}{
		"query": map[string]interface{}{
			"type":        "string",
			"description": "A concise search query, as you would type it into a search engine.",
		},
		"objective": map[string]interface{}{
			"type":        "string",
			"description": "Optional: one sentence on what you are trying to find out, used to rank and excerpt results.",
		},
		"max_results": map[string]interface{}{
			"type":        "integer",
			"description": "Number of results to return (1-10). Defaults to 5.",
			"minimum":     1,
			"maximum":     10,
		},
		"recency": map[string]interface{}{
			"type": "string",
			"enum": []string{"day", "week", "month", "year"},
			"description": "Optional: drop pages published before the last day, week, month or year. " +
				"Use it for news, scores, prices, releases and anything else asked about as recent. " +
				"Pages with no published date are not filtered out, so check the published field before treating a result as recent.",
		},
		"published_after": map[string]interface{}{
			"type": "string",
			"description": "Optional: like recency but with an exact cutoff date, YYYY-MM-DD. " +
				"If both are given, the later cutoff applies. Undated pages can still appear.",
		},
		"include_domains": map[string]interface{}{
			"type":        "array",
			"items":       map[string]interface{}{"type": "string"},
			"description": "Optional: only return results from these domains, e.g. [\"espn.com\"] (at most 10). This is a strict filter.",
		},
		"exclude_domains": map[string]interface{}{
			"type":        "array",
			"items":       map[string]interface{}{"type": "string"},
			"description": "Optional: never return results from these domains (at most 10).",
		},
	},
	Required: []string{"query"},
}

// FetchPageToolSpec reads one web page through the search provider's extract API.
var FetchPageToolSpec = FunctionToolSpec{
	Name: ToolNameFetchPage,
	Description: "Read the text of one web page, usually a URL returned by web_search. " +
		"Give an objective to get only the relevant excerpts instead of the whole page. " +
		"It can fail on JavaScript-heavy sites, some PDFs, or blocked and rate-limited hosts; the error says why. " +
		"On failure, tell the user what went wrong rather than retrying the same URL.",
	Properties: map[string]interface{}{
		"url": map[string]interface{}{
			"type":        "string",
			"description": "The full http(s) URL to read.",
		},
		"objective": map[string]interface{}{
			"type":        "string",
			"description": "Optional: what you want from the page; returns focused excerpts instead of the full text.",
		},
	},
	Required: []string{"url"},
}
