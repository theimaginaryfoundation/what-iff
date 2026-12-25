/** The door in a sandboxed thread's wall (ADR 0x067): the owner's rule for which memories may come in. */
export interface SandboxDoorSettings {
  rule: string;
  /** Who else reads the thread, in the owner's words. */
  audience: string;
  open: boolean;
}

/** waiting: the owner has to decide. let_in, kept_out: they did. held: the check stopped it. */
export type SandboxDoorItemStatus = 'waiting' | 'let_in' | 'kept_out' | 'held';

/** A memory that did not simply come in. */
export interface SandboxDoorItem {
  id: string;
  memory_id: string;
  content: string;
  reason: string;
  /** It looks like something told in confidence, whatever the rule says. */
  private: boolean;
  status: SandboxDoorItemStatus;
  decided_at?: string;
  created_at: string;
}

export interface SandboxDoor extends SandboxDoorSettings {
  items: SandboxDoorItem[];
}

/** pass: it would come in. ask: the owner would be asked. hold: it stays out. unchecked: the model gave no answer. */
export type SandboxDoorVerdict = 'pass' | 'ask' | 'hold' | 'unchecked';

/** What a rule that is not saved yet would do with one memory. */
export interface SandboxDoorPreviewItem {
  memory_id: string;
  content: string;
  verdict: SandboxDoorVerdict;
  reason: string;
  private: boolean;
  /** The owner already decided about this memory; the rule does not change that. */
  ruled: boolean;
}

export interface SandboxDoorPreview {
  items: SandboxDoorPreviewItem[];
  /** The model that checks, when it is not one this was measured with: nothing comes in without a yes then. */
  untested_model?: string;
}

/** The owner's answer about one memory; `content` is the text they saw. */
export interface SandboxDoorRuling {
  memory_id: string;
  content: string;
  allow: boolean;
  /** What the preview said of it. */
  private: boolean;
}
