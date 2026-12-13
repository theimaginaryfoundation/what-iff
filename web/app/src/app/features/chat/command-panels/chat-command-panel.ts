import { Injectable, InjectionToken, Signal, Type, signal } from '@angular/core';

import { SlashCommand } from '../helpers/slash-command.helpers';

/**
 * A slash command that opens a panel in the chat instead of acting on the composer: typing
 * `/<id>` (optionally with arguments) shows `panel` above the composer. The panel is local to the
 * page: it is not a message, it is never sent to the model, and it closes when the user dismisses
 * it or switches thread.
 *
 * The default build registers none; another build lists its own in
 * `extensions/chat-panel-commands.ts`.
 */
export interface ChatPanelCommand extends SlashCommand {
  /** Standalone component rendered inside the panel; it reads {@link CHAT_COMMAND_PANEL_CONTEXT}. */
  readonly panel: Type<unknown>;
}

/** What an open panel knows about where it was opened. */
export interface ChatCommandPanelContext {
  /** The open thread (null on a new, unsaved thread). Follows the page if it changes. */
  readonly chatId: Signal<string | null>;
  /** The open thread's personality, when it has one. */
  readonly personalityId: Signal<string | null>;
  /** Words typed after the command, e.g. `["7d"]` for `/usage 7d`. */
  readonly args: readonly string[];
  /** Closes the panel. */
  close(): void;
}

/** Injected into a panel component by the host. */
export const CHAT_COMMAND_PANEL_CONTEXT = new InjectionToken<ChatCommandPanelContext>('CHAT_COMMAND_PANEL_CONTEXT');

/**
 * Overrides the panel commands the composer offers (tests; a page that wants a different set).
 * Without it the composer offers `CHAT_PANEL_COMMANDS` from extensions/chat-panel-commands.
 */
export const CHAT_PANEL_COMMAND_LIST = new InjectionToken<readonly ChatPanelCommand[]>('CHAT_PANEL_COMMAND_LIST');

/** The panel currently open, if any. */
export interface OpenChatCommandPanel {
  readonly command: ChatPanelCommand;
  readonly args: readonly string[];
  /** Bumps on every open, so reopening the same command re-creates its panel. */
  readonly revision: number;
}

/**
 * Which command panel is open on the chat page. One at a time: opening another replaces it.
 * Anything on the page (the composer, a status indicator) may open one.
 */
@Injectable({ providedIn: 'root' })
export class ChatCommandPanelService {
  private readonly openPanel = signal<OpenChatCommandPanel | null>(null);
  private revision = 0;

  readonly active = this.openPanel.asReadonly();

  open(command: ChatPanelCommand, args: readonly string[] = []): void {
    this.revision += 1;
    this.openPanel.set({ command, args: [...args], revision: this.revision });
  }

  /** Opens a command from `commands` by id; returns false when there is none. */
  openById(id: string, commands: readonly ChatPanelCommand[], args: readonly string[] = []): boolean {
    const command = commands.find(c => c.id === id);
    if (!command) {
      return false;
    }
    this.open(command, args);
    return true;
  }

  close(): void {
    this.openPanel.set(null);
  }
}

/** Whether a slash command is a panel command. */
export function isChatPanelCommand(command: SlashCommand): command is ChatPanelCommand {
  return typeof (command as Partial<ChatPanelCommand>).panel === 'function';
}
