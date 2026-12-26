# O3 historical search and workspace help

December 26, 2026. REP-2, HRP-3/5 and GUI-3. The [V2 interface inventory](../../Workspaces/V2_INTERFACES.md) links the editable requirements, field catalogues and bilingual help. The shipped entry documents are the workspace shell, System Admin console and web chat. The tenant gateway adds its Admin editors to the workspace shell.

## Decision

O3 v1, iteration 1, approved for implementation at 88/100. Security 23/25, scalability 17/20, architecture 22/25, user experience 13/15 and functionality 13/15. Explicit parentheses keep both interpretations available. Existing array queries keep their meaning. The browser and API limit expression size and depth. Text and hint updates require a rebuild. Language changes wait for a new page load when someone is already working. This avoids interrupting drafts, calls and chats.

Independent review identified ambiguous mixed conditions, possible leakage of translated values into requests, common sign-in errors and an untranslated accessibility label. Tests cover group precedence and identity preservation. Known error messages and the workflow graph label are now localized. Browser testing also identified a sign-in reset that erased four Admin choice lists. It now clears the tenant-specific lists and retains trigger, role, permission and action options.

## Verification

- In disposable Docker, `node deploy/local/Test-TaskRouter.cjs --core-services` exercised the reporting endpoint through the signed TLS gateway. Two rounds returned the expected four visits for an outer voice alternative and one for an inner alternative. Queue scope, period, tenant, roles, cursor paging, invalid trees and the original login and duration filters passed. The initial run caught a Go vet issue in the test formatter. The corrected run passed.
- `node deploy/local/Test-Linux.cjs` built all packages, ran all Go tests in the supported Linux environment and ran the targeted vet checks. The browser-specific Go test was run separately on Windows.
- The platform and deployment Node suite passed 147 tests. One installed tenant/archive snapshot check remained opt-in and was skipped. Catalogue checks cover navigation keys, explicit anchors, static controls and literal translation calls. Independent QA repeated the focused operations, portal, catalogue and reporting browser tests.
- `TestGUILocaleChrome` used isolated Chrome profiles, the embedded assets, real CSP and a local signed-out API fixture. It verified initial English, a switch through the language control to Canadian French, console templates, the chat form, focus, Escape, the hover switch, both grouping hints, fixed option values and draft preservation. The first run exposed the missing Admin options. It passed after the reset fix.
- `records.chrome.cjs` checked both grouped previews and payloads in both languages at 390 pixels, including time changes, paging, a queue named Refresh and an agent lookup by former login. `work-history.chrome.cjs`, `Test-ReportingChrome.cjs`, Tenant Admin People and Settings Chrome checks passed. The Settings check covers French typed controls with unchanged defaults payloads.
- The inventory has 90 feature rows in eight Markdown tables. Nine JSON catalogues hold 3,146 English and Canadian French pairs, counted per catalogue. Content from tenants, opaque diagnostics and technical identifiers retain their supplied language. Coverage checks do not replace linguistic review of live workflows.

## Deployment scope

This evidence covers disposable Docker services and browser fixtures. The previous O2 installation remains the installed baseline. Deploy the matching platform and gateway together so the portal can serve the locale script and localized setup editors. Recheck all host routes, current sessions and the installed archive snapshot before claiming installed coverage. No schema change, voice-provider operation or customer traffic was required.
