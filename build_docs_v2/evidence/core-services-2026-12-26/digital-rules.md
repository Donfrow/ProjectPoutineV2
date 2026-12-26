# O4 digital workflow rules

December 26, 2026 · O4 v1 · VAR-4, VKD-1/4/5, EXP-1–5, REF-1–5, GUI-3

## What changed

The V1 review used ProjectPoutine `e02ca2d`, `GAPS.md` lines 728–744,
`services/workflow-ivr/internal/expr` and `admin-workspace/src/services/expression.ts`.
V1 identified missing type-aware suggestions, nested operations, arithmetic
and variable-based time comparisons in its builder. V1 already had other
expression capabilities in advanced text. V2 at `d5270b56` supported a
smaller set of conditions, scalar assignments and counter operations.
This scope combines the editor gaps with capabilities missing from V2.
The count below describes authoring and execution features in one workflow
release. The review identified no basis for counting all 20 as open V1 defects.

As the tenant settings owner, open [Tenant Admin → Workflows](../../Workspaces/V2_INTERFACES.md#digital-rules).
Create or open a **Digital / Standard** graph. Use **Digital rules** to try
the examples with synthetic values. Recheck the result after each edit.
Add or update the step, preview the graph and save separately.

## Feature checks

| # | Feature | Example and expected behavior |
|---|---|---|
| 1 | Type-aware suggestions | Choose Whole number. The choices include integer `attempts` and omit text `code`. |
| 2 | Build nested transformations | Start with text `code`, trim, uppercase and compare with `"QA"`. The builder produces `(upper(trim(code)) == "QA")`. |
| 3 | Build arithmetic comparisons | Add 2 to `attempts`, then compare with `limit`. The builder preserves the grouping in `((attempts + 2) >= limit)`. |
| 4 | Compare two date variables | Choose Date and time. `time(arrival) < time(deadline)` compares instants. Supply a UTC offset on each sample. |
| 5 | Editable recipes | Select one of 16 examples to fill the operation, source and sample values. The saved revision stays unchanged. |
| 6 | Typed trial runs | Test a rule with **Unset**, zero or false. `isSet(price)` stays false for an omitted input even with a saved default. |
| 7 | Compound decisions | `ready && !paused` selects the match path when ready and unpaused. Short-circuit evaluation skips unneeded operands. |
| 8 | Calculated assignments | Set a whole number with `attempts + 1` and read it in a later step. A sample of 2 gives 3. Text and boolean results are also supported. |
| 9 | Append to existing text | Append `#{{code}}` to `Ticket ` with code `QA-123` to obtain `Ticket #QA-123`. |
| 10 | Fill a text template | Write `Q-{{count}}:{{unknown}}` with count 2 and an absent second value to obtain `Q-2:`. Substitutions expand once. |
| 11 | Supply a fallback | `default(nickname, "Guest")` returns `Guest` for an absent name. Zero and false count as supplied values. |
| 12 | Exact decimal thresholds | `number(rate) + 0.2 == 0.3` matches text `0.1`. |
| 13 | Normalize and match a code | `startsWith(upper(trim(code)), "QC-")` accepts ` qc-15 `. |
| 14 | Extract and rewrite a reference | `replace(substring(code, 3), "-", "")` turns `QA-123-ABC` into `123ABC`. |
| 15 | Separate and rejoin fields | For `A,B,C`, `get(split(tags, ","), -1)` gives `C` and `join(split(tags, ","), " / ")` gives `A / B / C`. |
| 16 | List size and membership | `length(json(items)) >= 2 && has(json(items), "A")` matches the text sample `["A","B"]`. |
| 17 | Key lookup with fallback | `get(json(info), "tier", "Basic")` returns `Basic` for `{"region":"CA"}`. |
| 18 | Nested JSON conversion | `toJson(json(info))` preserves the structure of `{"order":{"items":[1,2]}}` in a text result. |
| 19 | Local calendar decisions | The Monday morning recipe checks weekday and hour in Toronto. It matches `2026-12-07T15:00:00Z`. |
| 20 | Elapsed deadlines across clock changes | `formatTime(time(arrival) + minutes(60), "America/Toronto")` for `2026-03-08T06:30:00Z` gives `2026-03-08T03:30:00-04:00`. |

## Verification

* The [browser fixture](../../../cmd/tenantportal/rules.chrome.cjs) checks
  features 1–6 at 390 px in English and Canadian French, including keyboard
  focus, help, stale responses, editing and explicit save. Requests for
  [all 16 recipes](../../../cmd/tenantadmin/testdata/rule_recipes.json)
  match the inputs evaluated by the [Tenant Admin tests](../../../cmd/tenantadmin/expression_test.go).
  The Chrome fixture supplies synthetic HTTP responses.
* [Workflow tests](../../../internal/workflow/formula_test.go) exercise
  features 7–20 through graph validation and execution. The Go and browser
  parsers share [81 syntax cases](../../../internal/workflow/expr/testdata/syntax_vectors.json).
  Checks include malformed input, limits, protected names, overflow,
  declaration conflicts, missing values and daylight changes.
* [Signed HTTP checks](../../../cmd/platform/expressions_linux_test.go)
  use isolated PostgreSQL roles and the real services. They cover the
  first trial on a new tenant, stale settings, authorization, tenant
  isolation, save, publication, trace privacy, failure and exact retry
  after service reconstruction. An active reference still blocks deletion
  after the draft changes. Publishing the replacement permits deletion.
  A conflicting declaration and workflow save cannot both commit.

Passed locally with the repository's cached dependencies and test images.
The [interface checks](../../Workspaces/V2_INTERFACES.md) include the locale
catalogue, workspace, console, chat, reporting, settings and rules. The Agent
and Supervisor work history browser regression also passed.

```powershell
go test -count=1 ./internal/operations ./internal/workflow/... ./internal/workflowauthor ./cmd/platform ./cmd/tenantadmin ./cmd/tenantportal ./cmd/workflow
node --test --test-isolation=none cmd/platform/locale.test.cjs cmd/tenantportal/expression-parser.test.cjs deploy/local/CoreServices.test.cjs deploy/local/WorkspaceUpgrade.test.cjs
node cmd/platform/work-history.chrome.cjs
node deploy/local/Test-Linux.cjs
node deploy/local/Test-CallbackNext.cjs --telephony
```

## Release boundary

The [contract](../../V2_IMPLEMENTATION_PLAN.md#o4-digital-workflow-expressions)
uses the existing settings owner, workflow revisions and tenant lock. A
single trial reads types without loading defaults into the evaluation.
Stateless graph preview uses explicit inputs. **Variables → Try a saved
workflow** can apply saved scalar defaults. Persisted synthetic runs check
current declarations before a new decision and retain the original trace
on an identical retry. A failed calculation leaves its target unchanged and
takes an explicit error path or stops with `evaluation_error`.

Only standard digital graphs accept these operations. Inputs and final
assignments are scalar. Build collections inside an expression or decode
JSON from text. Supply an explicit instant instead of `now()`. See the
[fixed limits](../../SYSTEM_BUILD_SPEC_APPENDIX_B_LIMITS.md). Legacy
conditions and voice execution keep their existing scope.

Verification used local and disposable environments. No installed deployment,
customer interaction, provider delivery, site load test or production
qualification was performed. Follow the [coordinated release notes](../../../deploy/local/core-services.md#digital-workflow-rules)
before making these revisions available to tenants.
