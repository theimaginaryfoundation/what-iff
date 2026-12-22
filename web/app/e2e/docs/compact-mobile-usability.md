# Compact mobile usability regression suite

Tracking: #646. The suite lives at `tests/functional/nav/compact-mobile-usability.spec.ts`.

## Run

From the repository root, start the local mock API as described in [the E2E README](../README.md). From `web/app`:

```sh
npm run lint:e2e
npm run e2e -- compact-mobile-usability --project=chromium-desktop
npm run e2e -- compact-mobile-usability --project=chromium-mobile --project=webkit-mobile
```

The spec overrides the viewport and enables touch/mobile emulation in each project. This intentionally runs the compact matrix in the normal desktop-only PR shards without changing the entire CI matrix. The full/nightly run or the `e2e-full` PR label adds mobile Chromium and WebKit. No screenshot baselines are introduced by this spec; existing visual baselines must still pass.

## Coverage

| CSS viewport | Intent |
| --- | --- |
| 320 × 568 | Smallest supported design target |
| 360 × 640 | Compact Android-like viewport |
| 375 × 667 | Small iOS-like viewport |
| 390 × 844 | Contemporary phone |
| 430 × 932 | Large phone |
| 568 × 320 | Compact landscape |

Each viewport checks navigation and drawer release, command palette touch dismissal before/after simulated keyboard shrink, settings scroll and close, and long chat title/context sheet/composer/rotation/exit. The suite asserts that exit controls are visible, enabled and fully in the viewport before tapping, and checks root/body overflow. It does not claim every app feature is covered. Browser failures are actionable defects, not reasons to disable tests.

## Remaining device/manual coverage

Use real small Android and iOS phones and the native app/WebView when available. Test in portrait and landscape, light/dark themes, enlarged text and system display scaling, with the keyboard open and closed. For each surface: open, scroll to the last action, cancel/close/back, reopen, and verify the original screen remains operable. Check safe-area cutouts, system navigation bars, focus recovery, OS back gesture, long translated labels and long unbroken strings. For editors or viewers, horizontal scroll may be intentional inside the content but must not hide the exit control.

Prioritize new-thread/personality pickers, modes and skills, connector confirmation, file workspace (including viewers and editor toolbars), attachments, gallery, memory detail and nested confirmation dialogs. Record OS/browser/device, CSS viewport, exact steps, trace or screen recording, and expected/actual behavior in #646. Add functional cases as failures are isolated; do not close #646 based solely on emulation.
