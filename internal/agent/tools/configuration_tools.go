package tools

// Keep the tool descriptions and property allowlists in sync with authorConfiguration,
// UpdateAgentMood and UpdateAgentSkill. These guarantees are enforced server-side.
func configurationString(description string) map[string]interface{} {
	return map[string]interface{}{"type": "string", "description": description}
}

// UUID strings are validated at runtime by configurationArgs.id and parseAgentModePatch.
// Keep schema keywords compatible with the tool providers; format is not relied on for security.
func configurationUUIDArray(description string) map[string]interface{} {
	return map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": description}
}

func configurationBoolean(description string) map[string]interface{} {
	return map[string]interface{}{"type": "boolean", "description": description}
}

func modeAuthorSpec(name string, create bool) FunctionToolSpec {
	props := map[string]interface{}{
		"name":           configurationString("Mode name."),
		"description":    configurationString("When to use the mode."),
		"prompt_snippet": configurationString("Behavior instructions."),
		"skill_ids":      configurationUUIDArray("Owned skill UUIDs. On edit, replaces the entire skill list; omit to preserve it. An empty array removes ALL attached skills; send it only when the user explicitly requests that. New connector-bearing skills must be attached manually."),
	}
	required := []string{"name", "prompt_snippet"}
	description := "Create a reusable mode only when the user asks. The current turn's model and agent loop are saved by the server. Does not activate it."
	if !create {
		props["mode_id"] = configurationString("Mode UUID from list_modes.")
		required = []string{"mode_id"}
		description = "Edit a saved mode only when the user asks. Omit unchanged fields. Its assigned model, agent loop and reasoning effort cannot be changed by this tool. Switching modes uses change_mode as before."
	}
	description += " If the operation fails, report the reason and next step to the user; do not claim it was saved. If the save is unconfirmed, check the saved list before retrying."
	return FunctionToolSpec{Name: name, Description: description, Properties: props, Required: required}
}

func skillAuthorSpec(name string, create bool) FunctionToolSpec {
	props := map[string]interface{}{
		"name":          configurationString("Skill name."),
		"description":   configurationString("When to use the skill."),
		"content":       configurationString("Reusable skill instructions in Markdown."),
		"license":       configurationString("Optional license."),
		"compatibility": configurationString("Optional compatibility information."),
	}
	required := []string{"name", "description", "content"}
	description := "Create a reusable skill only when the user asks. Defaults to the current personality; use global only if explicitly requested. Does not grant permissions or load the skill."
	if create {
		props["global"] = configurationBoolean("Create an account-wide skill instead of a personality skill.")
	} else {
		props["skill_id"] = configurationString("Skill UUID from list(kind=skills).")
		required = []string{"skill_id"}
		description = "Edit a saved skill only when the user asks. Omit unchanged fields. Does not change its scope, connector associations, permissions or executable files."
	}
	description += " If the operation fails, report the reason and next step to the user; do not claim it was saved. If the save is unconfirmed, check the saved list before retrying."
	return FunctionToolSpec{Name: name, Description: description, Properties: props, Required: required}
}

var (
	CreateModeToolSpec  = modeAuthorSpec("create_mode", true)
	UpdateModeToolSpec  = modeAuthorSpec("update_mode", false)
	CreateSkillToolSpec = skillAuthorSpec("create_skill", true)
	UpdateSkillToolSpec = skillAuthorSpec("update_skill", false)
)
