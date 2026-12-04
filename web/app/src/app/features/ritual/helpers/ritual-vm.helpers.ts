import { Ritual } from '../../../core/models/ritual.model';

export interface RitualRowVm {
  id: string;
  name: string;
  description: string;
  content: string;
  hotkeys: string;
  hasHotkey: boolean;
  personalityId: string | null;
  affinityLabel: string;
  createdAt: string;
  updatedAt: string;
}

export function toRitualRowVm(
  ritual: Ritual,
  personalityNameById: ReadonlyMap<string, string>,
): RitualRowVm {
  const affinityLabel = ritual.personality_id
    ? (personalityNameById.get(ritual.personality_id) ?? 'Unknown personality')
    : 'All skills';

  return {
    id: ritual.id,
    name: ritual.name,
    description: ritual.description,
    content: ritual.content,
    hotkeys: ritual.hotkeys,
    hasHotkey: ritual.hotkeys.trim().length > 0,
    personalityId: ritual.personality_id,
    affinityLabel,
    createdAt: ritual.created_at,
    updatedAt: ritual.updated_at,
  };
}
