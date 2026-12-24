# Human-required tests for local V2

December 22, 2026 · Milestones 3.36–3.58 · **No human sign-off recorded**

Use this checklist for judgments that automated checks cannot establish. See [deployment checks and engineering prerequisites](../deploy/local/DeploymentRecheck.md) for missing services, certificate trust, native qualification and automated reruns. A blocked test stays unchecked. Do not use a browser warning override or the suspended acceptance tenants.

## Before a session

Engineering provides a trusted test origin, fresh synthetic accounts for the listed roles, and the scenario data. For audio, use isolated lab stations and consented testers with synthetic phrases and dummy digits. Keep provider routes disabled. Record the build, browser, assistive technology or headset, tester role and UTC time. Stop immediately on unintended disclosure and report only the scenario ID and affected audience.

## Workspace review

These checks await trusted browser access and test accounts. Run each on the listed workspace once its feature is available.

- [ ] **H1 · Keyboard and screen reader · 3.51** — An assistive technology user visits System, Admin, Agent, Supervisor, Reporting and Quality. Sign in, locate the main action, trigger a validation error, recover and sign out without a mouse. Repeat at 390 CSS pixels and at 200% zoom. Pass when the user can describe their role, focus, error and next action without coaching, with no trapped focus, clipped controls or stale account announcements.
- [ ] **H2 · Time and queue decisions · 3.36–3.38, 3.44** — An Admin previews a booking near a daylight-saving transition and a closed-hours alert. An Agent explains a changed position and an unavailable estimate. A Reporting user identifies which local day includes the booking. Pass when each person interprets the time, uncertainty and preview status correctly without implying delivery. Use a fixture for any unavailable control and record that scope.
- [ ] **H3 · Conversation and access clarity · 3.45, 3.50, 3.52, 3.54** — Give an Agent two similar contacts, a restricted note and an opted-out SMS thread. Have a tenant Admin explain workspace removal and a System operator explain tenant suspension. Pass when the Agent selects the intended recipient and recognizes the restriction and both administrators can predict the affected users before acting. Use synthetic accounts only.

## After the relevant integrations are available

These observations complement automated checks for recording exclusion, audience isolation, eligibility and duplicate delivery. A listening test alone cannot prove those properties.

- [ ] **H4 · Recording, Hold and Secure Pause · 3.39–3.40, 3.56** — A caller and Agent speak distinct phrases before and after pause, Hold, transfer and resume. An authorized reviewer listens to the recording. Pass when the consent cue and resumed speech are intelligible, the Agent understands the capture state, and the reviewer hears neither protected speech, dummy digits nor the previous station during excluded intervals. Retain automated signal analysis as separate evidence.
- [ ] **H5 · Voicemail and supervision · 3.41–3.42** — Use a caller, Agent and Supervisor on isolated headsets. Check the return-call greeting and repeat a unique phrase in each intervention mode. Pass when return audio is clear and two-way, monitoring is inaudible to participants, only the Agent hears coaching, and both parties hear barge-in. Confirm normal audio after exit.
- [ ] **H6 · Quality review · 3.43** — A reviewer and an Agent independently explain a synthetic score, submit an appeal and find the resolution. Pass when each identifies the reason, next owner and final outcome without coaching or confusing cases.
- [ ] **H7 · Channel and workflow clarity · 3.46–3.49, 3.53, 3.55, 3.57** — In provisioned local simulations, present a delayed email reply, WhatsApp opt-out, duplicate webhook, connector failure, reported field edit and overdue reminder. Ask the responsible Agent or Admin to explain recipient, delivery state, safe retry and next action. Pass when the person can recover without an unintended resend or missed reminder. Test only workflows with a user-facing control.
- [ ] **H8 · End-of-call survey · 3.58** — A synthetic caller completes a transfer and listens to the final survey. Repeat with an excluded call. Pass when the eligible caller understands the prompt, timing and exit instructions, hears it once, and hears no survey on the excluded call.

## Record each observation

Copy one row per role and scenario. Use **Passed**, **Failed** or **Blocked**. Identify fixture versus deployed service. A fixture pass leaves installed acceptance open. Keep recordings, identifiers, tokens and message content out of this file.

| ID | UTC and build | Role and setup | Environment | Result and observed behavior | Issue or evidence link | Reviewer |
| --- | --- | --- | --- | --- | --- | --- |
| | | | | | | |
