# V2 interface requirements and help

Use this inventory for a rebuild, redesign or feature change. Each linked Markdown table captures what users must still be able to do. The last four columns are the bilingual names and tips shown by **?**. Edit those cells to change the help. The platform embeds them at build time. The README files beside this guide record earlier V1 behavior.

| Interface | Entry and scope | Required features and editable help |
| --- | --- | --- |
| Sign-in and tenant portal | General sign-in or a tenant and role bookmark. The session determines access. | [Account access, language, help and legacy operator pages](../../cmd/platform/web/i18n/access.md) |
| System Admin | Operator console, including scoped tenant views | [Tenant lifecycle, service health, telephony, messaging, stations, operations, audit and access](../../cmd/platform/web/i18n/console.md) |
| Tenant Admin | Admin role. The tenant gateway adds setup editors and workflow design. | [People, permissions, routing, workflows, digital rules, typed samples, variables, defaults, media and history](../../cmd/platform/web/i18n/admin.md) |
| Agent | My work and assigned interactions | [Capacity, offers, channels, calls, callbacks, wrap-up, history and coaching](../../cmd/platform/web/i18n/agent.md) |
| Supervisor | Live queues within granted scope | [Live activity, assistance, callback outcomes, waiting work and agents](../../cmd/platform/web/i18n/supervisor.md) |
| Reporting | Routing report and Explore this period | [Period, nested search, identities, measures, CSV and all nine detail views](../../cmd/platform/web/i18n/reporting.md) |
| Quality | Reviews and scorecards | [Evidence, evaluations, surveys, feedback and scorecard history](../../cmd/platform/web/i18n/quality.md) |
| Visitor | Web chat at `/chat` with a valid invitation or conversation | [Messaging, refresh, retries, leaving and ending a chat](../../cmd/platform/web/i18n/chat.md) |

## Digital rules

In **Tenant Admin → Workflows**, open or create a **Digital** workflow with
the **Standard** role. The settings owner can use **Digital rules**. Choose
a path to add a step or select an existing formula to edit it. Use a recipe,
build a rule with typed operands, or enter an expression. Use only sample
data. **Try it** checks current declarations without loading saved defaults.
For a missing input, choose **Unset**. A false condition is a valid result.
Correct any errors and test the current rule again before applying it.

For example, try `upper(trim(code))` with a text sample of ` qa-123 ` and
a text target named `cleanCode`. Use the samples for graph preview before
adding the step. Preview the graph, save the draft and publish separately.
New conditions end the match path and continue the previous path otherwise.
Insert more steps on either path as needed. Use **Advanced graph JSON** for
existing custom connections. A saved synthetic run keeps the path and
revision. It never contacts customers.

**Variables** shows where a formula or template reads a name. Its type
choices must work with the other operands in both active and draft steps.
Remove all references before deleting a declaration. To test saved defaults
use **Variables → Try a saved workflow**. See the
[examples and limits](../evidence/core-services-2026-12-26/digital-rules.md).

## Historical search

Select a reporting period and time zone and run the summary. In **Explore this period**, select **Queue visits**, **Agent pickups** or **Intake receipts**. Date refers to entry, pickup or intake respectively. The start day is included and the end day is excluded. The period and filters above **Additional conditions** always apply. Leave the upper queue and channel filters blank when those fields should be alternatives.

For the following examples choose **Queue visits** and a period that includes December 1, 2026. Use the date and time control in the selected zone. For a repeated hour choose the intended offset. Use **Agent** to look up the account by name, current login or a complete former login. The selected account uses its UUID. After a change from `bfewster` to `brfewster`, either complete login resolves the same person and yesterday’s visits. The current login appears on the report.

**Include every voice visit within the period.** Start with **Add condition**. Under **Match all (AND)**, enter Date and time, then use **Add AND condition** for Queue and Agent. Choose **Add alternative (OR)** and set its new condition to Channel equals Voice. The outer group now accepts either branch.

```text
(Date > 2026-12-01 09:00 AND Queue = Support AND Agent = brfewster)
OR Channel = Voice
```

**Require the time and queue even for voice.** Start with a **Match all (AND)** group containing Date and time and Queue. Choose **Add subgroup**. In that group choose **Match any (OR)** and add Agent and Channel. Voice in another queue or before the cutoff no longer qualifies.

```text
Date > 2026-12-01 09:00 AND Queue = Support
AND (Agent = brfewster OR Channel = Voice)
```

Read the live preview before running. Remove an unwanted subgroup explicitly. Empty groups and unfinished rules block the search. [Query limits](../SYSTEM_BUILD_SPEC_APPENDIX_B_LIMITS.md) apply. Legacy arrays retain their original OR-of-AND meaning.

## Changing a feature

1. Find the affected table above and review its normal entry point, role, prerequisites, disabled states, recovery and outcomes. Record added or changed behavior in the same change. Keep existing keys stable across renames. Remove retired rows and their anchors together. Add a row to this index for a new interface.
2. Use a six-column Markdown table with the exact header below. Each row occupies one line. Use plain text without embedded pipes, HTML or Markdown formatting. The second cell is for maintainers. The other cells supply the help key, names and actionable hints. Keep hints free of private data, system keys and secrets.
3. The first key segment selects the interface. Match the second segment to the navigation key on Admin, System Admin and Quality, or the view key on Reporting. Use further dot-separated segments for subfeatures. The page help button lists the current topics. For a specific hint add `data-help="reporting.conditions"` to a static heading that survives redraw. The button supports hover, focus, click and tap. Escape dismisses a tip or closes the dialog. **Show hover tips** controls automatic tips.
4. Update the labels and checks below. Exercise affected pages in both locales. Verify that field values, names, permissions and requests stay the same. Record the checks and rollout status in the handoff.

```markdown
| Key | Required behavior | en-US | fr-CA | Hint en-US | Hint fr-CA |
| --- | --- | --- | --- | --- | --- |
| agent.example | Preserve the example action. | Example | Exemple | Select a row to view it. | Sélectionnez une ligne pour l’afficher. |
```

## Language and field labels

Choose **English (US)** or **Français (Canada)** in the header. The default is en-US. Each browser origin saves its own choice. A change on an empty sign-in form reloads immediately. A sign-in with text, an open workspace or a chat retains its state until the next page load. Complete or save the current task first. Browser storage is needed to remember the choice.

- The [locale runtime](../../cmd/platform/web/locale.js) applies the document language before other scripts. English source strings serve as message keys in [static.json](../../cmd/platform/web/i18n/static.json). Include the Canadian French string for each text node, title, placeholder, alternate text and accessible label. Explicit overrides use `data-i18n`, `data-i18n-title`, `data-i18n-placeholder`, `data-i18n-alt` and `data-i18n-aria-label`. Keep the source as an English fallback. Use an explicit option value for every translated choice.
- Dynamic scripts obtain a translator with `globalThis.PoutineUI?.translator("reports") || (source => source)`. Wrap the authored literal and put its French equivalent in the matching [catalogue](../../cmd/platform/web/i18n). Preserve significant spaces and named substitutions. Use the chosen locale for presentation and keep timestamps and numeric values canonical on the wire. Common service errors use [errors.json](../../cmd/platform/web/i18n/errors.json). Unknown diagnostics retain their source text.
- Keep user names, queue names, customer text, raw identifiers, configured content, technical trace values and API tokens unchanged. Mark any server-injected HTML data with `translate="no"`. Never pass rendered user content to a translator. Bind results as text. The public bundle contains generic copy only.
- [The Go loader](../../cmd/platform/locale.go) validates Markdown and JSON, then packages display strings into the same-origin locale script. Rebuild the platform after editing a table or catalogue. Rebuild the portal when changing its admin scripts or asset allowlist. No separate generated file needs committing.

## Checks for every change

Run from the repository root in the supported environment.

```powershell
node --test --test-isolation=none cmd/platform/locale.test.cjs
go test -count=1 ./internal/operations ./cmd/platform ./cmd/tenantportal
$env:POUTINE_TEST_CHROME = "C:\Program Files\Google\Chrome\Application\chrome.exe"
go test -count=1 ./cmd/platform -run TestGUILocaleChrome
node cmd/platform/records.chrome.cjs
node cmd/tenantportal/settings.test.cjs
node --test cmd/tenantportal/expression-parser.test.cjs
node cmd/tenantportal/rules.chrome.cjs
```

The automated checks verify registered navigation, help anchors, missing or duplicate entries, the three HTML shells, tagged labels and sample workflows. Review new dynamic messages and prerequisite changes manually as well. Follow the [build guide](../AI_BUILD_GUIDE.md) for the remaining regression and isolated deployment checks.
