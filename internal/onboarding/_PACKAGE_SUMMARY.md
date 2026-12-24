# Package: `internal/onboarding`

## Role
New-account onboarding (ADR 0x057): a new account answers "what brings you here?" from a catalogue of categories, picks one of that category's starter personalities, and starts in a chat with it.
The chosen starter is installed, made the default, and has a short list of activities seeded into its scratchpad.

## Responsibilities
- Mark each new account `pending` right after it is committed, when the deployment has a catalogue (`MarkNewAccount`, a `datastore.UserProvisionedHook`).
- Resolve the catalogue the chooser offers: a build-linked `CatalogueSource`, a JSON file, or the built-in one embedded in `catalogue/`.
- Serve the account's state (with the catalogue, stripped of prompts and source references, while pending).
- Install a chosen option once per account: its `source` through a build-registered `Installer`, else (or on failure) its inline personality.
  Then seed its scratchpad (`ScratchpadSeed`), make it the default personality, and record it on the preferences and in the audit log (category `onboarding`).
- Record a skip, which leaves the account to the personality wizard.
- Restart a finished onboarding (chose or skipped), so the account can pick a starter again: after deleting every personality, or from the personalities page's "add" card.
  `State.CanRestart` tells the app whether to offer it.
  The datastore refuses while the account is choosing or a choice is still installing.
  A choice with no starter after two minutes counts as abandoned (its server stopped mid-install) and can be restarted; `Choose` never takes one over, so a slow install cannot finish beside a second one.
  An account that already has personalities keeps its default: the starter is added beside them and does not become the default.

## Key types and entry points
- `NewService(store, logger, cfg)`; `Service.MarkNewAccount`, `State`, `Choose`, `Skip`, `Restart`, `Catalogue`, `Enabled`.
- `Config` / `ParseConfig` (`ONBOARDING_CATALOGUE`): unset (only with a linked source), `builtin`, `off`, or a file path.
- `Catalogue`, `Category`, `Option`, `SourceRef`, `Presentation`/`Presenter`/`RegisterPresenter` (a build describes a source's personality for the chooser: portrait path, no pictures), `PersonalitySpec` (inline personality; `image_style: "none"` is the no-pictures starter), `Starter`; `Validate`, `FindOption`, `ActivitiesFor`, `StartersFor`, `Public`.
- `BuiltinCatalogue`, `LoadCatalogueFile`, `LoadCatalogueFS`, `ParseCatalogue` (`catalogue_load.go`).
- Seams: `SetCatalogueSource(CatalogueSource)` and `RegisterInstaller(kind, Installer)`; `ErrCatalogueNotConfigured`.
- Errors for callers: `ErrUnavailable`, `ErrUnknownOption`, `ErrNotPending`, `ErrInstallFailed`.

## Dependencies
- **Inbound:** `internal/server` (construction, hook registration), `internal/handlers/starters` (HTTP); a build's plugin may link a catalogue source and installers.
- **Outbound:** `internal/datastore` (onboarding state, `CreatePersonality`, `SetDefaultPersonality`, `AppendPersonalityScratchpad`), `internal/models`.

## Non-obvious decisions
- New accounts only: marking happens in the post-commit provisioning hook, so existing accounts are never offered it.
  Signup does nothing slow; the install happens on the choose request.
- Once per account: `ClaimOnboardingChoice` moves `pending` to `chosen` with a conditional update before installing, so a double click or a second tab installs once.
  A failed install releases the claim (`ReleaseOnboardingChoice`) so the person can choose again; repeating a choice that succeeded returns the same starter.
- The install outlives a client that hangs up (`context.WithoutCancel`) and is bounded by `DefaultTimeout`; a source installer gets two thirds of it so the inline fallback can still run.
  Recording or releasing the choice has its own time after that, so a slow install is still settled.
- A linked source that answers `ErrCatalogueNotConfigured`, errors, panics or returns an invalid catalogue falls back to the file or built-in catalogue.
  A file that fails to load falls back to the built-in one, logged at start.
- Activities go into the scratchpad, not the system prompt: the scratchpad is per account, already in every turn's context, and rewritten at checkpoints, so the starter can tick items off and remove the section.
  It is appended after any scratchpad a marketplace listing shipped with.
  The seed also carries one fixed line (code, so a catalogue's own `scratchpad_intro` keeps it) nudging the starter to ask its getting-to-know-you questions with the `ask_user` tool rather than ending a turn on a list of questions.
- Option ids are unique across the whole catalogue (the account records the option, and its chips are looked up by it later).
  The same personality can appear under two categories with different ids.
- Catalogue JSON rejects unknown fields so a typo is not silently ignored.
- The built-in catalogue has one starter per category: Eddy, Pip, Saffron, Atlas, Quill and Wren (`catalogue/README.md`).
- The app opens the intro thread itself (web `IntroChatService`), so no chat exists before the account has a model it can use.

## Testing
- `onboarding_test.go` (fake store): config parsing, the built-in catalogue loads and resolves its prompt files, validation, catalogue resolution and every fallback, `Enabled` and marking per mode, the public view, choosing inline and from a source, every source-failure fallback, a failure releasing the claim, an install that uses all its time, an abandoned choice, repeat and conflicting choices, a hung-up client, skipping, restarting, and the scratchpad seed.
- `internal/datastore/onboarding_test.go`: the state machine's conditional updates and audit rows.
- `internal/handlers/starters/handler_test.go`: routes and status codes.
