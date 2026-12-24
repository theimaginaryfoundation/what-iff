# UI style standards

New screens keep falling back to browser defaults or one-off Tailwind styling.
These are the house rules for the Angular app in `web/app`, so a new screen looks like the rest of the app in light and dark mode without anyone restyling it later.
Every primitive below lives in `src/app/shared/ui/` and is exported from `shared/ui/index.ts`.

This document is the implementation reference for primitives and tokens.
For product-level UX direction on new screens and meaningful updates (user job, state paths, accessibility, responsive checks), see the [MVP design guide](../../../docs/design-guide.md).
If the two disagree, check the code, then update whichever document is wrong instead of adding a third pattern.

## 1. Checkboxes: always `ui-checkbox`

Use `<ui-checkbox>` (`shared/ui/checkbox`) for every checkbox.
Never add a bare `<input type="checkbox">`, a Tailwind-styled one (`rounded border-gray-300 …`), `accent-color`, or a copy of the `appearance: none` box styles.

It is the Memory Manager checkbox: an accent-filled box with a white tick, a dash when indeterminate, a focus ring, and theme tokens for light and dark.
Inside it is a real native `<input type="checkbox">`, so labels, keyboard use, `role=checkbox`, `getByRole('checkbox')` and `input[type="checkbox"]` selectors all still work.

```html
<!-- With visible text: wrap it in your own <label>, as you would a native input. -->
<label class="filters__toggle">
  <ui-checkbox [checked]="pinnedOnly()" (checkedChange)="pinnedOnlyChange.emit($event)" />
  Pinned only
</label>

<!-- No visible text: give it an accessible name. -->
<ui-checkbox [checked]="checked()" (change)="toggleSelect.emit(row.id)" [ariaLabel]="'Select thread ' + row.name" />
```

| Input | Purpose |
| --- | --- |
| `checked`, `indeterminate`, `disabled` | State. `indeterminate` shows the dash and is announced as "mixed". |
| `ariaLabel` | Accessible name when there is no visible label. It goes on the inner input only, so do not also put `aria-label` on `<ui-checkbox>`. |
| `inputId`, `name` | Set on the inner input (`inputId` for a `<label for>` elsewhere). |
| `testId` | `data-testid` on the inner input. |
| `inputClass` | Extra classes on the inner input, as a hook for tests or e2e. Do not use it to restyle the box. |
| `tooltip` | A `uiTooltip` on the inner input, so it also shows on keyboard focus. |

| Output | Purpose |
| --- | --- |
| `(checkedChange)` | The new state as a boolean. Together with `[checked]` it gives you `[(checked)]`. Prefer it whenever the handler only needs the value; use `(change)` only when it needs the input itself, as `saveCheckbox` does to put the box back after a failed save. |
| `(change)` | The native change event, fired once. `$event.target` is the inner input, so `$any($event.target).checked` and `saveCheckbox($any($event.target), …)` (`core/utils/checkbox.helpers.ts`) work unchanged. |

It is also a `ControlValueAccessor`, so `ngModel`, `formControl` and `formControlName` work on it directly.
Layout utilities such as `class="mt-0.5"` go on `<ui-checkbox>` itself.

Every public `<input type="checkbox">` now goes through `<ui-checkbox>`.
The one exception is the gallery grid tile's check, a `<button role="checkbox">` with its own behaviour, which needs a pass of its own.
Do not add a raw checkbox.

## 1a. Radios: `ui-radio`

`<ui-radio>` (`shared/ui/radio`) is the radio that goes with `ui-checkbox`: a native `<input type="radio">` with the same border, accent and focus ring.
Like the checkbox it renders only the control, so wrap it in your own `<label>`, and give every radio of a group the same `name` (arrow keys then move within the group natively).
Inputs: `name` (required), `checked`, `disabled`, `value`, `ariaLabel`, `inputId`, `testId`. Output: `(selected)` when it becomes the group's choice.

## 2. Tables with selection: `ui-data-table` + `ui-bulk-action-bar`

When a screen lists rows that people select and act on together, use the shared table rather than building a new one.
The Thread Manager (`features/chat/components/thread-list-panel/thread-list-panel.component.ts`) and the gallery list view (`features/gallery/components/gallery-list.component.html`) both use it.

**`ui-data-table`** (`shared/ui/data-table`) renders the bordered table, a first column with the select-all checkbox, your header cells, and your rows.
While loading, when empty, or after an error, it shows a message instead of the rows.

- Header cells: an `<ng-container ngProjectAs="[uiTableHead]">` of `<th scope="col">`.
- Rows: the default slot. Each row is a row component with `:host { display: contents }` that renders its own `<tr>`, and whose **first cell is its selection `ui-checkbox`** (see `thread-row.component.ts` and `gallery-list-row.component.html`). Rows that cannot be selected, such as gallery folders, leave that cell empty.
- Inputs: `selectAllState` (`'none' | 'some' | 'all'`), `selectAllLabel` (required; the checkbox's accessible name, e.g. "Select all threads"), `selectAllTooltip`, `message` and `messageTone` (`'muted' | 'error'`; `error` makes the message an alert), `keepHeader` (keeps the header row above the message; set it when a filter in the header would otherwise disappear with the rows it filtered out), `bodyLabel`, and `bodyRole` (`listbox` when rows are options, as in the Thread Manager).
- Output: `(selectAllChange)`, with no payload. You decide what select-all means.
- A wide table can set `--ui-data-table-min-width` on the host (the Thread Manager uses `52rem`) so columns do not get squeezed on desktop.

**Selection state** lives in the service that owns the rows, in a `SelectionModel` (`shared/ui/helpers/selection-model.ts`).
It holds a set of ids plus `toggle`, `setAll`, `replace`, `clear` and `retain`, and its `stateOf(visibleIds)` gives the `'none' | 'some' | 'all'` that drives the select-all box (`'some'` makes it indeterminate).
Pass the ids that are **shown**, so select-all only affects visible rows:

- Thread Manager: `selectAllState = threads.selectionState(visibleIds)`, and `onSelectAllChange()` calls `threads.setAllSelected(visibleIds, state !== 'all')`.
- Gallery: `GalleryViewService.toggleSelectAll()` selects every image shown, or clears the selection when they all already are. After a reload, `retain(...)` drops ids that are no longer loaded.

**`ui-bulk-action-bar`** (`shared/ui/bulk-action-bar`) is the bar shown while something is selected: "N selected", a "Choose action" menu, and Clear.
Render it only while the count is above 0 (both adopters do).

- Inputs: `count`, `actions` (`BulkAction[]`: `{ id, label, danger?, ariaLabel? }`, where `danger` is for destructive actions such as Delete), `label`, and `variant` (`strip` spans the panel edge to edge in the Thread Manager; `card` is a rounded box, used in the gallery).
- Outputs: `(action)` with the chosen id, and `(clear)`.
- Slots: `[uiBulkLead]` before the count (for example, the gallery grid's own select-all), the default slot after it, and `[uiBulkTrail]` after Clear (for example, a Done button).

## 3. Use these before rolling your own

| Need | Use |
| --- | --- |
| Button / icon-only button | `ui-button` (`variant`: primary, secondary, ghost, danger; `size`: md, sm, or xs for surfaces with many actions, such as cards and toolbars — it grows back to a 36px target on touch screens; `loading`; `ariaLabel` when the text alone does not say what it acts on, such as a "Copy" beside a link) / `ui-icon-button` (`ariaLabel` required; `size`: md or xs) |
| Toggle chip / filter pill | `ui-tag` (`selected`, `(toggle)`) |
| Password input with show/hide | `ui-password-field` wrapped around your own `<input type="password">` (`label` names the field for the toggle's "Show …"/"Hide …"; don't bind `[type]` on the input) |
| Status pill | `ui-badge` (`intent`: neutral, info, success, warning, danger) |
| Surface | `ui-card` (`variant`: flat, elevated) |
| Dialog / bottom sheet | `ui-modal` (`open`, `labelledBy`, `size`, `(dismiss)` with a reason) / `ui-sheet` |
| Full-viewport dialog (a workspace over the page) | `ui-overlay` (`open`, `labelledBy`, `variant` fill or inset, `(dismiss)` on Escape; the content renders its own header and close) |
| Tabs | `ui-tabs` + `ui-tab` + `ui-tab-panel` (`size="sm"` on `ui-tabs` inside a card) |
| Empty list | `ui-empty-state` (`heading`, `body`) |
| Hover/focus hint / click-to-open explainer | `uiTooltip` directive / `ui-help-hint` (works on touch, can link a guide) |
| Loading | `ui-spinner` |
| Person/persona picture | `ui-avatar` |
| Markdown that may hold tables | `uiTableScroll` on `<markdown>` (`shared/ui/table-scroll`): wide tables scroll sideways instead of squeezing |
| Markdown from messages or files | `uiRemotePictures` on `<markdown>` (`shared/ui/remote-pictures`): a picture on another site is a link, and shows when it is clicked. The sanitizer (`core/utils/remote-media.helpers.ts`) puts the link there everywhere; without the directive, on the share site (`REMOTE_PICTURES_IN_PLACE`) and once a picture has failed to load, it opens a new tab |
| Icons | `ui-*-icon` components in `shared/ui/icons` |
| Behaviour | `shared/ui/helpers`: `SelectionModel`, focus trap, body scroll lock, keyboard helpers, initials |

## Colours and theming

- Use the theme tokens (`src/styles/tokens.scss` lists the names, `themes.scss` has the light and dark values): `var(--text-primary)`, `var(--bg-card)`, `var(--accent)`, and so on. In SCSS, the Tailwind bridge names such as `var(--color-accent)` and `var(--color-border-base)` work too, and so do Tailwind classes like `bg-surface-card` and `text-text-primary`.
- Prefer tokens over hard-coded hex colours and per-element `dark:` Tailwind variants (older screens still have some). The tokens already switch between light and dark, so a new screen needs no dark-mode-specific styling.
- When one surface needs its own colour, give it its own token in `themes.scss` rather than changing a shared one. For example, the user chat bubble reads `--user-bubble`, not `--accent`.
- Secondary text uses `--text-secondary`; quieter text (timestamps, hints, counters) uses `--text-muted`. Both meet 4.5:1 on `--bg-base` and `--bg-card` in dark. In light, `--text-muted` is 4.4:1 on `--bg-base`, so keep muted body text on cards there. Don't use Tailwind greys (`text-gray-500` and friends) for text; `text-text-muted` is the same colour in light and passes in dark.

## Type sizes

- New font sizes come from the type ramp in `src/styles/typography.scss`: `var(--text-sm)` in styles, `text-sm` in templates. The steps are `2xs` 10px, `xs` 12px, `compact` 13px, `sm` 14px, `base` 16px, `md` 18px, `lg` 20px, `xl` 24px, `2xl` 30px, `3xl` 36px. Note that `text-lg`, `text-xl`, `text-2xl` and `text-3xl` follow this ramp, not Tailwind's defaults.
- Avoid raw `px` and ad-hoc `rem` font sizes and `text-[…]` arbitrary sizes. Older screens still have plenty; moving them onto the ramp (with a CI check) is a separate, coordinated change.
- Readable text starts at `--text-xs`. `--text-2xs` is for counters and badges only.
- Size text in `rem` so it follows the **Text size** preference (Settings → Profile), which scales the root font size per device. `px` font sizes ignore it. Breakpoints stay in `px`, so a larger text size doesn't switch a tablet into the phone layout the way browser zoom does. Large and Larger are 125% and 150% (112.5% and 125% on phones, under 600px wide or a touch screen under 500px tall). Check new UI at Larger as well as Default, on a phone and in the 320px side panel. A grid with one column needs `grid-template-columns: minmax(0, 1fr)`, or its implicit column grows to its content and runs off a phone.
- Text inside a fixed-width column (the 320px side panel, cards) must be able to wrap: give long user content `overflow-wrap: anywhere`, and give flex and grid children `min-width: 0` so one long URL can't widen the column.
