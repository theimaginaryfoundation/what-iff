import { Injectable, signal, untracked } from '@angular/core';

import {
  Personality,
  PersonalityThumbnailCircle,
} from '../../../core/models/personality.model';
import { ContextDepth } from '../../../core/models/context-depth.model';
import { AgentLoop, ReasoningEffort } from '../../../core/models/turn-settings.model';

export interface PersonalityEditDraft {
  name: string;
  system_prompt: string;
  scratchpad: string;
  scratchpad_update_prompt: string;
  auto_pin_memories: boolean;
  accent_color: string | null;
  cover_image_id: string | null;
  thumbnail_circle: PersonalityThumbnailCircle | null;
  /** Used by this personality's threads that set none of their own (ADR 0x026); null = use the account default. */
  reasoning_effort: ReasoningEffort | null;
  agent_loop: AgentLoop | null;
  /** Context depth for its threads that set none (ADR 0x056); null = Standard. */
  context_depth: ContextDepth | null;
}

/** Draft fields that agents and jobs also write, so they are saved only when edited here. */
type SharedTextField = 'system_prompt' | 'scratchpad';

const DEFAULT_THUMBNAIL_CIRCLE: PersonalityThumbnailCircle = { cx: 0.5, cy: 0.42, r: 0.34 };

/**
 * Holds one unsaved personality draft while users move between compact and
 * expanded editor surfaces. A draft is cleared after an explicit compact-editor
 * close or deletion; expanded saves keep it available for a subsequent contract.
 */
@Injectable({ providedIn: 'root' })
export class PersonalityEditorSessionService {
  readonly personalityId = signal<string | null>(null);
  readonly draft = signal<PersonalityEditDraft | null>(null);

  /** The prompt and scratchpad the draft started from, to tell an edit from text that was only loaded. */
  private loadedText: Pick<PersonalityEditDraft, SharedTextField> | null = null;

  /**
   * Starts a draft, or keeps the one already open for this personality. A kept draft takes over
   * newer prompt and scratchpad text unless the user has edited that field. Untracked: the editors
   * call this from an effect, which should run for a new personality, not for every keystroke.
   */
  begin(personality: Personality): void {
    untracked(() => {
      if (this.personalityId() !== personality.id || !this.draft()) {
        this.commit(personality);
        return;
      }
      this.refreshText('system_prompt', personality.system_prompt);
      this.refreshText('scratchpad', personality.scratchpad ?? '');
    });
  }

  /** Whether the user changed this text since it was loaded; if not, leave it out of the save. */
  isTextEdited(field: SharedTextField): boolean {
    const draft = this.draft();
    return !!draft && draft[field] !== this.loadedText?.[field];
  }

  update<K extends keyof PersonalityEditDraft>(key: K, value: PersonalityEditDraft[K]): void {
    this.draft.update(current => current ? { ...current, [key]: value } : current);
  }

  commit(personality: Personality): void {
    const draft = this.draftFromPersonality(personality);
    this.personalityId.set(personality.id);
    this.loadedText = { system_prompt: draft.system_prompt, scratchpad: draft.scratchpad };
    this.draft.set(draft);
  }

  clear(personalityId?: string): void {
    if (personalityId && this.personalityId() !== personalityId) {
      return;
    }
    this.personalityId.set(null);
    this.draft.set(null);
  }

  private refreshText(field: SharedTextField, latest: string): void {
    // Edited, and not just saved as it stands: keep the user's text and what it started from.
    if (!this.loadedText || (this.isTextEdited(field) && this.draft()?.[field] !== latest)) return;
    this.loadedText[field] = latest;
    if (this.draft()?.[field] !== latest) this.update(field, latest);
  }

  private draftFromPersonality(personality: Personality): PersonalityEditDraft {
    return {
      name: personality.name,
      system_prompt: personality.system_prompt,
      scratchpad: personality.scratchpad ?? '',
      scratchpad_update_prompt: personality.scratchpad_update_prompt ?? '',
      auto_pin_memories: personality.auto_pin_memories,
      accent_color: personality.accent_color ?? null,
      cover_image_id: personality.cover_image_id ?? null,
      thumbnail_circle: personality.thumbnail_circle ?? DEFAULT_THUMBNAIL_CIRCLE,
      reasoning_effort: personality.reasoning_effort ?? null,
      agent_loop: personality.agent_loop ?? null,
      context_depth: personality.context_depth ?? null,
    };
  }
}
