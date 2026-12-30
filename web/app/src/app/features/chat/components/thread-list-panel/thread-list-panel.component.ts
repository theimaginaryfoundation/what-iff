import { Location } from '@angular/common';
import { ChangeDetectionStrategy, Component, OnInit, computed, inject, input, output, signal } from '@angular/core';
import { Router } from '@angular/router';
import { TooltipDirective } from '../../../../shared/ui/tooltip/tooltip.directive';

import { Chat } from '../../../../core/models/chat.model';
import { Personality } from '../../../../core/models/personality.model';
import { ChatGroupService } from '../../../../core/services/chat-group.service';
import { ThreadListScope, ThreadListService } from '../../../../core/services/thread-list.service';
import { ConfirmationService } from '../../../../core/services/confirmation.service';
import { apiErrorMessage } from '../../../../core/utils/api-error.helpers';
import { ModalComponent } from '../../../../shared/ui/modal/modal.component';
import { HelpHintComponent } from '../../../../shared/ui/help-hint/help-hint.component';
import { BulkAction, BulkActionBarComponent } from '../../../../shared/ui/bulk-action-bar/bulk-action-bar.component';
import { DataTableComponent } from '../../../../shared/ui/data-table/data-table.component';
import { StarIconComponent } from '../../../../shared/ui/icons/icons';
import { PersonalityOption, ThreadSort, ThreadSortDirection, defaultThreadSortDirection } from '../../helpers/thread-list.helpers';
import { ThreadFoldersService } from '../../services/thread-folders.service';
import { ThreadFolderBarComponent } from './thread-folder-bar.component';
import { ThreadFolderStripComponent } from './thread-folder-strip.component';
import { folderEmptyMessage } from './thread-folder.helpers';
import { ThreadRowComponent } from './thread-row.component';

const MAX_THREAD_TAGS = 10;
const MAX_THREAD_TAG_LENGTH = 10;

/** Header tooltip wording per sort key and direction. */
const SORT_LABELS: Record<ThreadSort, { name: string } & Record<ThreadSortDirection, string>> = {
  alphabetical: { name: 'title', asc: 'A to Z', desc: 'Z to A' },
  newest: { name: 'creation date', asc: 'oldest first', desc: 'newest first' },
  recent: { name: 'last activity', asc: 'least recent first', desc: 'most recent first' },
};

type ThreadListTab = ThreadListScope;

@Component({
  selector: 'app-thread-list-panel',
  standalone: true,
  imports: [
    BulkActionBarComponent,
    DataTableComponent,
    HelpHintComponent,
    ModalComponent,
    StarIconComponent,
    ThreadFolderBarComponent,
    ThreadFolderStripComponent,
    ThreadRowComponent,
    TooltipDirective,
  ],
  template: `
    <aside class="panel" aria-label="Threads">
      <header class="panel__header">
        <div class="panel__title-row">
          <div class="panel__title-spacer"></div>
          <h2 class="panel__title">
            Thread Manager
            <ui-help-hint label="What is the Thread Manager?" heading="Thread Manager">
              Search, filter, star, tag, archive and delete your threads. Archived threads are read-only until you restore them.
            </ui-help-hint>
          </h2>
          <div class="panel__title-actions">
            <button type="button" class="panel__back-btn" (click)="goBack()" aria-label="Go back">
              <svg
                width="13"
                height="13"
                viewBox="0 0 13 13"
                fill="none"
                stroke="currentColor"
                stroke-width="1.7"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <polyline points="8,2 4,6.5 8,11" />
              </svg>
              <span class="panel__back-label">Back</span>
            </button>
            <button
              type="button"
              class="panel__mark-read-btn"
              aria-label="Mark all threads as read"
              [uiTooltip]="markAllReadTooltip()"
              placement="left"
              [disabled]="markingAllRead() || threads.unreadThreadCount() === 0"
              (click)="markAllRead()"
            >
              <svg
                width="14"
                height="14"
                viewBox="0 0 14 14"
                fill="none"
                stroke="currentColor"
                stroke-width="1.6"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <polyline points="1.5,7.5 4,10 9,4" />
                <polyline points="6.5,9 7.5,10 12.5,4" />
              </svg>
              <span class="panel__mark-read-label">Mark all read</span>
            </button>
            <button
              type="button"
              class="panel__import-btn"
              aria-label="Import threads"
              uiTooltip="Import threads from ChatGPT, Claude or a WhatIff export"
              placement="left"
              (click)="navigateToData()"
            >
              <svg
                width="14"
                height="14"
                viewBox="0 0 14 14"
                fill="none"
                stroke="currentColor"
                stroke-width="1.6"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <polyline points="2,10 2,12 12,12 12,10" />
                <line x1="7" y1="2" x2="7" y2="9" />
                <polyline points="4,6 7,9 10,6" />
              </svg>
              Import
            </button>
          </div>
        </div>
        <div class="panel__toolbar">
          <div class="panel__tabs" role="tablist" aria-label="Thread status">
            <button
              type="button"
              role="tab"
              [attr.aria-selected]="threadListTab() === 'active'"
              [class.panel__tab--active]="threadListTab() === 'active'"
              (click)="onThreadListTab('active')"
            >
              Active
            </button>
            <button
              type="button"
              role="tab"
              [attr.aria-selected]="threadListTab() === 'jobs'"
              [class.panel__tab--active]="threadListTab() === 'jobs'"
              (click)="onThreadListTab('jobs')"
              uiTooltip="Threads your scheduled jobs post into, active or archived"
              placement="bottom"
            >
              Jobs
            </button>
            <button
              type="button"
              role="tab"
              [attr.aria-selected]="threadListTab() === 'archived'"
              [class.panel__tab--active]="threadListTab() === 'archived'"
              (click)="onThreadListTab('archived')"
              uiTooltip="Read-only threads you've archived; restore one to chat in it again"
              placement="bottom"
            >
              Archived
            </button>
          </div>

          <div class="panel__search" (click)="searchInput.focus()" (focusout)="closeTagDropdownSoon()">
            @for (tag of selectedTagFilters(); track tag) {
              <span class="panel__tag-chip">
                {{ tag }}
                <button
                  type="button"
                  (click)="removeTagFilter(tag); $event.stopPropagation()"
                  [attr.aria-label]="'Remove tag filter ' + tag"
                >
                  ×
                </button>
              </span>
            }
            <input
              #searchInput
              type="search"
              [value]="threads.query()"
              (input)="threads.setQuery($any($event.target).value)"
              (focus)="tagDropdownFocused.set(true)"
              (keydown.backspace)="removeLastTagIfEmpty($event)"
              placeholder="Search titles and tags…"
              aria-label="Search thread titles and tags"
            />
            @if (showTagDropdown()) {
              <div class="panel__tag-dropdown" role="listbox" aria-label="Tag suggestions">
                @for (tag of tagOptions(); track tag) {
                  <button type="button" role="option" (mousedown)="addTagFilter(tag, $event)">
                    <span>{{ tag }}</span>
                  </button>
                }
              </div>
            }
          </div>
        </div>
      </header>

      <app-thread-folder-strip #folderStrip [tab]="threadListTab()" />
      @if (chosenFolder(); as folder) {
        <app-thread-folder-bar [folder]="folder" (remove)="folderStrip.remove($event)" />
      }

      @if (markAllReadError(); as error) {
        <div class="panel__notice panel__notice--error" role="alert">
          <span>{{ error }}</span>
          <button type="button" (click)="markAllRead(true)">Retry</button>
          <button type="button" (click)="markAllReadError.set(null)" aria-label="Dismiss">×</button>
        </div>
      }
      @if (threads.actionError(); as error) {
        <div class="panel__notice panel__notice--error" role="alert">
          <span>{{ error }}</span>
          <button type="button" (click)="threads.actionError.set(null)" aria-label="Dismiss">×</button>
        </div>
      }
      <p class="panel__sr-only" role="status" aria-live="polite">{{ markAllReadStatus() }}</p>

      @if (threads.listTruncated()) {
        <p class="panel__truncate-hint" role="status">Showing the most recent threads (list capped for performance).</p>
      }

      @if (threads.selectedCount() > 0) {
        <ui-bulk-action-bar
          [count]="threads.selectedCount()"
          [actions]="bulkActions()"
          (action)="onBulkAction($event)"
          (clear)="threads.clearSelection()"
        />
      }

      <section class="panel__body" tabindex="0" aria-label="Thread manager table">
        <ui-data-table
          class="panel__table"
          [message]="tableMessage()"
          [keepHeader]="threads.loading() || headerFilterOn()"
          [messageTone]="threads.error() ? 'error' : 'muted'"
          [selectAllState]="selectAllState()"
          selectAllLabel="Select all threads"
          selectAllTooltip="Select all threads for bulk actions"
          bodyRole="listbox"
          bodyLabel="Thread list"
          (selectAllChange)="onSelectAllChange()"
        >
          <ng-container ngProjectAs="[uiTableHead]">
            <th scope="col">
              <!-- A filter, not a sort: a pressed/unpressed toggle with no sort arrow. -->
              <button
                type="button"
                class="panel__starred-filter"
                [class.panel__starred-filter--on]="threads.pinnedOnly()"
                [attr.aria-pressed]="threads.pinnedOnly()"
                [uiTooltip]="threads.pinnedOnly() ? 'Showing starred threads only — click to show all' : 'Show starred threads only'"
                (click)="threads.setPinnedOnly(!threads.pinnedOnly())"
              >
                <ui-star-icon [size]="12" [filled]="threads.pinnedOnly()" />
                STARRED?
              </button>
            </th>
            <th scope="col">
              <label>
                PERSONALITY
                <select (change)="threads.setPersonalityFilter($any($event.target).value || null)" aria-label="Filter by personality">
                  <option value="" [selected]="!threads.selectedPersonalityId()">All</option>
                  @for (personality of personalityOptions(); track personality.id) {
                    <option [value]="personality.id" [selected]="personality.id === threads.selectedPersonalityId()">
                      {{ personality.label }}
                    </option>
                  }
                </select>
              </label>
            </th>
            <th scope="col" [attr.aria-sort]="ariaSort('alphabetical')">
              <button
                type="button"
                class="panel__sort-btn"
                [class.panel__sort-btn--active]="threads.sort() === 'alphabetical'"
                [uiTooltip]="sortTooltip('alphabetical')"
                (click)="threads.toggleSort('alphabetical')"
              >
                TITLE <span class="panel__sort-indicator" aria-hidden="true">{{ sortIndicator('alphabetical') }}</span>
              </button>
            </th>
            @if (threadListTab() === 'jobs') {
              <th scope="col" class="panel__job-col">JOB</th>
            }
            <th scope="col" class="panel__created-col" [attr.aria-sort]="ariaSort('newest')">
              <button
                type="button"
                class="panel__sort-btn"
                [class.panel__sort-btn--active]="threads.sort() === 'newest'"
                [uiTooltip]="sortTooltip('newest')"
                (click)="threads.toggleSort('newest')"
              >
                CREATED <span class="panel__sort-indicator" aria-hidden="true">{{ sortIndicator('newest') }}</span>
              </button>
            </th>
            <th scope="col" [attr.aria-sort]="ariaSort('recent')">
              <button
                type="button"
                class="panel__sort-btn"
                [class.panel__sort-btn--active]="threads.sort() === 'recent'"
                [uiTooltip]="sortTooltip('recent')"
                (click)="threads.toggleSort('recent')"
              >
                UPDATED <span class="panel__sort-indicator" aria-hidden="true">{{ sortIndicator('recent') }}</span>
              </button>
            </th>
            <th scope="col" class="panel__tags-col">TAGS</th>
            <th scope="col">{{ archiveColumnLabel() }}</th>
            <th scope="col" class="panel__delete-col"><span class="panel__sr-only">Delete</span></th>
          </ng-container>
          @for (thread of visibleThreads(); track thread.id) {
            <app-thread-row
              [thread]="thread"
              [active]="activeThreadId() === thread.id"
              [personality]="personalityForThread(thread)"
              [folder]="groups.groupOf(thread)"
              [showFolder]="!chosenFolder()"
              [isArchivedView]="threadListTab() === 'archived' || (threadListTab() === 'jobs' && !!thread.archived)"
              [showJobColumn]="threadListTab() === 'jobs'"
              [jobs]="threads.jobsByChatId().get(thread.id) ?? null"
              [automations]="threads.automationsByChatId().get(thread.id) ?? null"
              [checked]="threads.selectedIds().has(thread.id)"
              (selectThread)="selectThread.emit($event)"
              (toggleSelect)="threads.toggleSelected($event)"
              (rename)="rename($event.thread, $event.name)"
              (togglePin)="togglePin($event)"
              (editTags)="editTags($event)"
              (moveToFolder)="folders.openMove([$event])"
              (deleteThread)="deleteThread($event)"
              (archiveThread)="archiveThread($event)"
              (restoreThread)="restoreThread($event)"
            />
          }
        </ui-data-table>
      </section>
    </aside>

    <ui-modal [open]="tagEditThread() !== null" [labelledBy]="tagEditTitleId" size="md" (dismiss)="closeTagEdit()">
      <div modal-header class="thread-tag-edit__header">
        <h2 [id]="tagEditTitleId" class="thread-tag-edit__title">Edit tags</h2>
        @if (tagEditThread(); as t) {
          <p class="thread-tag-edit__subtitle">{{ t.name }}</p>
        }
      </div>

      <div class="thread-tag-edit">
        @if (tagEditError(); as err) {
          <p class="thread-tag-edit__error" role="alert">{{ err }}</p>
        }
        <p class="thread-tag-edit__hint">
          Add up to {{ maxThreadTags }} tags, {{ maxThreadTagLength }} characters each. Press Enter, comma, or Space to add multiple tags.
        </p>
        <div class="thread-tag-edit__field" (click)="tagEditInput.focus()">
          @for (tag of tagEditChips(); track $index) {
            <span class="thread-tag-edit__chip">
              {{ tag }}
              <button
                type="button"
                class="thread-tag-edit__chip-remove"
                [attr.aria-label]="'Remove tag ' + tag"
                (click)="removeTagChip($index); $event.stopPropagation()"
              >
                ×
              </button>
            </span>
          }
          <input
            #tagEditInput
            type="text"
            class="thread-tag-edit__input"
            [value]="tagInputValue()"
            (input)="onTagInputField($event)"
            (keydown)="onTagKeydown($event)"
            placeholder="Add tag…"
            [attr.aria-label]="'New tag, ' + tagEditChips().length + ' of ' + maxThreadTags + ' used'"
          />
        </div>
      </div>

      <div modal-footer class="thread-tag-edit__footer">
        <button type="button" class="thread-tag-edit__btn thread-tag-edit__btn--ghost" (click)="closeTagEdit()">Cancel</button>
        <button type="button" class="thread-tag-edit__btn thread-tag-edit__btn--primary" (click)="saveTagEdit()">Save</button>
      </div>
    </ui-modal>

    <ui-modal [open]="bulkPersonalityPickerOpen()" [labelledBy]="bulkPersonalityTitleId" size="sm" (dismiss)="closeBulkPersonalityPicker()">
      <div modal-header>
        <h2 [id]="bulkPersonalityTitleId" class="thread-tag-edit__title">Assign to personality</h2>
        <p class="thread-tag-edit__subtitle">{{ threads.selectedCount() }} thread(s) selected</p>
      </div>

      <ul class="bulk-personality-picker" role="listbox" aria-label="Personalities">
        @for (personality of personalities(); track personality.id) {
          <li>
            <button type="button" role="option" (click)="assignBulkPersonality(personality.id)">
              {{ personality.name }}
            </button>
          </li>
        } @empty {
          <li class="bulk-personality-picker__empty">No personalities available.</li>
        }
      </ul>

      <div modal-footer class="thread-tag-edit__footer">
        <button type="button" class="thread-tag-edit__btn thread-tag-edit__btn--ghost" (click)="closeBulkPersonalityPicker()">
          Cancel
        </button>
      </div>
    </ui-modal>
  `,
  styles: [
    `
      .panel {
        background: var(--color-surface-base);
        display: flex;
        flex-direction: column;
        height: 100%;
        min-height: 0;
      }

      .panel__header {
        border-bottom: 1px solid var(--color-border-base);
        display: flex;
        flex-direction: column;
        gap: 0.625rem;
        padding: 0.875rem 1.25rem 0.75rem;
      }

      .panel__title-row {
        align-items: center;
        display: grid;
        grid-template-columns: 1fr auto 1fr;
      }

      .panel__title-spacer {
        /* balances the right-side actions so h2 stays centered */
      }

      .panel__title-row h2 {
        text-align: center;
      }

      .panel__title {
        align-items: center;
        display: inline-flex;
        gap: 0.25rem;
        justify-content: center;
      }

      .panel__title-actions {
        align-items: center;
        display: flex;
        gap: 6px;
        justify-content: flex-end;
      }

      .panel__back-btn,
      .panel__mark-read-btn,
      .panel__import-btn {
        align-items: center;
        background: transparent;
        border: 1px solid var(--color-border-base);
        border-radius: 6px;
        color: var(--color-text-secondary);
        cursor: pointer;
        display: inline-flex;
        font-size: 0.75rem;
        font-weight: 500;
        gap: 4px;
        padding: 3px 10px 3px 7px;
        transition:
          color 0.15s,
          border-color 0.15s;

        &:hover {
          border-color: var(--color-accent);
          color: var(--color-accent);
        }
      }

      .panel__mark-read-btn:disabled {
        cursor: default;
        opacity: 0.5;

        &:hover {
          border-color: var(--color-border-base);
          color: var(--color-text-secondary);
        }
      }

      .panel__notice {
        align-items: center;
        border-bottom: 1px solid var(--color-border-base);
        display: flex;
        font-size: 0.8125rem;
        gap: 0.5rem;
        justify-content: center;
        padding: 0.5rem 1.25rem;

        button {
          background: transparent;
          border: 1px solid currentColor;
          border-radius: 6px;
          color: inherit;
          cursor: pointer;
          font-size: 0.75rem;
          padding: 1px 8px;
        }
      }

      .panel__notice--error {
        color: var(--color-danger, #c0392b);
      }

      .panel__truncate-hint {
        background: var(--color-surface-elevated, var(--color-surface-base));
        border-bottom: 1px solid var(--color-border-base);
        color: var(--color-text-muted);
        font-size: 0.8125rem;
        margin: 0;
        padding: 0.5rem 1.25rem;
        text-align: center;
      }

      h2 {
        color: var(--color-text-primary);
        font-size: 1.125rem;
        font-weight: 700;
        margin: 0;
        text-align: center;
      }

      .panel__job-col {
        min-width: 11rem;
      }

      .bulk-personality-picker {
        list-style: none;
        margin: 0;
        max-height: 16rem;
        overflow: auto;
        padding: 0;
      }

      .bulk-personality-picker button {
        background: transparent;
        border: 0;
        border-radius: 0.375rem;
        color: var(--color-text-primary);
        cursor: pointer;
        display: block;
        font-size: 0.875rem;
        padding: 0.5rem 0.75rem;
        text-align: left;
        width: 100%;
      }

      .bulk-personality-picker button:hover,
      .bulk-personality-picker button:focus-visible {
        background: var(--color-surface-muted);
      }

      .bulk-personality-picker__empty {
        color: var(--color-text-muted);
        font-size: 0.8125rem;
        padding: 0.5rem 0.75rem;
      }

      .panel__toolbar {
        align-items: center;
        --panel-toolbar-control-height: 2.125rem;
        display: flex;
        gap: 0.75rem;
        min-width: 0;
      }

      .panel__tabs {
        border: 1px solid var(--color-border-base);
        border-radius: 0.375rem;
        display: flex;
        flex-shrink: 0;
        height: var(--panel-toolbar-control-height);
        min-height: var(--panel-toolbar-control-height);
        overflow: hidden;
      }

      .panel__tabs button {
        align-items: center;
        background: transparent;
        border: 0;
        color: var(--color-text-muted);
        cursor: pointer;
        display: inline-flex;
        font-size: 0.68rem;
        font-weight: 600;
        height: var(--panel-toolbar-control-height);
        line-height: 1;
        padding: 0 0.875rem;
      }

      .panel__tabs .panel__tab--active {
        background: color-mix(in srgb, var(--color-accent) 14%, transparent);
        color: var(--color-accent);
      }

      .panel__search {
        align-items: center;
        background: var(--color-surface-muted);
        border: 1px solid var(--color-border-base);
        border-radius: 0.4375rem;
        cursor: text;
        display: flex;
        flex: 1;
        flex-wrap: wrap;
        gap: 0.25rem;
        min-height: var(--panel-toolbar-control-height);
        min-width: 0;
        padding: 0.25rem 0.5rem;
        position: relative;
      }

      .panel__search input {
        background: transparent;
        border: 0;
        color: var(--color-text-primary);
        flex: 1;
        font-size: 0.75rem;
        min-width: 6.25rem;
        outline: 0;
        padding: 0.125rem 0;
      }

      .panel__tag-chip {
        align-items: center;
        background: color-mix(in srgb, var(--color-accent) 14%, transparent);
        border: 1px solid var(--color-accent);
        border-radius: 999px;
        color: var(--color-accent);
        display: flex;
        flex-shrink: 0;
        font-size: 0.625rem;
        font-weight: 700;
        gap: 0.125rem;
        padding: 0.0625rem 0.25rem 0.0625rem 0.5rem;
      }

      .panel__tag-chip button {
        background: transparent;
        border: 0;
        color: inherit;
        cursor: pointer;
        font-size: 0.75rem;
        opacity: 0.75;
        padding: 0 0.125rem;
      }

      .panel__tag-dropdown {
        background: var(--color-surface-elevated);
        border: 1px solid var(--color-border-base);
        border-radius: 0.5rem;
        box-shadow: 0 0.5rem 1.5rem color-mix(in srgb, black 18%, transparent);
        left: 0;
        overflow: hidden;
        position: absolute;
        right: 0;
        top: calc(100% + 0.25rem);
        z-index: 10;
      }

      .panel__tag-dropdown button {
        background: transparent;
        border: 0;
        color: var(--color-text-primary);
        cursor: pointer;
        display: flex;
        padding: 0.45rem 0.75rem;
        text-align: left;
        width: 100%;
      }

      .panel__tag-dropdown button:hover,
      .panel__tag-dropdown button:focus-visible {
        background: var(--color-surface-muted);
      }

      .panel__tag-dropdown span {
        background: var(--color-surface-muted);
        border-radius: 999px;
        color: var(--color-text-secondary);
        font-size: 0.625rem;
        font-weight: 600;
        padding: 0.125rem 0.45rem;
      }

      .panel__body {
        flex: 1;
        min-height: 0;
        overflow: auto;
        padding: 1.25rem;
      }

      .panel__table {
        --ui-data-table-min-width: 52rem;
      }

      .panel__sort-btn--active {
        color: var(--color-text-primary);
      }

      .panel__sort-indicator {
        display: inline-block;
        font-size: 0.75em;
        opacity: 0.45;
        text-align: center;
        width: 0.8em;
      }

      .panel__sort-btn--active .panel__sort-indicator {
        color: var(--color-accent);
        opacity: 1;
      }

      /* The starred filter is an on/off toggle (pill like the row star buttons), not a sort header. */
      .panel__starred-filter {
        border: 1px solid var(--color-border-base);
        border-radius: 999px;
        padding: 0.15rem 0.5rem;
      }

      .panel__starred-filter:hover {
        border-color: var(--color-text-muted);
      }

      .panel__starred-filter--on,
      .panel__starred-filter--on:hover {
        background: color-mix(in srgb, var(--color-accent) 14%, transparent);
        border-color: var(--color-accent);
        color: var(--color-accent);
      }

      .panel__delete-col {
        padding-inline: 0.375rem;
        width: 2.75rem;
      }

      .panel__sr-only {
        border: 0;
        clip: rect(0, 0, 0, 0);
        height: 1px;
        margin: -1px;
        overflow: hidden;
        padding: 0;
        position: absolute;
        white-space: nowrap;
        width: 1px;
      }

      @media (max-width: 1023px) {
        .panel__body {
          padding: 0.875rem;
        }

        .panel__toolbar {
          align-items: stretch;
          flex-direction: column;
        }

        .panel__tabs,
        .panel__search {
          width: 100%;
        }

        .panel__search input {
          font-size: 1rem;
        }
      }

      @media (max-width: 767px) {
        .panel__header {
          padding-inline: 0.875rem;
        }

        .panel__body {
          padding: 0.75rem;
        }

        /* Matches the cells thread-row hides at this width. */
        .panel__created-col,
        .panel__tags-col {
          display: none;
        }

        .panel__import-btn,
        .panel__mark-read-label {
          display: none;
        }

        .panel__back-btn .panel__back-label {
          display: none;
        }

        .panel__back-btn {
          padding: 3px 7px;
        }
      }

      /* A phone on its side: with the table in its own scroller there would be no height left for it. */
      @media (max-height: 500px) {
        .panel {
          overflow-y: auto;
        }

        .panel__body {
          flex: none;
        }
      }

      :host ::ng-deep .ui-modal__header {
        align-items: flex-start;
      }

      .thread-tag-edit__header {
        flex: 1;
        min-width: 0;
        text-align: left;
      }

      .thread-tag-edit__title {
        color: var(--color-text-primary);
        font-size: 1rem;
        font-weight: 700;
        margin: 0;
        text-align: left;
        width: 100%;
      }

      .thread-tag-edit__subtitle {
        color: var(--color-text-muted);
        font-size: 0.75rem;
        margin: 0.25rem 0 0;
      }

      .thread-tag-edit {
        display: flex;
        flex-direction: column;
        gap: 0.75rem;
      }

      .thread-tag-edit__hint {
        color: var(--color-text-muted);
        font-size: 0.75rem;
        margin: 0;
      }

      .thread-tag-edit__error {
        color: var(--color-danger);
        font-size: 0.8125rem;
        margin: 0;
      }

      .thread-tag-edit__field {
        align-items: center;
        background: var(--color-surface-muted);
        border: 1px solid var(--color-border-base);
        border-radius: 0.5rem;
        display: flex;
        flex-wrap: wrap;
        gap: 0.375rem;
        min-height: 2.5rem;
        padding: 0.375rem 0.5rem;
      }

      .thread-tag-edit__chip {
        align-items: center;
        background: color-mix(in srgb, var(--color-accent) 14%, transparent);
        border: 1px solid var(--color-accent);
        border-radius: 999px;
        color: var(--color-accent);
        display: inline-flex;
        font-size: 0.75rem;
        font-weight: 600;
        gap: 0.125rem;
        max-width: 100%;
        padding: 0.125rem 0.25rem 0.125rem 0.5rem;
      }

      .thread-tag-edit__chip-remove {
        background: transparent;
        border: 0;
        color: inherit;
        cursor: pointer;
        font-size: 0.875rem;
        line-height: 1;
        opacity: 0.75;
        padding: 0 0.125rem;
      }

      .thread-tag-edit__chip-remove:hover {
        opacity: 1;
      }

      .thread-tag-edit__input {
        background: transparent;
        border: 0;
        color: var(--color-text-primary);
        flex: 1;
        font-size: 0.8125rem;
        min-width: 8rem;
        outline: 0;
        padding: 0.25rem 0.125rem;
      }

      .thread-tag-edit__footer {
        display: flex;
        gap: 0.5rem;
        justify-content: flex-end;
      }

      .thread-tag-edit__btn {
        border-radius: 0.5rem;
        cursor: pointer;
        font-size: 0.8125rem;
        font-weight: 600;
        padding: 0.4375rem 1rem;
      }

      .thread-tag-edit__btn--ghost {
        background: transparent;
        border: 1px solid var(--color-border-base);
        color: var(--color-text-primary);
      }

      .thread-tag-edit__btn--primary {
        background: var(--color-accent);
        border: 0;
        color: #fff;
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ThreadListPanelComponent implements OnInit {
  readonly activeThreadId = input<string | null>(null);
  readonly personalities = input<readonly Personality[]>([]);
  readonly selectThread = output<string>();
  readonly newThread = output<void>();
  /** The tab on screen: which threads the shared list holds, which the sidebar can change too. */
  readonly threadListTab = computed<ThreadListTab>(() => this.threads.scope());
  readonly selectedTagFilters = signal<string[]>([]);
  readonly tagDropdownFocused = signal(false);
  readonly tagEditThread = signal<Chat | null>(null);
  readonly tagEditChips = signal<string[]>([]);
  readonly tagInputValue = signal('');
  readonly tagEditError = signal<string | null>(null);
  readonly tagEditTitleId = `thread-tag-edit-${Math.random().toString(36).slice(2, 10)}`;
  readonly markingAllRead = signal(false);
  readonly markAllReadError = signal<string | null>(null);
  /** Screen-reader announcement for the outcome of Mark all read. */
  readonly markAllReadStatus = signal('');
  readonly markAllReadTooltip = computed(() =>
    this.threads.unreadThreadCount() === 0
      ? 'No unread threads'
      : 'Mark every thread as read, including archived ones. Nothing is deleted.',
  );
  /** The folder or shared sandbox the table is narrowed to; null for all threads, also when it no longer exists. */
  readonly chosenFolder = computed(() => this.groups.get(this.threads.selectedGroupId()));
  readonly emptyMessage = computed(() => {
    const folder = this.chosenFolder();
    if (folder) return folderEmptyMessage(folder, this.threadListTab(), this.otherFiltersOn());
    switch (this.threadListTab()) {
      case 'archived':
        return 'No archived threads';
      case 'jobs':
        return 'No threads have a scheduled job yet. A job gets its thread the first time it runs.';
      default:
        return 'No threads found';
    }
  });
  readonly archiveColumnLabel = computed(() => {
    switch (this.threadListTab()) {
      case 'archived':
        return 'RESTORE?';
      case 'jobs':
        return 'ARCHIVE / RESTORE';
      default:
        return 'ARCHIVE?';
    }
  });
  /** The bulk bar's menu: archive or restore as the tab allows, then folder, personality and delete. */
  readonly bulkActions = computed<BulkAction[]>(() => {
    const tab = this.threadListTab();
    return [
      ...(tab !== 'archived' ? [{ id: 'archive', label: 'Archive' }] : []),
      ...(tab !== 'active' ? [{ id: 'restore', label: 'Restore' }] : []),
      { id: 'move', label: 'Move to folder…' },
      { id: 'personality', label: 'Assign to personality…' },
      { id: 'delete', label: 'Delete', danger: true },
    ];
  });
  /** What the table shows instead of rows: the error, a loading note, or why it is empty. */
  readonly tableMessage = computed(() => {
    const error = this.threads.error();
    if (error) return error;
    if (this.threads.loading()) return 'Loading threads…';
    return this.visibleThreads().length === 0 ? this.emptyMessage() : null;
  });
  /** A filter in the table header is on, so the header stays even with no rows: that is where it is turned off. */
  readonly headerFilterOn = computed(() => this.threads.pinnedOnly() || !!this.threads.selectedPersonalityId());
  /** Any filter besides the folder is on, so an empty table does not mean an empty folder. */
  private readonly otherFiltersOn = computed(
    () =>
      this.headerFilterOn() ||
      !!this.threads.query().trim() ||
      this.selectedTagFilters().length > 0 ||
      this.threads.sidebarPersonalityFilterIds().length > 0,
  );
  /**
   * The personality filter's choices. The loaded threads alone are not enough: with a filter on they
   * are one personality's, and the others have to stay on offer.
   */
  readonly personalityOptions = computed<PersonalityOption[]>(() => {
    const options = new Map(this.threads.personalities().map(option => [option.id, option]));
    for (const { id, name } of this.personalities()) options.set(id, { id, label: name });
    return [...options.values()].sort((a, b) => a.label.localeCompare(b.label));
  });
  readonly bulkPersonalityPickerOpen = signal(false);
  readonly bulkPersonalityTitleId = `thread-bulk-personality-${Math.random().toString(36).slice(2, 10)}`;
  readonly selectAllState = computed(() => this.threads.selectionState(this.visibleThreads().map(thread => thread.id)));
  readonly maxThreadTags = MAX_THREAD_TAGS;
  readonly maxThreadTagLength = MAX_THREAD_TAG_LENGTH;
  readonly tagOptions = computed(() => {
    const query = this.threads.query().trim().toLowerCase();
    if (!query) return [];
    const selected = new Set(this.selectedTagFilters().map(tag => tag.toLowerCase()));
    return this.threads
      .tags()
      .filter(tag => tag.toLowerCase().includes(query) && !selected.has(tag.toLowerCase()))
      .slice(0, 8);
  });
  readonly showTagDropdown = computed(() => this.tagDropdownFocused() && this.tagOptions().length > 0);
  /** `aria-sort` for a sortable header: set on the sorted column only (ARIA allows one per table). */
  ariaSort(sort: ThreadSort): 'ascending' | 'descending' | null {
    if (this.threads.sort() !== sort) return null;
    return this.threads.sortDirection() === 'asc' ? 'ascending' : 'descending';
  }

  /** Arrow for a sortable header: the direction on the sorted column, a neutral mark elsewhere. */
  sortIndicator(sort: ThreadSort): string {
    if (this.threads.sort() !== sort) return '⬍';
    return this.threads.sortDirection() === 'asc' ? '▲' : '▼';
  }

  sortTooltip(sort: ThreadSort): string {
    const labels = SORT_LABELS[sort];
    if (this.threads.sort() !== sort) {
      return `Sort by ${labels.name}, ${labels[defaultThreadSortDirection(sort)]}`;
    }
    const current = this.threads.sortDirection();
    const next = current === 'asc' ? 'desc' : 'asc';
    return `Sorted ${labels[current]}. Click for ${labels[next]}`;
  }

  readonly visibleThreads = computed(() => {
    const folder = this.chosenFolder();
    const threads = this.threads.filteredThreads().filter(thread => !folder || thread.group_id === folder.id);
    const selected = this.selectedTagFilters();
    if (selected.length === 0) return threads;
    return threads.filter(thread => {
      const tags = new Set((thread.tags ?? []).map(tag => tag.toLowerCase()));
      return selected.every(tag => tags.has(tag.toLowerCase()));
    });
  });
  private readonly personalitiesById = computed(() => {
    const map = new Map<string, Personality>();
    for (const personality of this.personalities()) {
      map.set(personality.id, personality);
    }
    return map;
  });
  private readonly personalitiesByName = computed(() => {
    const map = new Map<string, Personality>();
    for (const personality of this.personalities()) {
      const key = personality.name.trim().toLowerCase();
      if (key && !map.has(key)) {
        map.set(key, personality);
      }
    }
    return map;
  });

  private readonly location = inject(Location);
  private readonly router = inject(Router);
  private readonly confirmation = inject(ConfirmationService);
  protected readonly groups = inject(ChatGroupService);
  protected readonly folders = inject(ThreadFoldersService);

  constructor(readonly threads: ThreadListService) {}

  goBack(): void {
    this.location.back();
  }

  navigateToData(): void {
    void this.router.navigate(['/data']);
  }

  ngOnInit(): void {
    this.threads.setScope('active');
  }

  onThreadListTab(tab: ThreadListTab): void {
    this.threads.setScope(tab);
  }

  async rename(thread: Chat, name: string): Promise<void> {
    await this.threads.renameThread(thread, name);
  }

  async togglePin(thread: Chat): Promise<void> {
    await this.threads.togglePinned(thread);
  }

  async deleteThread(thread: Chat): Promise<void> {
    const confirmed = await this.confirmation.confirm({
      title: 'Delete thread?',
      message: `Are you sure you want to delete "${thread.name}"? This cannot be undone.`,
      confirmText: 'Delete',
      cancelText: 'Cancel',
      type: 'danger',
    });
    if (!confirmed) return;
    await this.threads.deleteThread(thread);
  }

  async archiveThread(thread: Chat): Promise<void> {
    await this.threads.setThreadArchived(thread, true);
  }

  async restoreThread(thread: Chat): Promise<void> {
    await this.threads.setThreadArchived(thread, false);
  }

  /**
   * Clears unread badges on every thread the user owns after a confirmation.
   * @param skipConfirm true when retrying a clear the user already confirmed
   */
  async markAllRead(skipConfirm = false): Promise<void> {
    if (this.markingAllRead()) return;
    if (!skipConfirm) {
      const count = this.threads.unreadThreadCount();
      const confirmed = await this.confirmation.confirm({
        title: 'Mark all threads as read?',
        message:
          `This clears the unread badge on ${count} thread${count === 1 ? '' : 's'} here, plus any of your ` +
          "archived threads. No messages are deleted, but unread markers can't be restored.",
        confirmText: 'Mark all read',
        cancelText: 'Cancel',
        type: 'warning',
      });
      if (!confirmed) return;
    }
    this.markingAllRead.set(true);
    this.markAllReadError.set(null);
    this.markAllReadStatus.set('');
    try {
      const updated = await this.threads.markAllRead();
      this.markAllReadStatus.set(updated === 0 ? 'Nothing was unread' : `Marked ${updated} message${updated === 1 ? '' : 's'} as read`);
    } catch (error) {
      const reason = apiErrorMessage(error, 'Request failed').replace(/\.$/, '');
      this.markAllReadError.set(`Could not mark threads as read (${reason}). No threads were changed.`);
    } finally {
      this.markingAllRead.set(false);
    }
  }

  onSelectAllChange(): void {
    const ids = this.visibleThreads().map(thread => thread.id);
    this.threads.setAllSelected(ids, this.selectAllState() !== 'all');
  }

  onBulkAction(id: string): void {
    switch (id) {
      case 'archive':
        void this.runBulkArchive();
        return;
      case 'restore':
        void this.runBulkRestore();
        return;
      case 'move':
        this.folders.openMove(this.threads.loadedThreads().filter(thread => this.threads.selectedIds().has(thread.id)));
        return;
      case 'personality':
        this.openBulkPersonalityPicker();
        return;
      case 'delete':
        void this.runBulkDelete();
        return;
    }
  }

  async runBulkArchive(): Promise<void> {
    await this.threads.bulkSetArchived([...this.threads.selectedIds()], true);
  }

  async runBulkRestore(): Promise<void> {
    await this.threads.bulkSetArchived([...this.threads.selectedIds()], false);
  }

  async runBulkDelete(): Promise<void> {
    const count = this.threads.selectedCount();
    const confirmed = await this.confirmation.confirm({
      title: 'Delete threads?',
      message: `Are you sure you want to delete ${count} thread${count === 1 ? '' : 's'}? This cannot be undone.`,
      confirmText: 'Delete',
      cancelText: 'Cancel',
      type: 'danger',
    });
    if (!confirmed) return;
    await this.threads.bulkDelete([...this.threads.selectedIds()]);
  }

  openBulkPersonalityPicker(): void {
    this.bulkPersonalityPickerOpen.set(true);
  }

  closeBulkPersonalityPicker(): void {
    this.bulkPersonalityPickerOpen.set(false);
  }

  async assignBulkPersonality(personalityId: string): Promise<void> {
    await this.threads.bulkAssignPersonality([...this.threads.selectedIds()], personalityId);
    this.closeBulkPersonalityPicker();
  }

  async editTags(thread: Chat): Promise<void> {
    this.tagEditThread.set(thread);
    this.tagEditChips.set([...(thread.tags ?? [])]);
    this.tagInputValue.set('');
    this.tagEditError.set(null);
  }

  closeTagEdit(): void {
    this.tagEditThread.set(null);
    this.tagEditChips.set([]);
    this.tagInputValue.set('');
    this.tagEditError.set(null);
  }

  onTagInputField(event: Event): void {
    const value = (event.target as HTMLInputElement).value;
    this.tagInputValue.set(value);
    this.tagEditError.set(null);
  }

  onTagKeydown(event: KeyboardEvent): void {
    if (event.key === 'Enter' || event.key === ' ' || event.key === ',') {
      event.preventDefault();
      this.commitTagInput();
      return;
    }
    if (event.key === 'Backspace' && !this.tagInputValue()) {
      event.preventDefault();
      this.tagEditChips.update(tags => tags.slice(0, -1));
    }
  }

  commitTagInput(): void {
    const raw = this.tagInputValue().trim();
    if (!raw) return;
    const pieces = raw
      .split(',')
      .map(s => s.trim())
      .filter(Boolean);
    for (const piece of pieces) {
      if (!this.tryAddTag(piece)) {
        break;
      }
    }
    this.tagInputValue.set('');
  }

  /** @returns false if a limit was hit and we should stop processing more pieces */
  private tryAddTag(tag: string): boolean {
    const normalized = tag.trim();
    if (!normalized) return true;
    if (normalized.length > MAX_THREAD_TAG_LENGTH) {
      this.tagEditError.set(`Each tag must be at most ${MAX_THREAD_TAG_LENGTH} characters.`);
      return false;
    }
    if (this.tagEditChips().length >= MAX_THREAD_TAGS) {
      this.tagEditError.set(`You can add at most ${MAX_THREAD_TAGS} tags.`);
      return false;
    }
    const lower = normalized.toLowerCase();
    const existing = new Set(this.tagEditChips().map(t => t.toLowerCase()));
    if (existing.has(lower)) {
      return true;
    }
    this.tagEditChips.update(tags => [...tags, normalized]);
    this.tagEditError.set(null);
    return true;
  }

  removeTagChip(index: number): void {
    this.tagEditChips.update(tags => tags.filter((_, i) => i !== index));
    this.tagEditError.set(null);
  }

  async saveTagEdit(): Promise<void> {
    const thread = this.tagEditThread();
    if (!thread) return;
    this.commitTagInput();
    if (this.tagEditError()) {
      return;
    }
    const ok = await this.threads.setTags(thread, this.tagEditChips());
    if (!ok) {
      const msg = this.threads.actionError()?.trim() || 'Could not save tags. Please try again.';
      this.tagEditError.set(msg);
      // Said in the dialog, so not a second time behind it.
      this.threads.actionError.set(null);
      return;
    }
    this.closeTagEdit();
  }

  addTagFilter(tag: string, event: MouseEvent): void {
    event.preventDefault();
    if (!this.selectedTagFilters().includes(tag)) {
      this.selectedTagFilters.update(tags => [...tags, tag]);
    }
    this.threads.setQuery('');
    this.tagDropdownFocused.set(true);
  }

  removeTagFilter(tag: string): void {
    this.selectedTagFilters.update(tags => tags.filter(item => item !== tag));
  }

  removeLastTagIfEmpty(event: Event): void {
    if (this.threads.query() || this.selectedTagFilters().length === 0) return;
    event.preventDefault();
    this.selectedTagFilters.update(tags => tags.slice(0, -1));
  }

  closeTagDropdownSoon(): void {
    setTimeout(() => this.tagDropdownFocused.set(false), 150);
  }

  personalityForThread(thread: Chat): Personality | null {
    const byId = thread.personality_id ? this.personalitiesById().get(thread.personality_id) : null;
    if (byId) return byId;
    const byName = thread.personality_name?.trim() ? this.personalitiesByName().get(thread.personality_name.trim().toLowerCase()) : null;
    return byName ?? null;
  }
}
