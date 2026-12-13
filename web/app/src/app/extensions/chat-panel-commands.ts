import { ChatPanelCommand } from '../features/chat/command-panels/chat-command-panel';

/**
 * Slash commands that open a panel in the chat (see ChatPanelCommand): the composer offers them
 * alongside its own commands, and running one shows its panel above the composer, never sending
 * anything. Empty in the default build; another build replaces this file to add its own.
 */
export const CHAT_PANEL_COMMANDS: readonly ChatPanelCommand[] = [];
