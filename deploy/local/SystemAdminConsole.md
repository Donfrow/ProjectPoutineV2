# Local System Admin console

Open [System Admin](https://127.0.0.1:28444/) and use a System Admin account. The system service serves its own HTML and scripts. A deployment restarts in-memory sessions. Tenant accounts and system accounts are separate.

## Typical setup

1. Select **Tenants** and search by name or login slug. Select a name to edit it. **Create tenant** provisions a new tenant and first administrator. The login slug is permanent.
2. Review the Quality feature, channels and limits. Save before leaving the form. Reopen a tenant to refresh after a conflict. The directory covers all tenants, while dashboard shortcuts show the first 100.
3. Expand **Telephony** in the sidebar. **Overview** shows the configuration inventory. Choose a tenant to pin it across sections in this browser tab. **Clear pin** restores the read-only all-tenant inventory. Selecting a tenant in **Tenants** also pins it. Signing out clears the selection.
   - Create a VoIP provider for the carrier endpoint, then a SIP domain for the tenant's phone addresses. A SIP trunk connects the two. Use credential references such as `secret:lab-trunk` only. External connections and credential resolution are disabled.
   - Select **Phone numbers (DIDs)** and choose the inbound trunk. Provisioning binds a public number to the tenant without an extension. The isolated verifier checks the tenant ID and called number, then hangs up. Live tenant destination resolution is separate. Legacy extension overrides require review before modification.
   - Use **Dial plans** and **Extensions** for internal phones. **Caller ID** uses a DID belonging to the selected trunk.
4. Enter one allowed pattern per line. For example, `1XXX` permits four digits starting with 1. Use **Check without calling** to test a destination against a saved plan. The check uses the complete number.
5. With the [optional development verifier](verification/README.md) online, select **Test configuration** to queue an isolated FreeSWITCH reload and readback. The local worker checks the queue every 30 seconds. A test uses loopback gateway stubs in a temporary FreeSWITCH process inside the network-isolated engine. A result applies only to the displayed configuration digest. A later edit requires another verification. **Verified** does not mean that traffic or provider accounts have changed on the installed switch.
6. For SMS, choose **Messaging** and select a tenant, then create an SMS provider before adding a number.
7. Under **Admin users**, an owner can create an administrator with a permanent username, first name, last name, unique email, role and temporary password. Use **Edit profile** to supply missing details for existing accounts or update names and email. Profile edits keep current sessions. Access changes revoke the affected administrator's sessions. Full administrators manage all pages. Tenant administrators manage tenants. Telephony administrators manage voice and messaging records. Read-only operators can view configuration and operations.

## Service health

Open **Tenants → select a tenant → Service health → View services**. Select a service to see its scope, readiness, Pod UID, process ID, boot ID, start time and last report. Expand **Application history** for recent transitions. **Needs attention** includes degraded, stale and unavailable services. Check **Unknown** separately for missing observations. A shared process can be healthy while a tenant is suspended or a route is unavailable.

Full administrators and read-only auditors can inspect the panel. Only full administrators can select **Review restart** or **Review termination** for an eligible instance. Confirm the reason, exact process and impact on all tenants. **Cancel request** is available to the requesting owner until the final shutdown decision. Termination ends the selected process. Kubernetes can start another process immediately. Restart waits for a ready replacement. If the outcome is unknown, reconcile the request ID in history before taking further action. See [monitoring, safeguards and rollback](ServiceHealth.md) for supported services and rollout steps.

## NANP dial plans

Go to **Telephony → Configuration → Dial plans**. Select a preset and choose **Load preset** to populate a draft. Review the example number and select **Preview FreeSWITCH rules** after edits. Save to persist the draft. Assign the plan to an extension when appropriate. Loading a preset never assigns it automatically.

The all-formats preset accepts `NXXNXXXXXX`, `1NXXNXXXXXX` and `+1NXXNXXXXXX`. Each format is also available individually. Toll-free only uses 800, 833, 844, 855, 866, 877 and 888. Selected area codes accepts up to 33 comma-separated codes and produces three rules per code. Each rule matches the full destination as entered. There is no prefix stripping or automatic conversion between formats.

Use X for 0–9, N for 2–9, Z for 1–9 and a digit class like `[2-57]` for 2 through 5 or 7. A leading plus is literal. Up to 100 unique rules are allowed, each with up to 32 matching positions including the plus and 96 source characters. The editor compiles this restricted syntax into anchored FreeSWITCH destination expressions. Raw regular expressions, routing actions and arbitrary XML are excluded.

The [NANPA numbering format](https://nanpa.com/about) checks structure only. It does not establish assignment, reachability, geography or price. The [Somos toll-free list](https://support.somos.com/hc/en-us/articles/4678562402452-Somos-What-are-Closed-Toll-Free-NPA-NXX-Codes) also has closed exchanges. Short service codes and emergency routing are outside these presets. Switch verification uses a temporary instance without placing calls.

## Tenant URLs

Select the tenant in **Tenants** to find the actual links. For the illustrative slug `acme` the sign-in portal is `https://acme.portal.localhost:28445/`. Replace `portal` with `admin`, `agent`, `supervisor`, `reporting` or `quality` for a specific workspace. Each host uses a separate session. A valid account for the matching tenant and role is required. The tenant portal accepts any authorized role and opens that workspace. There is no cross-host single sign-on.

The additional loopback listener verifies the existing tenant service against the lab CA. Its browser-facing self-signed certificate is in `bin/projectpoutine-v2/portal/tls.crt`. The private key stays in the same access-restricted directory. Windows trust settings are unchanged. A browser may display a certificate warning. The original shared sign-in at [localhost](https://localhost:28443/) remains available. Chat invitations use the shared visitor origin. The additional listener only forwards reviewed staff routes and is independent of the installed tenant deployment.

## Operations and limits

- **Active calls** shows routed voice interactions. It is not an inventory of every SIP leg. **Event stream** polls routing history. **Failed messages** shows quarantine metadata only. These are read-only views, each limited to 200 rows.
- **Audit log** lists console configuration actions by operator, time and target. It does not preserve a full snapshot for rollback. Legacy bearer automation remains separate.
- Suspension uses the existing lifecycle checks for active work. Clear sessions in batches before reactivation. Archive and restore preserve records and reserve the slug. Permanent tenant purge is outside this console.
- Voice and SMS settings gate their respective resource edits. The nine telephony and messaging limits gate creation under the tenant lock. Lowering a limit does not remove records. The other 83 catalogue limits, Quality and other channel selections are desired configuration. The installed tenant service and callback workers do not enforce those values.
- No live carrier registration, callback route publication, installed switch reload or tenant-service replacement is performed. Live voice commissioning and enforcement in the consuming services remain separate integration work.

## Local operation

The [Docker web gateway](README.md#docker-web-access) serves all four web ports on IPv4 loopback and supervises the tenant portal. The optional Docker verifier polls the queue separately. Without a recent heartbeat the console hides **Test configuration** and refuses new verification requests. Tenant editing and live routing are independent of verification.

For an upgraded lab, apply the additive files under `internal/identity` in the order `system_accounts.sql`, `console.sql`, `consoletenants.sql`, `consoletelecom.sql`, `consoleswitch.sql` as the schema owner. Use a system-only platform image rollout. Do not use the base installer against a commissioned callback database. The portal is built separately from `./cmd/tenantportal`. The initial `--init` operation refuses to overwrite existing keys. Check certificate expiry before renewal and keep access to the private key restricted.

## Verification

Run `go test ./cmd/platform ./cmd/tenantportal ./internal/identity` for route boundaries, dial patterns, references, limit validation and portal session tests. Run `node deploy/local/verification/profile.cjs validation` for isolated readback. Browser coverage in `Test-Platform.ps1` uses disposable test credentials and detects the Docker gateway. Keep it separate from live lab use.
