# Build Specification — Appendix B: Tenant limits catalogue

Extends spec §12.5. Every tenant-facing size or capacity limit is a registered entry (area, purpose, unit, default, minimum, safe ceiling, meaning of zero) editable **only by the platform operator**; the **owning backend enforces it**; tenant administrators cannot raise their own entitlements (the read API is for display only: "N of M"). Starting values below. **LIM-1** Lowering a limit never deletes or shortens existing data; it blocks new items (or requires the item to be reduced before it can be saved again). **LIM-2** An unreadable limit **refuses** the guarded action (unknown is never unlimited). **LIM-3** Another service's limits are read through authenticated RPCs (service token for the tenant), never its tables. **LIM-4** Counting and inserting that must not race (contacts, layouts, scorecards, sample batches) run under a per-owner or per-tenant advisory lock. **LIM-5** The catalogue generates the operator form, the browser fallback defaults and a catalogue document; a unit test fails when a limit is used but not registered. **LIM-6** Transports, consumers and UI hints must be consistent with the same number (for example a gateway body fuse derived from the maximum file size, not a separate constant).

"Zero" has a per-limit meaning given in the *Meaning* column (for count limits: nothing new may be created; for retention/history: nothing stored or found).


**Telephony**

| Key | Limit | Unit | Default | Min | Ceiling | Meaning |
|---|---|---|---:|---:|---:|---|
| `capacity.station` | Agent stations | count | 10000 | 0 | 100000 | One logical station per active agent. Zero prevents new activations. The limit cannot drop below current usage. A larger existing directory up to the ceiling retains exactly its occupied seats during upgrade. Operator SIP extensions are counted separately. |

**Custom API**

| Key | Limit | Unit | Default | Min | Ceiling | Meaning |
|---|---|---|---:|---:|---:|---|
| `custom_api.connections` | Custom API connections | count | 10 | 0 | 1000 | Active custom HTTP/JSON messaging connections. Zero prevents new activation. |
| `custom_api.definition_bytes` | Connection definition bytes | bytes | 65536 | 1024 | 262144 | UTF-8 bytes of one declarative connection, mappings and request template. |
| `custom_api.credential_bytes` | Credential bytes | bytes | 8192 | 256 | 65536 | Combined outbound and webhook secret bytes per connection. |
| `custom_api.webhook_bytes` | Webhook payload bytes | bytes | 1048576 | 1024 | 16777216 | Largest authenticated incoming JSON delivery. |
| `custom_api.identifier_bytes` | Provider identifier bytes | bytes | 512 | 32 | 4096 | Bytes per account, message, conversation or customer identifier. |
| `custom_api.text_characters` | Text message characters | characters | 4096 | 1 | 16384 | Unicode characters per normalized incoming or outgoing message. |
| `custom_api.history_page` | Messages per history page | count | 200 | 1 | 2000 | Messages returned per conversation page, also bounded by the workspace allowance. |
| `custom_api.history_loaded` | Messages loaded in the workspace | count | 1000 | 1 | 10000 | Maximum messages buffered by one conversation view. |
| `custom_api.stored_records` | Stored conversation records | count | 1000000 | 0 | 50000000 | Custom conversation, message and receipt rows. Zero permits only deduplication and updates. |
| `custom_api.retention_days` | Conversation retention | days | 90 | 1 | 3650 | Days to retain custom messages and receipts; inactive orphan conversations expire too. |
| `custom_api.request_bytes` | API request bytes | bytes | 1048576 | 1024 | 16777216 | Largest rendered outgoing JSON body and URL, each checked before sending. |
| `custom_api.response_bytes` | API response bytes | bytes | 65536 | 1024 | 1048576 | Largest outgoing provider response decoded for acceptance and message ID. |
| `custom_api.mapping_depth` | Mapping depth | count | 16 | 1 | 64 | Maximum JSON Pointer segments and outgoing JSON template nesting. |

**WhatsApp**

| Key | Limit | Unit | Default | Min | Ceiling | Meaning |
|---|---|---|---:|---:|---:|---|
| `whatsapp.connections` | WhatsApp connections | count | 10 | 0 | 1000 | Active tenant-owned Meta Cloud API phone connections. Zero prevents activation or creation. |
| `whatsapp.credential_bytes` | Credential bytes | bytes | 8192 | 256 | 65536 | Combined UTF-8 bytes of one connection's access token and app secret. |
| `whatsapp.webhook_bytes` | Webhook payload bytes | bytes | 1048576 | 1024 | 16777216 | Largest signed webhook delivery accepted for this tenant. |
| `whatsapp.identifier_bytes` | Provider identifier bytes | bytes | 512 | 32 | 4096 | Largest provider message, sender or account identifier stored by the WhatsApp adapter. |
| `whatsapp.text_characters` | Text message characters | characters | 4096 | 1 | 4096 | Text characters per message; 4096 is the WhatsApp text protocol ceiling. |
| `whatsapp.history_page` | Messages per history page | count | 200 | 1 | 2000 | Messages returned in one page of an agent's conversation history. |
| `whatsapp.history_loaded` | Messages loaded in the workspace | count | 1000 | 1 | 10000 | Maximum messages buffered by one agent conversation view. Also bounds each history response. |
| `whatsapp.stored_records` | Stored conversation records | count | 1000000 | 0 | 50000000 | Conversation, message and receipt rows retained for this tenant. Zero prevents new records; duplicates still reconcile. |
| `whatsapp.retention_days` | Conversation retention | days | 90 | 1 | 3650 | Days to retain messages and delivery receipts; orphaned inactive conversations are removed too. |

**Workflow variables**

| Key | Limit | Unit | Default | Min | Ceiling | Meaning |
|---|---|---|---:|---:|---:|---|
| `variables.reported` | Reported variables | count | 100 | 0 | 2147483647 | Author-created variables that may be kept for reporting. System variables do not count. |

**Data Tables**

| Key | Limit | Unit | Default | Min | Ceiling | Meaning |
|---|---|---|---:|---:|---:|---|
| `data_tables.tables` | Tables | count | 20 | 0 | 2147483647 | Total tables in this tenant. |
| `data_tables.rows` | Rows per table | count | 10000 | 0 | 2147483647 | Rows in one table. Lowering this does not remove rows. |
| `data_tables.columns` | Columns per table | count | 30 | 0 | 2147483647 | Columns in one table. Lowering this does not remove columns. |

**Agent stickiness**

| Key | Limit | Unit | Default | Min | Ceiling | Meaning |
|---|---|---|---:|---:|---:|---|
| `stickiness.history_days` | Customer history kept | days | 90 | 0 | 365 | Days Task Router remembers which agent last handled a customer, per channel, for the Enqueue step option to prefer the last agent. Older entries are ignored and removed; lowering this shortens the memory at once. Zero keeps nothing (the option never finds an agent). |

**Chat widgets**

| Key | Limit | Unit | Default | Min | Ceiling | Meaning |
|---|---|---|---:|---:|---:|---|
| `chat.prechat_fields` | Questions before the chat | count | 8 | 0 | 20 | Questions one chat widget may ask a visitor before the chat starts. The answers can make up the visitor id used to remember which agent last handled them. Lowering this does not remove saved questions; the widget must be reduced before it can be saved again. |
| `chat.prechat_label_characters` | Question label | characters | 60 | 1 | 200 | Characters in the label of one question asked before a chat. |
| `chat.prechat_answer_characters` | Visitor answer | characters | 200 | 1 | 500 | Characters in one visitor answer to a question before a chat. A longer answer is not accepted, so the visitor id cannot be built from it. |

**Agent buttons**

| Key | Limit | Unit | Default | Min | Ceiling | Meaning |
|---|---|---|---:|---:|---:|---|
| `agent_buttons.buttons` | Custom buttons | count | 50 | 0 | 1000 | Custom Agent Buttons in this tenant. Lowering this does not remove buttons; new ones are refused until the count is below the limit. |
| `agent_buttons.banners` | Notification banners | count | 20 | 0 | 200 | Named notification banners in this tenant. Lowering this does not remove banners. |
| `agent_buttons.connectors` | Connectors | count | 20 | 0 | 200 | Saved connectors (a call to another system, or a page to open) a button can trigger. Lowering this does not remove connectors. |
| `agent_buttons.name_characters` | Button, banner and connector name | characters | 60 | 1 | 60 | Unicode characters in the name of a button, banner or connector. Lowering this does not shorten saved names; a longer name must be shortened before it can be saved again. |
| `agent_buttons.banner_message_characters` | Banner message | characters | 200 | 1 | 500 | Unicode characters in one notification banner message, as written on a button or by a Widget Notification step after its variables are filled in. A longer message is cut at this length, never refused mid-interaction. |
| `agent_buttons.banner_hours` | Banner message lifetime | hours | 8 | 1 | 168 | Hours a banner message stays on an agent's screen when nothing clears it (it is also cleared when the interaction that wrote it ends). Lowering this shortens messages already showing. |

**Contacts**

| Key | Limit | Unit | Default | Min | Ceiling | Meaning |
|---|---|---|---:|---:|---:|---|
| `contacts.per_person` | Personal contacts per person | count | 200 | 0 | 5000 | Contacts one person may keep in their own contact book. Lowering this does not remove contacts; new ones are refused until the person is below the limit. Zero means nobody may add personal contacts. |
| `contacts.shared` | Shared contacts | count | 500 | 0 | 20000 | Contacts in the company's shared address book that every agent can dial. Lowering this does not remove contacts; new ones are refused until the book is below the limit. |
| `contacts.name_characters` | Contact name and company | characters | 80 | 1 | 200 | Unicode characters in a contact's name and in its company. Lowering this does not shorten saved text; a longer name or company must be shortened before that contact can be saved again. |
| `contacts.note_characters` | Contact note | characters | 300 | 0 | 2000 | Unicode characters in a contact's note. Lowering this does not shorten saved notes; a longer note must be shortened before that contact can be saved again. Zero means contacts have no note. |
| `contacts.directories` | Contact directories | count | 25 | 0 | 500 | Named contact directories in this tenant (administrators and supervisors create them; a layout gives them to agents). The company-wide directory does not count. Lowering this does not remove directories; new ones are refused until the count is below the limit. |

**Call monitoring**

| Key | Limit | Unit | Default | Min | Ceiling | Meaning |
|---|---|---|---:|---:|---:|---|
| `monitoring.per_call` | Supervisors on one call or interaction | count | 5 | 0 | 20 | Supervisors who may be listening to, coaching, barging into or (for a chat, text or message) reading the SAME live call or interaction at once. Lowering this does not end sessions that are already open; new ones are refused until the call is below the limit. Zero means nobody may listen in on calls. |
| `monitoring.per_tenant` | Supervisors monitoring at once | count | 50 | 0 | 500 | Supervisors in this company who may be monitoring calls or chats, texts and messages at the same moment, across all of them. Lowering this does not end sessions that are already open; new ones are refused until the count is below the limit. Zero means nobody may listen in on calls. |

**Contacts**

| Key | Limit | Unit | Default | Min | Ceiling | Meaning |
|---|---|---|---:|---:|---:|---|
| `contacts.per_directory` | Contacts per directory | count | 500 | 0 | 20000 | Contacts in ONE contact directory. Lowering this does not remove contacts; new ones are refused until the directory is below the limit. Zero means directories cannot hold contacts. |
| `contacts.layout_directories` | Directories per layout | count | 5 | 0 | 20 | Contact directories one layout may give to its agents (in addition to the company-wide directory, which a layout can instead hide). Lowering this does not change saved layouts; one over the limit must be reduced before it can be saved again. |

**Layouts · library and sharing**

| Key | Limit | Unit | Default | Min | Ceiling | Meaning |
|---|---|---|---:|---:|---:|---|
| `layouts.templates` | Layout templates | count | 50 | 0 | 2147483647 | Templates across both Agent and Supervisor Workspaces. Personal layouts and assigned copies do not count. |
| `layouts.templates_per_creator` | Templates per creator | count | 100 | 0 | 10000 | Templates one creator may keep across both workspaces, within the tenant total. |
| `layouts.assignment_users` | People per assignment | count | 500 | 1 | 5000 | People one give, remove or reset-to-company-default operation may name. |
| `layouts.active_shares` | Live share links per person | count | 20 | 0 | 2000 | Unexpired, unrevoked links per person and workspace. |
| `layouts.share_days` | Share link lifetime | days | 30 | 1 | 365 | Longest lifetime a new link may have. Existing links keep their expiry. |
| `layouts.usage_users` | People in usage report | count | 2000 | 1 | 2000 | Maximum people whose effective layout is resolved in one usage report. The report marks a truncated result. The ceiling bounds permission-resolution work. |

**Layouts · files and text**

| Key | Limit | Unit | Default | Min | Ceiling | Meaning |
|---|---|---|---:|---:|---:|---|
| `layouts.file_bytes` | Layout file size | bytes | 262144 | 4096 | 2097152 | Maximum UTF-8 size of an imported or exported layout file. The default accommodates full layouts with pages and bars. |
| `layouts.json_tokens` | Layout processing budget | tokens | 50000 | 1000 | 200000 | JSON tokens in one incoming file or saved layout. Bounds collection complexity before a file is decoded into layout items. |
| `layouts.input_objects` | Layout input records | count | 2048 | 32 | 16384 | JSON objects in one incoming file or saved layout, including sections, pages, links and cells. Bounds decoded memory before allocating layout records. |
| `layouts.import_notes` | Import change notes | count | 100 | 1 | 1000 | Maximum returned cleanup notes, including a summary when further changes are omitted. |
| `layouts.name_characters` | Layout name | characters | 60 | 1 | 200 | Unicode characters in a template, file or share name. |
| `layouts.page_name_characters` | Page name | characters | 30 | 4 | 200 | Unicode characters in a custom page name. The minimum leaves room for unique generated names across supported pages. |
| `layouts.bar_title_characters` | Link bar heading | characters | 30 | 1 | 200 | Unicode characters in a link bar heading. |
| `layouts.note_characters` | Unavailable-section note | characters | 60 | 1 | 2000 | Unicode characters in a section's explanatory note. |

**Layouts · arrangement**

| Key | Limit | Unit | Default | Min | Ceiling | Meaning |
|---|---|---|---:|---:|---:|---|
| `layouts.pages` | Custom pages | count | 8 | 0 | 64 | Custom pages in one layout, in addition to Home. |
| `layouts.items` | Sections per screen | count | 32 | 2 | 256 | Sections on one screen or in one bar area. |
| `layouts.rows` | Section height | rows | 60 | 18 | 600 | Grid rows in one section. The maximum starting row is four times this value. |
| `layouts.link_bars` | Link bars per layout | count | 8 | 0 | 128 | Link bars across Home, custom pages and all bars. |
| `layouts.links` | Links per link bar | count | 12 | 1 | 256 | Links in one horizontal or vertical bar. A custom shape must also fit the format's grid. |
| `layouts.menu_links` | Items per menu | count | 24 | 1 | 256 | Explicit items in one Menu of screens section. |
| `layouts.pinned_rows` | Additional bar height | rows | 8 | 1 | 60 | Grid rows available in the additional bar. |
| `layouts.header_rows` | Top bar height | rows | 2 | 1 | 60 | Grid rows available in the top bar. |
| `layouts.sidebar_rows` | Side menu height | rows | 60 | 19 | 600 | Grid rows available in the side menu. |

**Quality Management**

| Key | Limit | Unit | Default | Min | Ceiling | Meaning |
|---|---|---|---:|---:|---:|---|
| `quality.scorecards` | Scorecards | count | 50 | 0 | 1000 | Scorecards in this tenant, active and retired. Lowering this does not remove scorecards; new ones are refused until the count is below the limit. |
| `quality.sections_per_scorecard` | Sections per scorecard | count | 20 | 1 | 100 | Sections in ONE scorecard version. Lowering this does not change saved scorecards; a saved scorecard with more must be trimmed before it can be saved again. |
| `quality.questions_per_scorecard` | Questions per scorecard | count | 100 | 1 | 500 | Questions across all sections of ONE scorecard version. Lowering this does not change saved scorecards; a saved scorecard with more must be trimmed before it can be saved again. |
| `quality.options_per_question` | Choices per question | count | 10 | 2 | 50 | Answer choices in one multiple-choice question. The minimum of two is a scoring requirement. |
| `quality.name_characters` | Scorecard, section and choice names | characters | 80 | 1 | 200 | Unicode characters in a scorecard name, a section title or a choice label. Lowering this does not shorten saved names; a longer name must be shortened before that scorecard can be saved again. |
| `quality.text_characters` | Question text and guidance | characters | 300 | 1 | 2000 | Unicode characters in a question and in its guidance, and in a scorecard description. Lowering this does not shorten saved text; longer text must be shortened before that scorecard can be saved again. |
| `quality.annotations_per_evaluation` | Notes on one evaluation | count | 200 | 1 | 2000 | Notes (good, bad or neutral marks on a message or a moment of a recording) on ONE evaluation. Lowering this does not remove saved notes; an evaluation with more must be trimmed before it can be saved again. |
| `quality.note_characters` | Evaluation notes and answer comments | characters | 1000 | 1 | 10000 | Unicode characters in one note on an evaluation and in one comment on an answer. Lowering this does not shorten saved text; longer text must be shortened before that evaluation can be saved again. |
| `quality.open_evaluations_per_evaluator` | Unfinished evaluations per evaluator | count | 50 | 1 | 1000 | Draft evaluations one person may have open at a time. Lowering this does not remove drafts; starting another is refused until they have fewer than the limit. |
| `quality.report_evaluations` | Evaluations in one report | count | 20000 | 100 | 200000 | Submitted evaluations one report or export may read. A report over a wider period than this is refused with a message asking for a shorter one; nothing is removed or cut off silently. Raising it makes big reports slower and heavier. |
| `quality.open_assignments_per_evaluator` | Unstarted assignments per evaluator | count | 200 | 1 | 5000 | Interactions waiting to be scored that one person may be assigned at a time (not counting ones they have started). Lowering this does not remove assignments; handing out more is refused until they have fewer than the limit. |
| `quality.assignments_per_sample` | Interactions in one sample | count | 100 | 1 | 1000 | Interactions one random sample may assign. A request for more is refused with a message asking for fewer; nothing is cut off silently. |
| `quality.sample_candidates` | Interactions looked at when drawing a sample | count | 2000 | 50 | 20000 | How many interactions of the chosen period and queue are looked at to find ones nobody has scored yet. A sample over a wider period than this is drawn from the most recent ones that fit, and the answer says so. Raising it makes sampling slower. |
| `quality.disputes_per_evaluation` | Disputes per evaluation | count | 1 | 1 | 20 | How many times an agent may dispute one evaluation over its life (a dispute that was withdrawn or answered counts). A further dispute is refused with a message. Lowering this does not remove disputes already made. |
| `quality.open_followups_per_agent` | Open coaching follow-ups per agent | count | 20 | 1 | 500 | Coaching follow-ups that may be open for one agent at a time. Lowering this does not remove follow-ups; creating another is refused until some are finished or cancelled. |

## B.1 Fixed safety bounds (not tenant limits — each has a documented justification)

These are protocol, storage-model or abuse-safety dimensions where an editable control could not be honoured. Decide knowingly whether to register any of them.

| Bound | Value | Why fixed |
|---|---|---|
| Data Table text cell | 5,000 bytes | Exactly what text-to-speech can say, so every cell can be spoken |
| Data Table row | 16 KiB (including hidden and unchanged secure cells) | Row-document size |
| Data Table list cell / attributes cell | 500 items / 100 entries | Document size |
| Data Table CSV import | 8 MiB; estimated decoded ≤ 32 MiB; 4 imports per process, 2 per tenant, 60 s each | Memory safety |
| Data Table lookup | reads ≤ 2 rows | Enough to tell one from several |
| Data Access Rule | ≤ 1,000 values; ≤ 200 rules per tenant; ≤ 128 KiB per rule; ≤ 8 MiB catalogue | Evaluation cost |
| Reported variable text value | 200 characters (JSON/list system values 2 KiB) | Storage guard |
| Custom Information event backlog | 10,000 unpublished events per tenant | Back-pressure |
| Expression | 2,000 characters, 400 nodes, depth 40, JSON 64 KiB depth 20, 20,000 steps | Termination and cost |
| Digital formula samples and results (EXP-3/4, VKD-5) | 128 KiB trial, 128 scalar inputs, 128 formula references per graph, 4,096 bytes per text input, assignment or expanded template, signed 64-bit whole numbers | Count a read once per field and step, count its output separately. Keep graph inputs and run fingerprints scalar. |
| Formula intermediates | 64 KiB text, 10,000 items, 4,096-bit numerator and denominator, 120 characters of decimal input with exponent magnitude up to 1,024 | Bound allocation before expansion. Decimal division rounds to 20 places. |
| Web Request | body 10 MiB; answer 1 MiB (hard cap 10 MiB); a body variable 64 KiB; time 1–60 s; redirects ≤ 5; retries ≤ 2; ≤ 20 status exits; sockets ≤ 100 messages, ≤ 5 subprotocols; pool 32 overall / 8 per tenant | Egress safety |
| Test values saved with a step | ≤ 300 entries (keys 200 characters, values 16 KiB) | Document size |
| Dial plan | ≤ 100 patterns, pattern ≤ 32 characters; dialled digits ≤ 32 | Dial-string shape |
| Contact number | `^\+?[0-9]{1,32}$` | Dial-string shape |
| Login message text | 2,000 characters; history retention 7 days | Privacy |
| Callback defer free-text reason / note | 200 / 1,000 characters | Agent-typed customer context |
| Disposition id | `^[A-Za-z0-9][A-Za-z0-9._:-]{0,99}$` | No separator/marker collisions |
| Custom Information ids and keys | `^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$` | Same |
| TTS text / SSML | 5,000 UTF-8 bytes; identifiers 256 bytes; rate 0 or 0.25–2; pitch −20…20; ≤ 8 concurrent, 15 s | Provider limits |
| Media conversion | input 32 MiB; audio out 16 MiB; slots 2; 30 s / 5 s | Process safety |
| Chat widget | allowed origins exact; comfort messages and timeouts per widget | Behaviour |
| E-mail ingestion | pages of 50; raw message 10 MiB; text 1 MiB; header line 998 bytes | Memory/protocol |
| WhatsApp text | 4,096 characters | Provider protocol ceiling |
| Monitoring | 30 s join window; one monitored call per supervisor; 45 s orphan grace | Operational safeguards |
| Sessions | 12 h expiry; 5 wrong Admin confirmations; 100 expired rows pruned per create; 50,000 limiter keys | Security behaviour |
| Interaction Log | message 400 characters; 12 details × 200 (10 KiB for administrator-only detail); list window ≤ 32 days, ≤ 1,000 rows | Readability / cost |
| Layout transport | JSON-token and object ceilings from the layout catalogue; share secret 32 bytes | Allocation safety |
| Quality report directory batch | 256 ids | RPC transport batch |
| Reporting and workspace reads (HRP-3, ACD-26) | 4 KiB encoded query, 31 civil days of history, 200 report groups or search rows, 50 personal history rows, 100 live rows | Transport bounds. History lists return continuation cursors. Grouped and live views flag truncation. |
| Search conditions (HRP-3) | Up to 8 nested AND/OR groups in total, 4 group levels including the root, 12 conditions overall. Legacy lists allow 4 OR groups. Browser conditions fit 3,400 encoded bytes within the 4 KiB query including the cursor. People lookup returns up to 20 accounts. | Narrow ambiguous searches. The first 200 matches are returned after applying the entire filter. |
| Tenant variables (VKD-1/2/4) | 128 declarations, names up to 64 ASCII characters, 512 bytes of description, 4,096 bytes of text, whole numbers from −9,007,199,254,740,991 to 9,007,199,254,740,991 | Preserve exact browser round trips. Check up to 100 workflows with at most two current revisions apiece. |
| Staff login ID | 3–64 ASCII characters starting with a letter | Lowercase normalized, separate from email, unique for that tenant across both former and current IDs. |
| Phone/monitor leases | lease TTL 45 s (phone), 5–300 s (busy-elsewhere), renewed every 5 s | Liveness |
