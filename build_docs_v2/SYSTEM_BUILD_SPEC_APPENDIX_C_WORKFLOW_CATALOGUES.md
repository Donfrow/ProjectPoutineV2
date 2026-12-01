# Build Specification — Appendix C: Workflow catalogues

Complete lists a builder needs for the workflow engine: step catalogue with fields and exits, variable kinds and assignment operations, the expression language, system variables, built-in system prompts. Requirement IDs here extend spec §10. Normative words as in the spec. Names in `code style` are suggested identifiers; the **on-screen** names are the authority for UI text.

## C.1 Workflow types and where each step may run

| Workflow type | Runs when | Step restriction |
|---|---|---|
| **Voice** | A live call | Any step marked V |
| **Digital** | Chat, SMS, e-mail, WhatsApp, custom API | Any step marked D; type is permanent and enforced at save |
| **In-queue treatment** | A second concurrent walk while a task is `Pending`/`Reserved` | Set on the Initiator; must end in an explicit loop-back |
| **Callback alert** | While a queue callback waits (digital type; Initiator option *Callback Pre-Notification*; never together with In-Queue Treatment) | Condition, Set Variable, Log Entry, Schedule, Queue Info, Queue Stats, Disconnect (Disconnect only ends the alert) |
| **Post-interaction** | After final completion (digital type; Initiator option) | Condition, Set Variable, List, Log Entry, Schedule, Queue Info, Queue Stats, Data Table, Web Request (inline), Disconnect |
| **Survey** | On a held voice caller after the agent leaves | Any voice step except those that enqueue, call back, record voicemail, transfer or send a Web Request that parks; limited by the same save-time rule |
| **Button workflow** | An agent presses a custom button | Digital: the post-interaction set plus Widget Notification; voice: no Enqueue, Callback, Voicemail, Transfer to Agent or Web Request |

- **WFC-1** Each Flow has exactly one Initiator (Start) pseudo-step that carries its role flags (In-Queue Treatment, Callback Pre-Notification, post-interaction/survey/button role, outbound caller-ID variable, and for callback-alert workflows the hours schedule). The server refuses a save whose steps are not allowed for the Flow's type or role, with a plain sentence naming the step. The editor palette, the server rule and this table are kept in agreement by a test.
- **WFC-2** Every step has a stable id, a position, optional width/height and comment, a *next* edge and — for every step that can fail except Disconnect — an optional **error edge**. Where the error edge is connected the failure takes it; unconnected, a step with a standard exit takes that exit and a step without one ends the pass; the Interaction Log narrates all three outcomes (ILG-5). A step's own dedicated outcomes (Callback/Voicemail failure exit, Collect Digits timeout exit, Schedule *error* outcome, Data Table *no matching row* and *several rows* exits, Web Request status-code exits) are expected routes distinct from the error edge.
- **WFC-3** Every ref-bindable field (queue, schedule, prompt, workflow, agent, authorization profile, file) has a parallel *variable* field; presence of the variable means variable mode and the variable wins. One shared resolver serves all call sites.

## C.2 Step catalogue

V = voice, D = digital. Fields are listed by meaning; exact names are yours to define.

| Step | V | D | Fields | Exits | Notes |
|---|:-:|:-:|---|---|---|
| **Initiator (Start)** | ● | ● | role flags (above); outbound caller-ID variable; callback pre-notification hours schedule | next | Always present |
| **Audio** | ● | | audio source (prompt asset, prompt-reference variable, TTS text with voice/language/rate/pitch, or TTS text from a text variable); allow DTMF type-ahead; synchronous | next, error | Parks until the prompt completes (cursor saved first, D-4) |
| **Music on Hold** | ● | | audio source; resume mode (elapsed / explicit) | next, error | Parks on segment end |
| **Menu** | ● | | prompt; barge-in; digit → exit map; no-input timeout seconds | per digit (a digit with no exit follows the standard rules), error | Digit pressed during a plain prompt must not be captured by the next node (lesson 17) |
| **Collect Digits** | ● | | prompt; target variable (may be **secure**); terminator digit; minimum and maximum digits; timeout seconds | next, timeout, error | A timeout clears any earlier value; a secure target uses protected collection (PDT-1…5) |
| **Voicemail** | ● | | queue (fixed/variable); task type; availability schedule (simple/profile, fixed/variable); minimum minutes before close | next, failure, error | Records the caller; stores as an interaction recording and enqueues a voicemail-kind task |
| **Reply Message** | | ● | body (literal with `{{variables}}` or a text variable); wait for reply | next (reply received), error | A waiting step parks until the customer's next message (no timeout/re-prompt: see §21.1) |
| **Queue Info** | ● | ● | QPW-14 | next, error | Silent |
| **Queue Stats** | ● | ● | queue (fixed/variable); channel (optional; fixed or text variable; empty = any); attributes (flow attributes switch — **off** by default —, an attributes variable, explicit entries each with name/value literal or variable); outputs: list of data point → whole-number variable | next, error | Data points: `logged in`, `available`, `busy` (on an interaction), `unavailable` (logged in but not available), `assigned`. Asked of the **router**, not Queue Position; zero agents is a real answer; all outputs written or none; at least one output, none shared, reserved names refused; a variable channel that is unset/not text/unknown takes the error exit |
| **Web Request** | ● | ● | WEB-2…8 | normal, error, per listed status code | Parks in live walks |
| **Data Table** | ● | ● | DT-8 | found, no match, several, error | Inline |
| **Schedule** | ● | ● | schedule (simple/profile, fixed/variable); time zone variable; "check at" date-time variable; customer time zone variable | Open, Closed, Otherwise (always); optional Holiday, Event, Manual Override, Closing Soon, Evaluation Error | Outputs `schedule.*` variables (C.5). A closed result with no connected branch follows *Otherwise* |
| **Callback** | ● | ● | queue (fixed/variable); task type; callback number variable; ani variable; confirmation and failure audio; failure exit; availability schedule and minimum minutes before close; **call-at** date-time variable; customer time-zone variable; estimated-wait and position alert rules (CBK-10) | next, failure | Converts/enqueues a callback; stores all variables (CBK-9) |
| **Enqueue** | ● | ● | C.3 | terminal (a task now exists) | Terminal outcome |
| **Transfer to Agent** | ● | ● | agent (fixed or agent-reference variable); fallback queue | terminal | Direct-to-agent primitive (§8.6); a Transfer after an Enqueue needs an explicit "resume the exact leg" operation |
| **Sub-Workflow** | ● | ● | target workflow (fixed/variable) | terminal (tail call) | Same type only (refused at save for a fixed target; checked at run for a variable) |
| **Disconnect** | ● | ● | — | terminal | In an alert or post workflow it only ends that workflow |
| **Condition** | ● | ● | expression (C.4) or the rule builder; ≥ 1 branch + *otherwise* | per branch, otherwise, error | Must yield true/false; type-checked at save against declared variable types |
| **Set Variable** | ● | ● | variable; operation (C.6); value | next, error | Matched to the variable's kind; variables created on save take the type of the step that fills them (two disagreeing steps refuse the save naming the variable) |
| **Attributes** (set/remove) | ● | ● | operation add/remove/clear; attribute name (literal or text variable); value (literal or variable); output attributes-variable (default `system.attributes`) | next, error | The only writer of attribute variables |
| **List** | ● | ● | operation add/remove/clear; list variable; item (by name or id, or a variable); "do not append system defaults" for disposition lists | next, error | The only writer of list variables |
| **Log Entry** | ● | ● | message (1–400, `{{variables}}`); level; supervisor viewable | next | Cannot fail |
| **Time Zone Difference** | ● | ● | zone 1 and zone 2 (literal or variable); "work it out at" date-time variable; output minutes (whole-number variable) and `±HH:MM` text variable | next, error | DST-correct at the given instant |
| **Widget Notification** | ● | ● | banner; action (set or clear); message (`{{variables}}`) | next | Never fails the walk; message cut at the banner limit |

**Basic in-queue treatment steps** (Enqueue's simple treatment): *Message* (plays one audio/TTS then falls through), *Menu* (prompt + digit outcomes + no-input timeout; digit outcomes: **disconnect**, **queue callback** or **voicemail**), *Music on hold* (hold duration seconds), *Queue position* (spoken announcement, QPW-15), *Go to* (jump to a step; **the last step MUST be a Go to**, rejected at save otherwise). Every basic outcome **compiles to a real node** (a queue-callback choice that compiled to a Disconnect placeholder and did nothing is a defect, lesson 36).

## C.3 The Enqueue step

- **ENQ-1 Queue and treatment.** Queue fixed or a queue-reference variable (variable wins). In-queue treatment: none, a *basic* step list, or an **advanced** treatment workflow (fixed or variable; must be flagged In-Queue Treatment).
- **ENQ-2 Task type and attributes.** The interaction's channel determines the task type; required attributes are the flow's attributes (including those it arrived with). Direct enqueue and routed enqueue check the channel entitlement and, for custom API types, an active connection (CH-1, DCH-12).
- **ENQ-3 Dispositions.** Group variable, *do not append system defaults* box, mode `add|replace|replace queue|replace campaign` (each queue/campaign replacement optionally decided by a variable) — DSP-2…4.
- **ENQ-4 Wrap-up timer.** An explicit seconds value or the reserved override variable (DSP-5; a stamped 0 wins).
- **ENQ-5 Custom Information.** A set id (or variable), mode `replace|add`, and the replace-queue/replace-campaign switches (CI-4).
- **ENQ-6 Recording.** *Record call*, *Secure Pause allowed* (Yes/No/true-false variable; unset = say nothing; a non-boolean variable = No) and *Secure Pause seconds* (REC-3).
- **ENQ-7 Post-interaction behaviour** for the three triggers (PIX-4/5).
- **ENQ-8 Prefer the last agent.** Enqueue through the normal matcher and optionally give a qualified recent or specified agent a preferred hold (ACD-17/18). All "use it or not" choices are Yes/No or a true/false variable (a variable not set to true/false = **No**): *Prefer the last agent*, *Use a specific agent* (a fixed agent or an agent-reference variable), *Use the last agent*, *Also look at other kinds of interaction*. Options: applies-to (kinds of interaction, fixed or a list variable); agent kind **any/queue/manual** (text channel) — queue/any for e-mail; **scope** same channel (default), any channel, or a list of 1–20 distinct channels; recency **window** in minutes (1–43,200) optionally counting only **open minutes** of a schedule (fixed or schedule-reference variable; no schedule = wall-clock); optional **wait** (0–86,400 s) with *held interaction goes first* (Yes/No/variable; only meaningful with a wait; both fixed and variable set is refused). Every setting may instead come from a variable holding a **valid** value (anything else is ignored and the step's fixed value applies; one Interaction Log entry says what each decided and where from). Decision order: specific agent first, then last agent; candidate sources are the channel's own last-agent facts (text and e-mail) or the router's customer-agent history (every other channel/scope) with the **customer key carried** from `task.received` through any park to every Enqueue (even a step with no stickiness, so the agent is remembered for a later interaction); (1) facts exist for that kind; (2) the id/time pair is set; (3) time since then within the window (open-minutes query with `capped`/error ⇒ skip, never guess); (4) the agent is free **now** (status `Available`, member of the target queue, channel ready with headroom) ⇒ a **short prioritized preferred hold** (starting default 5 s), with ordinary matching ownership, channel and queue checks; a **logged-in-but-busy** agent with a wait configured ⇒ a **hold** (ACD-17) instead of a skip; an agent not logged in, not in the queue or not taking this kind of work is never waited for. A missing customer id is normal (skips only the history lookup; a variable-named agent still applies). Any skip queues normally; a permanent refusal of the optional preference may fall back to ordinary enqueue once. Resolve ambiguous intake against the same identity before altering the decision; every exit writes an Interaction Log entry.

## C.4 Variables

- **VKD-1 Kinds.** *Scalar:* text, whole number, true/false (a declared `value_type`, required when a variable is created; a variable a flow merely mentions is "not declared" and accepted anywhere until declared); phone number (caller-ID type); date and time (ISO 8601 text); time zone (canonical IANA name chosen from a list). *Reference* (stores an id; the editor filters pickers by kind): queue, schedule (value carries kind simple|profile), prompt, workflow, agent, authorization profile, file. *Lists:* workflow list, queue list, prompt list, disposition list (each holds only its kind, unique items in insertion order; a JSON array at run time). *Attributes:* attribute name → number or boolean. A **kind is immutable** after creation; a **declared scalar type may be changed** only after the server re-checks every workflow using the variable as the new type and refuses (listing up to 5 workflows and the step) if any would stop saving; the change is ordered against concurrent workflow saves by the variable's row (a save records the declared types it names and refuses with a "types changed" error if one differs); a reported variable or one in a Custom Information set cannot change type; making a variable secure clears its type.
- **VKD-2 Defaults.** Scalar variables may have a **default value** of their type (a database check enforces it); seeded reference variables exist per tenant (C.5 section 1). A default is never stored as if a step set it.
- **VKD-3 Flags.** *Secure* (one-way; never on reference kinds or reserved names), *reported* (Custom Information, CI-1), *read-only* (system).
- **VKD-4 Variable rules the API enforces.** Names validated; a system name (`system.` or `system_` prefix, or a seeded name) cannot be created, renamed, deleted or made secure; system variables cannot be assigned by Set Variable, Collect Digits or any step output; renames rewrite every reference **including other services' references** (queue/campaign names) in one transaction; deleting a variable in use is refused (where-used); editing a variable must not edit workflows the caller cannot edit; a flow save **creates** variables it names (untagged — decide ownership); a variable's kind is immutable. Typed step fields (a whole number, text, true/false, time zone) are checked on every save against the variable's **declared** shape; a refusal names step, field and variable; a variable with no declared type is accepted; a secure variable is refused everywhere except where C.4/SECV-3 allows; unreadable variables ⇒ the save is refused `Unavailable` (never unchecked).
- **VKD-5 Set Variable operations.** `set whole number`, `increment`, `decrement` (overflow-safe), `set text`, `concatenate`, `set true/false`, `set queue`, `set schedule`, `set prompt`, `set workflow`, `set agent`, `set authorization profile`, `set file`, `set caller-ID (ANI)`, `set time zone`, `set date and time`, `set expression`. A never-set counter reads as 0, text as empty, boolean as false beside a scalar (**unlike** an attributes entry, whose missing value is `null`, not 0 or false). `{{name}}` in text, ANI, time-zone and date-time values and in Log Entry is replaced by the variable's value; a **secure** variable shows `****`.
- **VKD-6 Reserved names.** `system_default_*` (tenant defaults, never readable or writable by any workflow) and `system_override_*` (one reserved workflow variable per default+override setting, assignable within its range); no workflow can bind or write a default.

## C.5 The expression language

- **EXP-1 Purpose and safety.** Used by Condition and Set Variable *expression*. Small, side-effect free, dependency free: no assignment, loops, recursion, regular expressions, network or clock **except the documented time functions that take the instant as an argument or call `now()` once**; evaluation always terminates quickly and reads only the variables handed to it. The Go evaluator and the editor's parser share one test-vector file so they cannot drift; a **rule builder** and a **Try-it** panel (which runs the same type check against declared types and returns a `typeProblem`) are required.
- **EXP-2 Grammar** (lowest to highest precedence): `||`, `&&`, `==` `!=`, `<` `<=` `>` `>=`, `+` `-`, `*` `/` `%`, unary `!` `-` `+`, postfix `[index]` and `name(args)`. Literals: numbers (`12`, `3.5`), text `"…"` (a backslash escapes only `\"` and `\\`; any other backslash is kept), `true`, `false`, `null`, lists `[1, "a"]`, key/value lists `{"k": 1}`. A bare name is a workflow variable; names may contain letters, digits, `_`, and `.` or `-` **between** word characters (`system.caller_ani`, `my-var` — write a space around a minus to subtract); a name with spaces or other punctuation is written between backticks. Every condition the original "variable op literal" language accepted keeps its meaning.
- **EXP-3 Limits** (fixed safety bounds, defaults; decide whether to register them): source ≤ 2,000 characters, ≤ 400 syntax nodes, nesting depth ≤ 40, stored JSON values readable by the expression ≤ 64 KiB and JSON depth ≤ 20, evaluation step budget (default 20,000).
- **EXP-4 Typing.** The checker mirrors the evaluator and reports only what would error at run time or, for `==`/`!=`, two known different types; unknown is `any` and never complained about; a reference variable reads as its id (text), a list variable as a list, an attributes set as a key/value list, a secure or undeclared variable as `any`. A Condition must yield true/false; a Set expression's result must fit its variable. Integer overflow on increment/decrement, unbounded concatenation/template expansion, `substring` overflow, `replace`/`join` amplification (checked **before** the result-size check) and decimal precision (1e-480 must not become zero) are defects to test. Decimal arithmetic is exact (arbitrary-precision rational; only a division is rounded, to 20 places; `0.1 + 0.2 = 0.3`).
- **EXP-5 Functions** (complete list):

| Group | Function | Meaning |
|---|---|---|
| Size and membership | `length(x)` | characters of text, items of a list, entries of a key/value list |
| | `contains(x, part)` | text contains part; list contains item; key/value list has key |
| | `has(x, item)` | list contains item; key/value list has key |
| | `isSet(x)` | false for an unset variable or `null` |
| | `default(x, fallback)` | `x` if set else fallback |
| Lists / key-value | `get(x, pos_or_key[, fallback])` | element (a negative position counts from the end) |
| | `keys(kv)` / `values(kv)` | keys (sorted) / values (in key order) |
| | `indexOf(x, part_or_item)` | position or −1 |
| Text | `startsWith`, `endsWith`, `lower`, `upper`, `trim` | as named |
| | `replace(text, old, new)`, `substring(text, start[, length])`, `split(text, sep)`, `join(list, sep)` | as named |
| Conversion | `json(text)` / `toJson(x)` | decode (null if invalid) / encode |
| | `string(x)`, `int(x)` (null if not a number; truncates decimals), `number(x)` (exact decimals; null if not a number) | |
| Time | `now()`, `time(text[, zone])` (null if not a date/time), `formatTime(moment, zone)` (ISO 8601 on that zone's clock), `hour`, `minute`, `weekday` ("Monday"…"Sunday"), `day`, `month`, `year` (all `(moment, zone)`), `minutes(n)`, `hours(n)`, `days(n)` (n units as seconds; a day = 24 h) | |

- **EXP-6 Attributes in expressions.** `system.attributes` is a key/value list (`has(system.attributes, "Spanish")`, `system.attributes["Spanish"] >= 50`, `keys(...)`, `length(...)`, `get(..., "Tier", 0)`); a missing attribute is `null` (neither equal to 0 nor ordered against anything); nothing can assign it.

## C.6 System variables (complete list)

Naming convention: a **dot** (`system.<name>`) = a platform-filled fact or list; an **underscore** (`system_<name>`) = setting-derived or workflow-set; the Schedule step's outputs use `schedule.<name>`. A test fails when a platform name breaks the convention. *Written by*: **Platform** (the engine; a workflow only reads), **Workflow** (seeded so it is always listed; the workflow assigns it), **Workflow (override)**. Every system variable is **reported** by default (cannot be turned off) except the customer's typed last message and the caller-number (own column).

**1. Seeded for every tenant (workflow-assigned)**

| Name | Kind | Purpose |
|---|---|---|
| `queue_ref` | queue | A queue for any step that takes a queue from a variable |
| `callback_queue_ref` | queue | The queue a Callback step uses when chosen at run time |
| `voicemail_queue_ref` | queue | The queue a Voicemail step uses when chosen at run time |
| `schedule_ref` | schedule | A schedule for a step that takes one from a variable |
| `callbacks_allowed_schedule_ref` | schedule | When callbacks are allowed (inside a Callback Pre-Notification workflow the platform fills it with that workflow's alert hours schedule) |
| `voicemail_allowed_schedule_ref` | schedule | When voicemail is allowed |
| `prompt_ref` | prompt | A prompt for an Audio step |
| `workflow_ref` | workflow | A workflow for a Sub-Workflow step or in-queue treatment |
| `system_callback_at_datetime` | date and time | **Book a queue callback for a moment** (ISO 8601; no offset ⇒ the customer's time zone if set else the business time zone; an offset gives one exact moment; past or non-date text takes the Callback failure path); leave unset for an immediate callback |
| `system_customer_time_zone` | time zone | The customer's own zone (unset = business zone) |

**2. Platform-filled**

| Name | Type | Filled when | Holds |
|---|---|---|---|
| `system.caller_ani` | text | start | Caller's number as sent (empty when withheld) |
| `system.direction` | text | start | `inbound` or `outbound`, from the creating channel (required, no default) |
| `system.from_address` | text | start | Who it came from (inbound: customer's number/address/visitor; outbound: your number or mailbox); reported |
| `system.to_address` | text | start | Who it went to (inbound: the number, mailbox or widget reached; outbound: the customer); never empty; reported |
| `system.caller_ani_callable` | true/false | start | True when the number has ≥ 7 digits (callable) |
| `system.callback_entered_number` | text | the simple queue callback collects it | Digits keyed for a different callback number |
| `system.last_message` | text | a Reply Message step that waits receives a reply | The customer's latest text reply (**not reported**) |
| `system.attributes` | attributes | start and after each Attributes step | Everything the interaction has; `{}` when none (never unset) |
| `system.disposition_list` | disposition list | a List step adds/removes | Groups and dispositions this interaction adds/removes for its agent; a removal is kept marked with a leading `-` |
| `system.disconnect_type` | text | a post-interaction workflow runs | `far_end` or `near_end` |
| `system.disposition` | text | a post-interaction workflow runs | The **name** of the chosen disposition, or empty |
| `system.last_error` | text | whenever a step fails | The last failure in plain words; never holds a value, secret, web address or internal address; not cleared by later success |
| `system.sms_last_agent_id` / `_sent_at` | text / date-time (UTC) | a new SMS arrives | The agent who last texted this customer in any way / when |
| `system.sms_last_queue_agent_id` / `_sent_at` | text / date-time | same | The agent who last texted inside a queue interaction / when |
| `system.sms_last_manual_agent_id` / `_sent_at` | text / date-time | same | The agent who last texted a message they composed / when |
| `system.sms_last_automated_sent_at` | date-time | same | When the platform last sent an automatic text (never an agent id) |
| `system.email_last_agent_id` / `_sent_at`, `system.email_last_queue_agent_id` / `_sent_at` | as SMS | a new e-mail arrives | Same idea matched by the customer's address across all the tenant's mailboxes (no manual or automatic pair) |
| `schedule.availability` | text | after a Schedule step | `OPEN` or `CLOSED` |
| `schedule.reason` | text | after a Schedule step | `REGULAR_HOURS`, `HOLIDAY`, `EVENT`, `MANUAL_OVERRIDE`, … |
| `schedule.minutes_until_close` | number | after a Schedule step | When open and a close is known |
| `schedule.local_time` | text | after a Schedule step | The checked moment on the schedule's own clock |
| `schedule.time_zone` | text | after a Schedule step | The schedule's zone |
| `schedule.next_change_at` | text | after a Schedule step | When the answer next changes (unset when unknown) |

"Last agent" facts are **unset** when there is nothing to report (ask with `isSet`, never by comparing with empty text); an id and its time are set **together or not at all**; only texts/e-mails really delivered count; the agent id is the id the router knows the agent by. Voice and chat have no such variables (voice needs history from reporting; chat has no continuing conversation); the router's customer-agent history serves them (ACD-19).

**3. Read-only facts inside a callback alert workflow** (unset when they do not apply, never guessed; never written back)

`system.qcb_alert_trigger` (`ewt` or `position`), `system.qcb_alert_threshold` (minutes or place just reached), `system.qcb_alert_threshold_source` (the step's own number, a variable, or the standard setting), `system.qcb_ewt_seconds`, `system.qcb_ewt_minutes` (rounded up), `system.qcb_position` (1 = next), `system.qcb_deferred` (true when Call Later or a missed attempt paused it at least once; stays false for a booked callback), `system.qcb_defer_count`, `system.qcb_episode` (0 for the first wait, +1 each time a pause ends), `system.qcb_attempt`, `system.qcb_max_attempts`, `system.qcb_last_defer_reason_id`, `system.qcb_last_defer_reason_name` (empty when the agent typed their own), `system.qcb_last_defer_reason_kind` (`registry|free_text|system|legacy`), `system.qcb_last_defer_minutes`, `system.qcb_minutes_until_close`.

**4. Settings** — each default+override setting defines `system_default_<key>` (tenant default; no workflow can read or assign it) and `system_override_<key>` (reserved workflow variable; assignable within range), listed in Appendix A.

## C.7 Built-in system prompts (complete list)

A fixed phrase the **platform** speaks on its own (free of per-call data, MLB-3). A tenant may only override (custom TTS text or an uploaded recording) or reset. Keys are immutable (overrides are stored under them). All are used by the simple queue-callback dialogue.

| Key | On-screen name | Default wording |
|---|---|---|
| `callback.ani_intro` | Callback: your number is | "We can call you back at the number you are calling from, which is:" |
| `callback.confirm_options` | Callback: confirm or change the number | "If that is correct, press 1. To use a different number, press 2." |
| `callback.enter_number` | Callback: enter a number | "Please enter the number we should call you back on, including the area code, then press the pound key." |
| `callback.entered_intro` | Callback: you entered | "You entered:" |
| `callback.confirm_entered_options` | Callback: confirm the entered number | "If that is correct, press 1. To enter the number again, press 2." |
| `callback.confirmed` | Callback: confirmed | "Thank you. We will call you back as soon as an agent is available. Goodbye." |
| `callback.failed` | Callback: could not arrange | "Sorry, we are unable to arrange a callback to that number." |

The per-call number read-back (SSML digits generated by the workflow engine) plays **between** two prompts so that an uploaded recording never breaks it. The queue-position announcement wording (QPW-15) is a step setting, not a system prompt.
