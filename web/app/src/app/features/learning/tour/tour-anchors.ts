import type { AnchorTarget } from './tour-locator';

/**
 * Everything the tours point at or click, in one place. Labels and roles the screens already have
 * are used where they single a thing out, so most screens know nothing of the tours; the walk test
 * (e2e/learning) fails when one of these no longer finds anything.
 */
export const TOUR_ANCHORS = {
  // The app frame
  menuButton: { css: 'button[aria-label="Open navigation menu"]' },
  profileButton: { css: '.app-sidebar-profile' },
  newThread: { css: '.app-sidebar__new-thread' },
  modalClose: { css: '.ui-modal__close' },
  settingsClose: { css: 'app-profile-settings-modal button[aria-label^="Close"]' },

  // Threads
  threadManager: { css: 'app-thread-list-panel aside.panel' },
  archivedTab: { css: 'app-thread-list-panel [role="tab"]', text: 'Archived' },
  archivedThread: { css: 'app-thread-row tr.thread-row', text: 'Restore' },
  closeThread: { css: '.chat-page__close' },
  threadHeader: { css: '.chat-page__thread-meta-main' },
  toolCalls: { css: 'app-tool-call-group:has(.tool-call-group__toggle[aria-expanded="true"])' },
  toolCallsToggle: { css: '.tool-call-group__toggle[aria-expanded="false"]' },
  jobChip: { css: 'details.bubble__job' },
  createSkillCall: { css: 'app-tool-call article', text: 'create skill' },
  updateJobCall: { css: 'app-tool-call article', text: 'update agent job' },
  picture: { css: '.message-images' },
  workingNotes: { css: 'details.bubble__reasoning[open]', text: 'Working notes' },
  workingNotesClosed: { css: 'details.bubble__reasoning:not([open]) > summary', text: 'Working notes' },
  summaryBar: { css: '.chat-page__summary-bar' },
  approvalCard: { css: '[data-testid="agent-prompt-card"]' },
  privateThread: { css: '[data-testid="new-thread-sandbox"]' },

  // The message box
  chatOptions: { css: '.composer__plus' },
  chatOptionsMenu: { css: '.composer__plus-menu' },
  modelPicker: { css: '.model-picker__trigger' },
  modelList: { css: '#model-picker-options' },
  modelStar: { css: '#model-picker-options .model-picker__star' },
  threadSettings: { css: '.turn-settings__trigger' },
  reasoning: { css: '[aria-label="Thread settings"] fieldset', text: 'Reasoning' },
  agentLoop: { css: '[aria-label="Thread settings"] fieldset', text: 'Agent loop' },
  contextDepth: { css: '[aria-label="Thread settings"] fieldset', text: 'Context depth' },

  // The panel beside a thread: a rail of buttons on a computer, a sheet with tabs on a phone
  // (tour/stops.ts gets a stop there on either).
  panelToggle: { css: 'app-context-panel-toggle button' },
  panelClose: { css: '.context-panel__close' },
  scratchpad: { css: 'app-context-scratchpad-tab section' },
  threadMemories: { css: 'app-context-memories-tab section' },
  memoryTools: { css: '[data-testid="tool-group-memory"]:has([aria-expanded="true"])' },
  memoryToolsClosed: { css: '[data-testid="tool-group-memory"] .tool-group__toggle[aria-expanded="false"]' },
  activityTools: { css: '[data-testid="tool-group-activities"]:has([aria-expanded="true"])' },
  activityToolsClosed: { css: '[data-testid="tool-group-activities"] .tool-group__toggle[aria-expanded="false"]' },
  threadConnectors: { css: 'app-context-tools-tab details.mcp-section[open]', text: 'Connectors' },
  threadConnectorsClosed: { css: 'app-context-tools-tab details.mcp-section:not([open]) > summary', text: 'Connectors' },
  contextGauge: { css: 'app-context-breakdown-tab .gauge' },
  contextHistory: { css: '[data-testid="context-history"]' },
  contextLegend: { css: 'app-context-breakdown-tab .legend' },

  // Import & Export
  importBox: { css: 'app-chat-import-modal section' },
  exportCard: { css: 'app-data-portability-page section, main section', text: 'Export your account' },

  // Memory Manager
  memoryCard: { css: 'article.memory-card' },
  memoryMenu: { css: '.memory-card__menu' },
  memoryMenuButton: { css: '.memory-card__menu-btn' },
  memoryMenuClose: { css: '.memory-card__backdrop' },
  entityCard: { css: '[data-testid="entity-card"]' },
  checkpoint: { css: 'li.compaction-card--expanded' },
  scratchpadRevert: { css: '.compaction-card--expanded [data-testid="compaction-scratchpad"] .diff-pane__revert' },
  promptChanges: { css: '[aria-labelledby="prompt-change-heading"] .compaction-card' },
  promptChangesClosed: { css: '[data-testid="prompt-change-toggle"][aria-expanded="false"]' },
  mergeUndo: { css: '.merge-history-item', text: 'Archived by an agent' },

  // Personalities
  cast: { css: 'app-personality-card-grid' },
  importCard: { css: '.personalities-page button', text: 'Import card' },
  systemPrompt: { css: '[aria-label="System prompt editor"]' },
  autoPin: { css: 'section:has(> [aria-label="Auto-pin new User memories"])' },
  expressions: { css: '[aria-label="Personality expressions"]' },
  chatDefaults: { css: '[data-testid="chat-defaults"]' },

  // Connectors and relays
  connectorList: { css: 'app-integrations-connectors-tab .divide-y' },
  connectorForm: { css: 'app-integrations-connectors-tab div:has(> [data-testid="connector-form-heading"])' },
  discordTab: { css: 'app-integrations nav button', text: 'Discord' },
  slackTab: { css: 'app-integrations nav button', text: 'Slack' },
  discordChannel: { css: '[data-testid="discord-binding"]' },
  slackChannel: { css: '[data-testid="slack-binding"]' },

  // Jobs, skills and modes
  jobCard: { css: 'app-job-card article' },
  jobPrompt: { css: 'app-job-form textarea' },
  jobOverrides: { css: 'app-job-form [data-testid="job-overrides"]' },
  jobSchedule: { css: '#schedule-input' },
  skillCard: { css: 'article.skills-page__card', text: 'Packing list' },
  skillActivation: { css: 'app-ritual-form [data-section="activation"]' },
  modeCard: { css: 'article.mode-card' },
  modeModal: { css: '.mode-modal' },
  modeReasoning: { css: '#mode-reasoning-effort' },
  modeClose: { css: '.mode-modal__close-btn' },

  // Files
  fileWorkspace: { css: 'section.file-workspace' },
  gallery: { css: 'app-gallery-grid' },
} satisfies Record<string, AnchorTarget>;

export type AnchorId = keyof typeof TOUR_ANCHORS;

/** One of the anchors above by name, or a one-off. */
export type Anchor = AnchorId | AnchorTarget;

export function resolveAnchor(anchor: Anchor): AnchorTarget {
  return typeof anchor === 'string' ? TOUR_ANCHORS[anchor] : anchor;
}
