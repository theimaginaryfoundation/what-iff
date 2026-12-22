import { ToolMeta } from '../../../core/services/tool.service';

/** A section of the chat Tools tab. Keys match the API's `group` (agenttools.ToolGroup). */
export interface ToolGroupDef {
  key: string;
  label: string;
}

/** The Tools tab's sections, in display order. A tool with an unknown or missing group goes under Other. */
export const TOOL_GROUPS: readonly ToolGroupDef[] = [
  { key: 'memory', label: 'Memory' },
  { key: 'files', label: 'Files' },
  { key: 'activities', label: 'Activities' },
  { key: 'automation', label: 'Automation' },
  { key: 'setup', label: 'Personality & setup' },
  { key: 'system', label: 'System info' },
  { key: 'other', label: 'Other' },
];

export interface ToolGroup extends ToolGroupDef {
  tools: ToolMeta[];
}

/** Sorts tools into TOOL_GROUPS order, keeping the API's order within a group; empty groups are left out. */
export function groupTools(tools: readonly ToolMeta[]): ToolGroup[] {
  const known = new Set(TOOL_GROUPS.map(g => g.key));
  const byKey = new Map<string, ToolMeta[]>();
  for (const tool of tools) {
    const key = tool.group && known.has(tool.group) ? tool.group : 'other';
    byKey.set(key, [...(byKey.get(key) ?? []), tool]);
  }
  return TOOL_GROUPS.filter(g => byKey.has(g.key)).map(g => ({ ...g, tools: byKey.get(g.key)! }));
}
