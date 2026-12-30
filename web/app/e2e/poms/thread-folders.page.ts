import type { Locator, Page } from '@playwright/test';
import { ConfirmationModal } from './confirmation.modal';
import { MUTATION_ACK_TIMEOUT } from '../timeouts';

/**
 * Folders and shared sandboxes: the Thread Manager's row of chips and the bar of the chosen one, the
 * dialogs that make, rename and move into folders, and the new-thread dialog's Folder field.
 */
export class ThreadFolders {
  readonly confirmation: ConfirmationModal;
  readonly newFolderButton: Locator;
  readonly nameDialog: Locator;
  readonly moveDialog: Locator;
  /** The chosen folder's heading and buttons, over the table. */
  readonly bar: Locator;
  readonly newThreadDialog: Locator;
  /** The new-thread dialog's "Private (sandboxed) thread". */
  readonly sandboxCheckbox: Locator;
  readonly folderSelect: Locator;
  /** The sidebar's Folders section. */
  readonly sidebar: Locator;

  constructor(private readonly page: Page) {
    this.confirmation = new ConfirmationModal(page);
    this.newFolderButton = this.page.getByTestId('thread-folders-new').getByRole('button');
    this.nameDialog = this.page.getByRole('dialog', { name: /^((New|Rename) (folder|shared sandbox)|Make a shared sandbox)$/ });
    this.moveDialog = this.page.getByRole('dialog', { name: /^Move (to folder|\d+ threads to a folder)$/ });
    this.bar = this.page.getByTestId('thread-folder-bar');
    this.newThreadDialog = this.page.getByRole('dialog', { name: 'Start a New Thread' });
    this.sandboxCheckbox = this.page.getByTestId('new-thread-sandbox').getByRole('checkbox');
    this.sidebar = this.page.getByRole('region', { name: 'Folders' });
    this.folderSelect = this.page.getByTestId('new-thread-folder');
  }

  /** A folder's chip in the Thread Manager; its count follows the name. */
  chip(name: string): Locator {
    return this.page.getByTestId('thread-folder-chip').getByRole('button', { name });
  }

  /** A folder's row in the sidebar, with its threads when it is open. */
  sidebarFolder(name: string): Locator {
    return this.sidebar.getByTestId('sidebar-folder').filter({ hasText: name });
  }

  /** Chooses an item of a sidebar folder's menu. */
  async chooseFromMenu(folder: string, item: string): Promise<void> {
    await this.sidebarFolder(folder).hover();
    await this.sidebar.getByRole('button', { name: `Actions for ${folder}` }).click();
    await this.page.getByRole('menuitem', { name: item }).click();
  }

  /** Shows one folder's threads in the Thread Manager. */
  async choose(name: string): Promise<void> {
    await this.chip(name).click();
    await this.bar.waitFor();
  }

  async showAll(): Promise<void> {
    await this.chip('All threads').click();
    await this.bar.waitFor({ state: 'hidden' });
  }

  /** Makes a folder or a shared sandbox from the Thread Manager, which then shows it, and returns its id. */
  async create(name: string, kind: 'Folder' | 'Shared sandbox' = 'Folder'): Promise<string> {
    await this.newFolderButton.click();
    await this.nameDialog.getByLabel('Name').fill(name);
    await this.nameDialog.getByRole('radio', { name: new RegExp(`^${kind}`) }).check();
    const created = this.page.waitForResponse(
      response => response.request().method() === 'POST' && new URL(response.url()).pathname === '/api/chat-groups',
      { timeout: MUTATION_ACK_TIMEOUT },
    );
    await this.nameDialog.getByRole('button', { name: 'Create' }).click();
    const { id } = (await (await created).json()) as { id: string };
    return id;
  }

  /** Finishes a "Move to folder…" that is already open. */
  async moveTo(folder: string): Promise<void> {
    await this.moveDialog.getByRole('radio', { name: folder }).check();
    await this.moveDialog.getByRole('button', { name: 'Move', exact: true }).click();
    await this.moveDialog.waitFor({ state: 'hidden', timeout: MUTATION_ACK_TIMEOUT });
  }

  /** Deletes the folder or shared sandbox the Thread Manager shows. */
  async deleteChosen(kind: 'folder' | 'shared sandbox' = 'folder'): Promise<void> {
    await this.bar.getByRole('button', { name: /^Delete/ }).click();
    await this.confirmation.confirm(`Delete ${kind}`);
    await this.bar.waitFor({ state: 'hidden', timeout: MUTATION_ACK_TIMEOUT });
  }

  /** Fills the open new-thread dialog, starts the thread and returns its id. */
  async startThread(title: string, personality: string): Promise<string> {
    await this.newThreadDialog.getByTestId('new-thread-title').fill(title);
    await this.newThreadDialog.getByRole('option', { name: personality }).click();
    await this.newThreadDialog.getByTestId('new-thread-start').getByRole('button').click();
    await this.page.waitForURL(/\/chat\/[0-9a-f-]{36}$/);
    return new URL(this.page.url()).pathname.split('/').pop()!;
  }
}
