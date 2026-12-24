/* Disposable station fixture, included by switch_channel.c after the native
 * callback guard. Lock order: channel state_mutex -> cb_lock -> station ledger.
 * Sofia commit takes only the last two, without calling FS/Sofia under either. */
#include "freeswitch-station-guard.c"

#include <fcntl.h>
#include <inttypes.h>
#include <openssl/crypto.h>
#include <openssl/hmac.h>
#include <sys/stat.h>
#include <unistd.h>

#define CB_STATION_PRIVATE "poutine_station_fixture"
#define CB_STATION_KEY_FILE "/voice-runtime/station-qa-key"
#define CB_STATION_BRIDGE_KEY_FILE "/voice-runtime/station-bridge-key"
#define CB_STATION_ADMISSION_KEY_FILE "/voice-runtime/station-recipient-admission-key"
#define CB_STATION_RECEIPT_SEED_FILE "/voice-runtime/station-recipient-receipt-signing-seed"
#define CB_STATION_PHYSICAL_END_KEY_FILE "/voice-runtime/station-physical-end-key"
#define CB_STATION_CONNECTED_KEY_FILE "/voice-runtime/station-connected-media-key"
#define CB_STATION_RUNTIME_FILE "/voice-runtime/station-qa-runtime"
#define CB_STATION_EVENT "poutine::station-answer-commit"
#define CB_STATION_ARGS 9
#define CB_STATION_WINDOW_ARGS 10
#define CB_STATION_PHYSICAL_JOIN_ARGS 11
#define CB_STATION_END_ARGS 12
#define CB_STATION_PHYSICAL_END_ARGS 14
#define CB_STATION_CONNECTED_END_ARGS 18
#define CB_STATION_CANCEL_ARGS 11
#define CB_STATION_BRIDGE_ARGS 14
#define CB_STATION_PHYSICAL_BRIDGE_ARGS 18
#define CB_STATION_CONNECTED_BRIDGE_ARGS 19
#define CB_STATION_CONNECTED_ARGS 15
#define CB_STATION_ADMISSION_ARGS 15
#define CB_STATION_ADMISSION_STATUS_ARGS 11
#define CB_STATION_COMMAND_SIZE 768
#define CB_STATION_RECEIPT_SIGNATURE_SIZE 64
#define CB_STATION_END_WINDOW (15 * CB_SECOND)
#define CB_STATION_PHYSICAL_RING_US (2 * CB_SECOND)
#define CB_STATION_PHYSICAL_RECEIPT_US 350000

typedef struct {
	char generation[STATION_UUID_SIZE];
	char attempt[STATION_UUID_SIZE];
	char digest[STATION_DIGEST_SIZE];
	char call_id[STATION_TOKEN_SIZE];
	char from_tag[STATION_TOKEN_SIZE];
	char branch[STATION_TOKEN_SIZE];
	uint32_t cseq;
	uint16_t source_port;
} cb_station_invite;

typedef struct {
	char generation[STATION_UUID_SIZE];
	char attempt[STATION_UUID_SIZE];
	char digest[STATION_DIGEST_SIZE];
	char channel[STATION_UUID_SIZE];
	char end_request[STATION_UUID_SIZE];
	int64_t end_requested_utc, end_cutoff_utc, end_cutoff_mono, end_commit_utc;
	int64_t ring_ready_utc, ring_ready_mono;
	ppv2_station_media_lease media;
	switch_size_t media_station_session, media_recipient_session;
	char media_id[STATION_UUID_SIZE];
	char media_digest[STATION_DIGEST_SIZE];
	bool media_retired;
	bool end_connected;
	bool hold;
	bool waiting;
	bool windowed;
	bool window_send_hold;
	bool window_bridge;
	bool window_bridge_hold;
	bool window_receipt;
	bool window_receipt_park;
	bool window_receipt_park_bridge;
} cb_station_control_entry;

typedef struct {
	ppv2_station_scope scope;
	const char *agent, *recipient, *request;
	int64_t cutoff;
} cb_station_cancel;

typedef struct cb_station_end cb_station_end;

static switch_channel_state_t poutine_channel_perform_hangup(switch_channel_t *channel,
	const char *file, const char *func, int line, switch_call_cause_t hangup_cause,
	int native_timer, const cb_station_cancel *cancel, const cb_station_end *physical_end, int64_t *native_commit);

static pthread_once_t cb_station_init_once = PTHREAD_ONCE_INIT;
static ppv2_station_guard *cb_station_ledger;
static unsigned char cb_station_signing_key[CB_DIGEST_SIZE];
static unsigned char cb_station_bridge_key[CB_DIGEST_SIZE];
static bool cb_station_bridge_enabled;
static unsigned char cb_station_admission_key[CB_DIGEST_SIZE];
static unsigned char cb_station_physical_end_key[CB_DIGEST_SIZE];
static bool cb_station_physical_end_enabled;
static unsigned char cb_station_connected_key[CB_DIGEST_SIZE];
static bool cb_station_connected_enabled;
static EVP_PKEY *cb_station_receipt_key;
static char cb_station_runtime[STATION_UUID_SIZE];
static cb_station_control_entry cb_station_controls[PPV2_STATION_MAX_PERMITS];
static size_t cb_station_control_count;

static void *cb_station_media_watchdog(void *unused);

static bool cb_station_start_media_watchdog(void)
{
	pthread_attr_t attributes;
	pthread_t thread;
	int result;
	if (pthread_attr_init(&attributes)) return false;
	result = pthread_attr_setdetachstate(&attributes, PTHREAD_CREATE_DETACHED);
	if (!result) result = pthread_create(&thread, &attributes, cb_station_media_watchdog, NULL);
	pthread_attr_destroy(&attributes);
	return result == 0;
}

static bool cb_station_read_file(const char *path, char *body, size_t expected)
{
	int fd;
	struct stat info;
	ssize_t n;
	size_t used = 0;
	bool valid = false;
	fd = open(path, O_RDONLY | O_CLOEXEC | O_NOFOLLOW | O_NONBLOCK);
	if (fd < 0) return false;
	if (fstat(fd, &info) || !S_ISREG(info.st_mode) || (info.st_mode & 077) ||
		(info.st_size != (off_t)expected && info.st_size != (off_t)(expected + 1))) goto done;
	if ((!strcmp(path, CB_STATION_BRIDGE_KEY_FILE) || !strcmp(path, CB_STATION_ADMISSION_KEY_FILE) ||
		!strcmp(path, CB_STATION_RECEIPT_SEED_FILE) || !strcmp(path, CB_STATION_PHYSICAL_END_KEY_FILE) ||
		!strcmp(path, CB_STATION_CONNECTED_KEY_FILE)) &&
		(info.st_uid != geteuid() || info.st_nlink != 1 || (info.st_mode & 07777) != 0400)) goto done;
	while (used < expected + 2) {
		n = read(fd, body + used, expected + 2 - used);
		if (n < 0 && errno == EINTR) continue;
		if (n < 0) goto done;
		if (!n) break;
		used += (size_t)n;
	}
	valid = used == expected || (used == expected + 1 && body[expected] == '\n');
	if (valid) body[expected] = '\0';
done:
	close(fd);
	return valid;
}

static void cb_station_initialize(void)
{
	const char *enable = getenv("POUTINE_STATION_FIXTURE");
	const char *key_path = getenv("POUTINE_STATION_KEY_FILE");
	const char *bridge_key_path = getenv("POUTINE_STATION_BRIDGE_KEY_FILE");
	const char *admission_key_path = getenv("POUTINE_STATION_RECIPIENT_ADMISSION_KEY_FILE");
	const char *receipt_seed_path = getenv("POUTINE_STATION_RECIPIENT_RECEIPT_SEED_FILE");
	const char *physical_end_key_path = getenv("POUTINE_STATION_PHYSICAL_END_KEY_FILE");
	const char *connected_key_path = getenv("POUTINE_STATION_CONNECTED_KEY_FILE");
	const char *runtime_path = getenv("POUTINE_STATION_RUNTIME_FILE");
	char key[STATION_DIGEST_SIZE + 1] = {0};
	char runtime[STATION_UUID_SIZE + 1] = {0};
	unsigned char seed[CB_DIGEST_SIZE] = {0};
	ppv2_station_guard *ledger = NULL;
	if (enable && !strcmp(enable, "1") && key_path && !strcmp(key_path, CB_STATION_KEY_FILE) &&
		runtime_path && !strcmp(runtime_path, CB_STATION_RUNTIME_FILE) &&
		cb_station_read_file(key_path, key, STATION_DIGEST_SIZE - 1) &&
		cb_station_read_file(runtime_path, runtime, STATION_UUID_SIZE - 1) && uuid_valid(runtime) &&
		cb_decode_digest(key, cb_station_signing_key)) {
		ledger = ppv2_station_guard_create(switch_core_get_uuid());
		if (ledger) {
			memcpy(cb_station_runtime, runtime, STATION_UUID_SIZE);
			pthread_mutex_lock(&cb_lock);
			cb_station_ledger = ledger;
			pthread_mutex_unlock(&cb_lock);
		}
	}
	OPENSSL_cleanse(key, sizeof(key));
	if (!ledger) OPENSSL_cleanse(cb_station_signing_key, sizeof(cb_station_signing_key));
	if (ledger && bridge_key_path && !strcmp(bridge_key_path, CB_STATION_BRIDGE_KEY_FILE) &&
		cb_station_read_file(bridge_key_path, key, STATION_DIGEST_SIZE - 1) &&
		cb_decode_digest(key, cb_station_bridge_key) &&
		CRYPTO_memcmp(cb_station_signing_key, cb_station_bridge_key, CB_DIGEST_SIZE)) cb_station_bridge_enabled = true;
	OPENSSL_cleanse(key, sizeof(key));
	if (!cb_station_bridge_enabled) OPENSSL_cleanse(cb_station_bridge_key, sizeof(cb_station_bridge_key));
	if (ledger && admission_key_path && !strcmp(admission_key_path, CB_STATION_ADMISSION_KEY_FILE) &&
		receipt_seed_path && !strcmp(receipt_seed_path, CB_STATION_RECEIPT_SEED_FILE) &&
		cb_station_read_file(admission_key_path, key, STATION_DIGEST_SIZE - 1) && cb_decode_digest(key, cb_station_admission_key) &&
		CRYPTO_memcmp(cb_station_signing_key, cb_station_admission_key, CB_DIGEST_SIZE) &&
		(!cb_station_bridge_enabled || CRYPTO_memcmp(cb_station_bridge_key, cb_station_admission_key, CB_DIGEST_SIZE)) &&
		cb_station_read_file(receipt_seed_path, key, STATION_DIGEST_SIZE - 1) && cb_decode_digest(key, seed) &&
		CRYPTO_memcmp(cb_station_signing_key, seed, CB_DIGEST_SIZE) &&
		CRYPTO_memcmp(cb_station_admission_key, seed, CB_DIGEST_SIZE) &&
		(!cb_station_bridge_enabled || CRYPTO_memcmp(cb_station_bridge_key, seed, CB_DIGEST_SIZE)))
		cb_station_receipt_key = EVP_PKEY_new_raw_private_key(EVP_PKEY_ED25519, NULL, seed, sizeof(seed));
	OPENSSL_cleanse(key, sizeof(key));
	if (cb_station_bridge_enabled && cb_station_receipt_key && physical_end_key_path &&
		!strcmp(physical_end_key_path, CB_STATION_PHYSICAL_END_KEY_FILE) &&
		cb_station_read_file(physical_end_key_path, key, STATION_DIGEST_SIZE - 1) &&
		strcmp(key, "0000000000000000000000000000000000000000000000000000000000000000") &&
		cb_decode_digest(key, cb_station_physical_end_key) &&
		CRYPTO_memcmp(cb_station_signing_key, cb_station_physical_end_key, CB_DIGEST_SIZE) &&
		CRYPTO_memcmp(cb_station_bridge_key, cb_station_physical_end_key, CB_DIGEST_SIZE) &&
		CRYPTO_memcmp(cb_station_admission_key, cb_station_physical_end_key, CB_DIGEST_SIZE) &&
		CRYPTO_memcmp(seed, cb_station_physical_end_key, CB_DIGEST_SIZE)) cb_station_physical_end_enabled = true;
	OPENSSL_cleanse(key, sizeof(key));
	if (cb_station_bridge_enabled && cb_station_receipt_key && connected_key_path &&
		!strcmp(connected_key_path, CB_STATION_CONNECTED_KEY_FILE) &&
		cb_station_read_file(connected_key_path, key, STATION_DIGEST_SIZE - 1) &&
		strcmp(key, "0000000000000000000000000000000000000000000000000000000000000000") &&
		cb_decode_digest(key, cb_station_connected_key) &&
		CRYPTO_memcmp(cb_station_signing_key, cb_station_connected_key, CB_DIGEST_SIZE) &&
		CRYPTO_memcmp(cb_station_bridge_key, cb_station_connected_key, CB_DIGEST_SIZE) &&
		CRYPTO_memcmp(cb_station_admission_key, cb_station_connected_key, CB_DIGEST_SIZE) &&
		(!cb_station_physical_end_enabled || CRYPTO_memcmp(cb_station_physical_end_key, cb_station_connected_key, CB_DIGEST_SIZE)) &&
		CRYPTO_memcmp(seed, cb_station_connected_key, CB_DIGEST_SIZE)) cb_station_connected_enabled = cb_station_start_media_watchdog();
	OPENSSL_cleanse(key, sizeof(key));
	OPENSSL_cleanse(seed, sizeof(seed));
	if (!cb_station_physical_end_enabled) OPENSSL_cleanse(cb_station_physical_end_key, sizeof(cb_station_physical_end_key));
	if (!cb_station_connected_enabled) OPENSSL_cleanse(cb_station_connected_key, sizeof(cb_station_connected_key));
	if (!cb_station_receipt_key) OPENSSL_cleanse(cb_station_admission_key, sizeof(cb_station_admission_key));
}

static cb_station_invite *cb_station_private(switch_channel_t *channel)
{
	return switch_channel_get_private(channel, CB_STATION_PRIVATE);
}

static int cb_station_is_protected(switch_channel_t *channel)
{
	return cb_station_private(channel) != NULL;
}

static ppv2_station_scope cb_station_scope(const cb_station_invite *invite)
{
	ppv2_station_scope scope = {switch_core_get_uuid(), invite->generation, invite->attempt, invite->digest};
	return scope;
}

static ppv2_station_transaction cb_station_transaction(switch_core_session_t *session, const cb_station_invite *invite)
{
	ppv2_station_transaction transaction = {switch_core_session_get_uuid(session), invite->call_id, invite->branch,
		invite->cseq, invite->source_port};
	return transaction;
}

static cb_station_control_entry *cb_station_find_control(const ppv2_station_scope *scope)
{
	size_t i;
	for (i = 0; i < cb_station_control_count; i++) {
		cb_station_control_entry *entry = &cb_station_controls[i];
		if (!strcmp(scope->attempt, entry->attempt) && !strcmp(scope->generation, entry->generation) &&
			!strcmp(scope->digest, entry->digest)) return entry;
	}
	return NULL;
}

/* Called only from the existing native terminal hook under cb_lock. */
static void cb_station_native_terminal(const char *uuid)
{
	if (cb_station_ledger && uuid) ppv2_station_terminal_by_channel(cb_station_ledger, uuid);
}

/* Only the originate timer's winning first Hangup calls this. The channel
 * state lock and cb_lock are held; cb_revoke_channel_with_timer fences the
 * permit before dropping cb_lock. */
static void cb_station_native_timeout(const char *uuid)
{
	cb_permit_t *permit = cb_find(uuid, 1);
	int64_t utc, mono;
	if (!permit || permit->station_join != CB_STATION_JOIN_BRIDGE || permit->revoked || !permit->bound ||
		!permit->sent || !permit->recipient_admitted || permit->recipient_answer_seen || permit->bridge_requested ||
		permit->bridge_scheduled || permit->bridge_entered || permit->bridge_committed || permit->station_bridge_indicated)
		return;
	utc = cb_time(CLOCK_REALTIME);
	mono = cb_time(CLOCK_MONOTONIC);
	if (utc > 0 && utc >= permit->recipient_utc && utc < permit->utc_cutoff &&
		mono >= permit->armed_mono && mono < permit->mono_cutoff)
		permit->no_answer_timer_utc = utc;
}

/* Called under cb_lock after an exact signed station revoke or retirement. */
static void cb_station_revoke_recipient(const cb_station_control_entry *entry)
{
	cb_permit_t *permit = cb_find(entry->attempt, 0);
	if (permit && permit->station_join && !strcmp(permit->agent, entry->channel)) permit->revoked = 1;
}

SWITCH_DECLARE(int) switch_poutine_station_stage(switch_core_session_t *session, const char *generation,
	const char *attempt, const char *raw_capability, const char *sip_call_id, const char *from_tag,
	const char *branch, uint32_t cseq, uint16_t source_port)
{
	static const char sip_token[] = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-.!%*_+`'~";
	static const char hex[] = "0123456789abcdef";
	unsigned char value[CB_DIGEST_SIZE];
	unsigned int length;
	ppv2_station_transaction transaction;
	switch_channel_t *channel;
	cb_station_invite *invite;
	size_t i, tag_length;
	if (pthread_once(&cb_station_init_once, cb_station_initialize) || !cb_station_ledger ||
		!session || !uuid_valid(generation) || !uuid_valid(attempt) || !raw_capability ||
		strnlen(raw_capability, STATION_DIGEST_SIZE) != STATION_DIGEST_SIZE - 1 ||
		strspn(raw_capability, hex) != STATION_DIGEST_SIZE - 1 || !from_tag) return 0;
	channel = switch_core_session_get_channel(session);
	tag_length = strnlen(from_tag, STATION_TOKEN_SIZE);
	if (!tag_length || tag_length == STATION_TOKEN_SIZE || strspn(from_tag, sip_token) != tag_length ||
		cb_station_private(channel) || switch_channel_direction(channel) != SWITCH_CALL_DIRECTION_INBOUND) return 0;
	transaction = (ppv2_station_transaction){switch_core_session_get_uuid(session), sip_call_id, branch, cseq, source_port};
	if (!transaction_valid(&transaction) ||
		!EVP_Digest(raw_capability, STATION_DIGEST_SIZE - 1, value, &length, EVP_sha256(), NULL) ||
		length != CB_DIGEST_SIZE) return 0;
	invite = switch_core_session_alloc(session, sizeof(*invite));
	if (!invite) return 0;
	memcpy(invite->generation, generation, STATION_UUID_SIZE);
	memcpy(invite->attempt, attempt, STATION_UUID_SIZE);
	memcpy(invite->call_id, sip_call_id, strlen(sip_call_id) + 1);
	memcpy(invite->from_tag, from_tag, tag_length + 1);
	memcpy(invite->branch, branch, strlen(branch) + 1);
	for (i = 0; i < CB_DIGEST_SIZE; i++) {
		invite->digest[2 * i] = hex[value[i] >> 4];
		invite->digest[2 * i + 1] = hex[value[i] & 15];
	}
	invite->digest[STATION_DIGEST_SIZE - 1] = '\0';
	invite->cseq = cseq;
	invite->source_port = source_port;
	return switch_channel_set_private(channel, CB_STATION_PRIVATE, invite) == SWITCH_STATUS_SUCCESS;
}

SWITCH_DECLARE(int) switch_poutine_station_protected(switch_core_session_t *session)
{
	return session && cb_station_private(switch_core_session_get_channel(session));
}

static bool cb_station_live(switch_channel_t *channel)
{
	return channel->state < CS_HANGUP && !channel->hangup_cause && !(channel->opaque_flags & OCF_HANGUP);
}

/* The Sofia callback supplies actual SIP 180, before any stock normalization. */
SWITCH_DECLARE(void) switch_poutine_station_recipient_ringing(switch_core_session_t *session, const char *call_id,
	const char *branch, unsigned int cseq)
{
	switch_channel_t *channel = switch_core_session_get_channel(session);
	cb_permit_t *permit;
	int64_t utc, mono, drift;
	if (!call_id || !branch || !cseq || switch_channel_direction(channel) != SWITCH_CALL_DIRECTION_OUTBOUND) return;
	switch_mutex_lock(channel->state_mutex);
	pthread_mutex_lock(&cb_lock);
	permit = cb_find(switch_core_session_get_uuid(session), 1);
	if (!permit || !permit->ring_ready_utc || permit->ring_progress_utc || permit->revoked ||
		!permit->station_bridge_physical || !permit->bound || !permit->sent || !permit->recipient_admitted ||
		!permit->station_recipient_rx_ns || permit->recipient_answer_seen || permit->station_recipient_final ||
		!cb_station_live(channel) || switch_channel_test_flag(channel, CF_ANSWERED) ||
		switch_channel_test_flag(channel, CF_EARLY_MEDIA) ||
		strcmp(permit->recipient, call_id) || strcmp(permit->branch, branch) || permit->cseq != cseq) goto done;
	utc = cb_time(CLOCK_REALTIME);
	mono = cb_time(CLOCK_MONOTONIC);
	if (utc < permit->recipient_utc || mono < permit->armed_mono) goto done;
	drift = (utc - permit->armed_utc) - (mono - permit->armed_mono);
	if (drift < -CB_CLOCK_TOLERANCE || drift > CB_CLOCK_TOLERANCE ||
		utc >= permit->ring_ready_utc - CB_STATION_PHYSICAL_RING_US - CB_STATION_PHYSICAL_RECEIPT_US ||
		mono >= permit->ring_ready_mono - CB_STATION_PHYSICAL_RING_US - CB_STATION_PHYSICAL_RECEIPT_US ||
		utc >= permit->station_receipt_original_cutoff - CB_STATION_PHYSICAL_RING_US - CB_STATION_PHYSICAL_RECEIPT_US ||
		mono >= permit->station_receipt_original_mono_cutoff - CB_STATION_PHYSICAL_RING_US - CB_STATION_PHYSICAL_RECEIPT_US)
		goto done;
	permit->ring_progress_utc = utc;
	permit->ring_progress_mono = mono;
done:
	pthread_mutex_unlock(&cb_lock);
	switch_mutex_unlock(channel->state_mutex);
}

/* The stock first-hangup critical section has the B state lock. */
static int cb_station_physical_timeout_first(switch_channel_t *channel, int64_t *commit)
{
	cb_permit_t *permit;
	int64_t utc, mono, drift;
	if (!channel->session || switch_channel_direction(channel) != SWITCH_CALL_DIRECTION_OUTBOUND ||
		!cb_station_live(channel) || !switch_channel_test_flag(channel, CF_RING_READY) ||
		switch_channel_test_flag(channel, CF_ANSWERED) || switch_channel_test_flag(channel, CF_EARLY_MEDIA)) return 0;
	pthread_mutex_lock(&cb_lock);
	permit = cb_find(switch_core_session_get_uuid(channel->session), 1);
	if (!permit || !permit->ring_progress_utc || !permit->station_bridge_physical || permit->revoked ||
		permit->recipient_answer_seen || permit->station_recipient_final || permit->station_recipient_parked ||
		permit->bridge_requested || permit->bridge_scheduled || permit->bridge_entered ||
		permit->station_bridge_indicated || permit->bridge_committed || permit->no_answer_timer_utc ||
		permit->cancel_utc) goto done;
	utc = cb_time(CLOCK_REALTIME);
	mono = cb_time(CLOCK_MONOTONIC);
	if (utc < permit->ring_progress_utc || mono < permit->ring_progress_mono + CB_STATION_PHYSICAL_RING_US ||
		utc >= permit->ring_ready_utc || mono >= permit->ring_ready_mono ||
		utc >= permit->station_receipt_original_cutoff || mono >= permit->station_receipt_original_mono_cutoff)
		goto done;
	drift = (utc - permit->ring_progress_utc) - (mono - permit->ring_progress_mono);
	if (drift < -CB_CLOCK_TOLERANCE || drift > CB_CLOCK_TOLERANCE) goto done;
	permit->no_answer_timer_utc = *commit = utc;
	permit->ring_timer_mono = mono;
	permit->revoked = 1;
	channel->opaque_flags |= OCF_HANGUP;
done:
	pthread_mutex_unlock(&cb_lock);
	return *commit > 0;
}

static bool cb_station_receipt_audit_live(const cb_permit_t *admitted);

/* cb_lock and B's state lock serialize the original A/B terminal fences. */
static bool cb_station_recipient_park_live(const cb_permit_t *permit, switch_channel_t *channel)
{
	int64_t utc, mono, drift;
	if (permit->station_join != CB_STATION_JOIN_ADMISSION_WINDOW_RECEIPT_PARK || !permit->bound || !permit->sent ||
		!permit->recipient_admitted || !permit->station_recipient_rx_ns || !permit->recipient_utc || permit->revoked ||
		!cb_station_live(channel) || switch_channel_direction(channel) != SWITCH_CALL_DIRECTION_OUTBOUND) return false;
	utc = cb_time(CLOCK_REALTIME);
	mono = cb_time(CLOCK_MONOTONIC);
	if (utc < permit->recipient_utc || mono < permit->armed_mono || utc >= permit->utc_cutoff || mono >= permit->mono_cutoff) return false;
	drift = (utc - permit->armed_utc) - (mono - permit->armed_mono);
	return drift >= -CB_CLOCK_TOLERANCE && drift <= CB_CLOCK_TOLERANCE;
}

SWITCH_DECLARE(int) switch_poutine_station_recipient_receipt_mode(switch_core_session_t *session)
{
	const char *uuid = session ? switch_core_session_get_uuid(session) : NULL;
	cb_permit_t *permit;
	int guarded;
	if (!uuid) return 0;
	pthread_mutex_lock(&cb_lock);
	permit = cb_find(uuid, 1);
	guarded = permit && cb_recipient_receipt_mode(permit);
	pthread_mutex_unlock(&cb_lock);
	return guarded;
}

/* The only caller is Sofia's actual outbound INVITE 200 response handler.
 * Store transaction provenance separately from the later core Answer. */
SWITCH_DECLARE(void) switch_poutine_station_recipient_final(switch_core_session_t *session, const char *call_id,
	const char *branch, unsigned int cseq)
{
	const char *uuid = session ? switch_core_session_get_uuid(session) : NULL;
	switch_channel_t *channel;
	cb_permit_t *permit;
	if (!uuid || !call_id || strcmp(uuid, call_id) || !cb_branch_token(branch) || !cseq) return;
	channel = switch_core_session_get_channel(session);
	switch_mutex_lock(channel->state_mutex);
	pthread_mutex_lock(&cb_lock);
	permit = cb_find(uuid, 1);
	if (permit && !permit->station_recipient_final && permit->cseq == cseq && !strcmp(permit->branch, branch) &&
		cb_station_recipient_park_live(permit, channel)) permit->station_recipient_final = 1;
	pthread_mutex_unlock(&cb_lock);
	switch_mutex_unlock(channel->state_mutex);
}

/* Factor the protected recipient's final Answer eligibility into the same
 * state -> permit lock order as first Hangup. A late SIP final may still be
 * acknowledged and torn down by Sofia; it cannot mark this channel answered. */
static bool cb_station_mark_answered(switch_channel_t *channel, bool native_recipient)
{
	const char *uuid = switch_core_session_get_uuid(channel->session);
	cb_permit_t *permit;
	bool guarded = false, allowed = true;
	if (!uuid) {
		switch_channel_set_flag(channel, CF_ANSWERED);
		return true;
	}
	switch_mutex_lock(channel->state_mutex);
	pthread_mutex_lock(&cb_lock);
	permit = cb_find(uuid, 1);
	if (permit && cb_recipient_receipt_mode(permit)) {
		guarded = true;
		allowed = native_recipient && permit->station_recipient_final && !permit->recipient_answer_seen &&
			!switch_channel_test_flag(channel, CF_ANSWERED) && cb_station_recipient_park_live(permit, channel);
	} else if (permit && (permit->station_join == CB_STATION_JOIN_BRIDGE ||
		permit->station_join == CB_STATION_JOIN_ADMISSION_WINDOW_BRIDGE) && permit->bound) {
		guarded = true;
		allowed = !permit->revoked && cb_station_live(channel) &&
			(permit->station_join == CB_STATION_JOIN_BRIDGE || (permit->sent && permit->recipient_admitted));
	}
	if (guarded && allowed) {
		/* CF_ANSWERED has no setter side effects for this flag. */
		switch_mutex_lock(channel->flag_mutex);
		if (cb_recipient_receipt_mode(permit)) allowed = cb_station_recipient_park_live(permit, channel);
		if (allowed) {
			channel->flags[CF_ANSWERED] = 1;
			permit->recipient_answer_seen = 1;
		}
		switch_mutex_unlock(channel->flag_mutex);
	}
	pthread_mutex_unlock(&cb_lock);
	switch_mutex_unlock(channel->state_mutex);
	if (!guarded) switch_channel_set_flag(channel, CF_ANSWERED);
	return allowed;
}

static void cb_station_report_recipient_answer(switch_channel_t *channel, int published)
{
	const char *uuid = switch_core_session_get_uuid(channel->session);
	cb_permit_t *permit;
	if (!uuid) return;
	pthread_mutex_lock(&cb_lock);
	permit = cb_find(uuid, 1);
	if (permit && permit->station_join == CB_STATION_JOIN_ADMISSION_WINDOW_RECEIPT_PARK &&
		permit->recipient_answer_seen && !permit->station_recipient_answer_report)
		permit->station_recipient_answer_report = published ? 1 : -1;
	pthread_mutex_unlock(&cb_lock);
}

/* Only the native park application can consume this one-shot. It sets the
 * actual flags before releasing B state, so terminal cannot win unnoticed.
 * Originate may see CF_ANSWERED before Sofia submits the Answer event. In
 * that case only this exact Park waits within the earlier native window. */
SWITCH_DECLARE(int) switch_poutine_station_park_recipient(switch_core_session_t *session, int plain)
{
	const char *uuid = switch_core_session_get_uuid(session);
	switch_channel_t *channel = switch_core_session_get_channel(session);
	cb_permit_t *permit;
	int result, waiting;
	if (!uuid) return 0;
	plain = plain && switch_core_session_in_thread(session);
	do {
		result = waiting = 0;
		switch_mutex_lock(channel->state_mutex);
		pthread_mutex_lock(&cb_lock);
		permit = cb_find(uuid, 1);
		if (permit && cb_recipient_receipt_mode(permit)) {
			result = -1;
			if (plain && permit->recipient_answer_seen && !permit->station_recipient_parked &&
				switch_channel_test_flag(channel, CF_ANSWERED) && !switch_channel_test_flag(channel, CF_CONTROLLED) &&
				!switch_channel_test_flag(channel, CF_PARK) && !switch_channel_test_flag(channel, CF_SIGNAL_DATA) &&
				!switch_channel_test_flag(channel, CF_UNICAST) && cb_station_recipient_park_live(permit, channel)) {
				if (permit->station_recipient_answer_report > 0) {
					switch_mutex_lock(channel->flag_mutex);
					if (cb_station_recipient_park_live(permit, channel)) {
						channel->flags[CF_CONTROLLED] = channel->flags[CF_PARK] = 1;
						permit->station_recipient_parked = 1;
						result = 1;
					}
					switch_mutex_unlock(channel->flag_mutex);
				} else {
					waiting = !permit->station_recipient_answer_report;
				}
			}
		}
		pthread_mutex_unlock(&cb_lock);
		switch_mutex_unlock(channel->state_mutex);
		if (waiting) switch_yield(1000);
	} while (waiting);
	return result;
}

/* The native Park application owns this event. Only the original protected B
 * Park following a published Answer may latch the two frozen event fields. */
SWITCH_DECLARE(void) switch_poutine_station_report_recipient_park(switch_core_session_t *session, switch_event_t **event)
{
	const char *uuid = switch_core_session_get_uuid(session);
	const char *boot = switch_event_get_header(*event, "Core-UUID");
	const char *leg = switch_event_get_header(*event, "Unique-ID");
	int64_t seq = cb_positive_decimal(switch_event_get_header(*event, "Event-Sequence"));
	int64_t raw_utc = cb_positive_decimal(switch_event_get_header(*event, "Event-Date-Timestamp"));
	bool exact = uuid && boot && leg && !strcmp(boot, switch_core_get_uuid()) && !strcmp(leg, uuid);
	switch_channel_t *channel;
	cb_permit_t *permit;
	if (switch_event_fire(event) != SWITCH_STATUS_SUCCESS || switch_event_running() != SWITCH_STATUS_SUCCESS ||
		!exact || seq <= 0 || raw_utc <= 0) return;
	channel = switch_core_session_get_channel(session);
	switch_mutex_lock(channel->state_mutex);
	pthread_mutex_lock(&cb_lock);
	permit = cb_find(uuid, 1);
	if (permit && permit->station_bridge_physical && permit->station_recipient_parked &&
		permit->station_recipient_answer_report > 0 && !permit->station_recipient_park_sequence &&
		!permit->revoked && cb_station_live(channel) && switch_channel_direction(channel) == SWITCH_CALL_DIRECTION_OUTBOUND &&
		switch_channel_test_flag(channel, CF_ANSWERED) && switch_channel_test_flag(channel, CF_PARK) &&
		cb_station_receipt_audit_live(permit)) {
		permit->station_recipient_park_sequence = seq;
		permit->station_recipient_park_raw_utc = raw_utc;
	}
	pthread_mutex_unlock(&cb_lock);
	switch_mutex_unlock(channel->state_mutex);
}

/* The caller holds cb_lock and has verified the signed boot and runtime. */
static cb_permit_t *cb_station_cancel_permit(const cb_station_cancel *cancel)
{
	cb_station_control_entry *entry = cb_station_find_control(&cancel->scope);
	cb_permit_t *permit = cb_find(cancel->scope.attempt, 0);
	if (!entry || !permit || permit->station_join != CB_STATION_JOIN_BRIDGE || permit->utc_cutoff != cancel->cutoff ||
		strcmp(entry->channel, cancel->agent) || strcmp(permit->agent, cancel->agent) ||
		strcmp(permit->recipient, cancel->recipient)) return NULL;
	return permit;
}

/* The existing first Hangup branch holds the recipient state lock. Refusal
 * leaves both the permit and OCF_HANGUP untouched. The winner records both
 * under cb_lock before the stock hangup path runs outside these locks. */
static int cb_station_cancel_first(switch_channel_t *channel, const cb_station_cancel *cancel, int64_t *commit)
{
	const char *uuid = switch_core_session_get_uuid(channel->session);
	cb_permit_t *permit;
	ppv2_station_snapshot snapshot;
	int64_t utc, mono;
	int won = 0;
	if (!uuid || strcmp(uuid, cancel->recipient) || switch_channel_direction(channel) != SWITCH_CALL_DIRECTION_OUTBOUND ||
		!cb_station_live(channel) || !switch_channel_test_flag(channel, CF_RING_READY) ||
		switch_channel_test_flag(channel, CF_ANSWERED) || switch_channel_test_flag(channel, CF_EARLY_MEDIA)) return 0;

	pthread_mutex_lock(&cb_lock);
	permit = cb_station_cancel_permit(cancel);
	if (!permit || permit->revoked || !permit->bound || !permit->attempted || !permit->sent || !permit->recipient_admitted ||
		permit->recipient_answer_seen || permit->bridge_requested || permit->bridge_scheduled || permit->bridge_entered ||
		permit->station_bridge_indicated || permit->bridge_committed || permit->no_answer_timer_utc || permit->cancel_utc ||
		ppv2_station_evidence(cb_station_ledger, &cancel->scope, &snapshot) != PPV2_STATION_OK ||
		snapshot.state != PPV2_STATION_STATE_COMMITTED) goto done;
	utc = cb_time(CLOCK_REALTIME);
	mono = cb_time(CLOCK_MONOTONIC);
	if (utc <= 0 || utc < permit->recipient_utc || utc >= permit->utc_cutoff ||
		mono < permit->armed_mono || mono >= permit->mono_cutoff) goto done;
	memcpy(permit->cancel_request, cancel->request, sizeof(permit->cancel_request));
	permit->cancel_utc = *commit = utc;
	permit->revoked = 1;
	channel->opaque_flags |= OCF_HANGUP;
	won = 1;
done:
	pthread_mutex_unlock(&cb_lock);
	return won;
}

/* Called exclusively from stock reporting of an eligible HangupComplete.
 * Event creation already assigned these fields. Fire transfers ownership of
 * the event, so copy scalar metadata before submission and never hold cb_lock
 * across fire. The signed read does not acknowledge observer delivery. */
SWITCH_DECLARE(void) switch_poutine_station_recipient_report(switch_core_session_t *session, switch_event_t **event,
	switch_call_cause_t cause)
{
	bool cancelled = cause == SWITCH_CAUSE_ORIGINATOR_CANCEL;
	const char *expected_cause = cancelled ? "ORIGINATOR_CANCEL" : "NO_ANSWER";
	const char *uuid = switch_core_session_get_uuid(session);
	const char *event_boot = switch_event_get_header(*event, "Core-UUID");
	const char *event_leg = switch_event_get_header(*event, "Unique-ID");
	const char *event_cause = switch_event_get_header(*event, "Hangup-Cause");
	const char *sequence_header = switch_event_get_header(*event, "Event-Sequence");
	const char *utc_header = switch_event_get_header(*event, "Event-Date-Timestamp");
	int64_t seq = cb_positive_decimal(sequence_header);
	int64_t utc = cb_positive_decimal(utc_header);
	const char *drop_qa = getenv("POUTINE_STATION_NO_ANSWER_REPORT_QA");
	bool exact = uuid && event_boot && !strcmp(event_boot, switch_core_get_uuid()) && event_leg &&
		!strcmp(event_leg, uuid) && event_cause && !strcmp(event_cause, expected_cause);
	cb_permit_t *permit;
	/* A disposable fault may invalidate the copy without changing stock fire. */
	if (!cancelled && exact && drop_qa && !strcmp(drop_qa, "1") &&
		switch_channel_var_true(switch_core_session_get_channel(session), "poutine_station_no_answer_drop_proof"))
		seq = 0;
	if (switch_event_fire(event) != SWITCH_STATUS_SUCCESS || switch_event_running() != SWITCH_STATUS_SUCCESS ||
		!exact || seq <= 0 || utc <= 0) return;
	pthread_mutex_lock(&cb_lock);
	permit = cb_find(uuid, 1);
	if (permit && !permit->recipient_answer_seen) {
		if (cancelled && permit->cancel_utc > 0 && !permit->cancel_sequence) {
			permit->cancel_sequence = seq;
			permit->cancel_event_utc = utc;
		} else if (!cancelled && permit->no_answer_timer_utc > 0 && !permit->no_answer_sequence &&
			(!permit->ring_timer_mono || (utc >= permit->ring_progress_utc && utc < permit->ring_ready_utc &&
				utc < permit->station_receipt_original_cutoff && cb_time(CLOCK_REALTIME) < permit->ring_ready_utc &&
				cb_time(CLOCK_MONOTONIC) < permit->ring_ready_mono &&
				cb_time(CLOCK_REALTIME) < permit->station_receipt_original_cutoff &&
				cb_time(CLOCK_MONOTONIC) < permit->station_receipt_original_mono_cutoff))) {
			permit->no_answer_sequence = seq;
			permit->no_answer_event_utc = utc;
		}
	}
	pthread_mutex_unlock(&cb_lock);
}

/* Runs on the native channel thread before entering the endpoint Answer. */
static bool cb_station_prepare_answer(switch_channel_t *channel)
{
	cb_station_invite *invite = cb_station_private(channel);
	cb_station_control_entry *entry;
	ppv2_station_scope scope;
	ppv2_station_transaction transaction;
	enum ppv2_station_result result;
	enum ppv2_station_state state;
	int64_t start, now;
	bool native_thread;
	const struct timespec tick = {0, 5000000};
	if (!invite) return true;
	scope = cb_station_scope(invite);
	transaction = cb_station_transaction(channel->session, invite);
	native_thread = switch_core_session_in_thread(channel->session) && !switch_channel_test_flag(channel, CF_SIGNAL_DATA);
	switch_mutex_lock(channel->state_mutex);
	if (!cb_station_live(channel)) {
		switch_mutex_unlock(channel->state_mutex);
		return false;
	}
	pthread_mutex_lock(&cb_lock);
	entry = cb_station_find_control(&scope);
	result = entry ? ppv2_station_prepare(cb_station_ledger, &scope, &transaction) : PPV2_STATION_IDENTITY;
	if (result == PPV2_STATION_OK) memcpy(entry->channel, transaction.channel, STATION_UUID_SIZE);
	pthread_mutex_unlock(&cb_lock);
	switch_mutex_unlock(channel->state_mutex);
	if (result != PPV2_STATION_OK) return false;

	switch_channel_set_variable(channel, "poutine_station_attempt", invite->attempt);
	switch_channel_set_variable(channel, "poutine_station_generation", invite->generation);
	pthread_mutex_lock(&cb_lock);
	if (entry->hold) {
		if (!native_thread) {
			ppv2_station_revoke(cb_station_ledger, &scope);
			pthread_mutex_unlock(&cb_lock);
			return false;
		}
		start = cb_time(CLOCK_MONOTONIC);
		entry->waiting = true;
		now = start;
		while (entry->hold && now >= start && start > 0 && now - start < 12 * CB_SECOND) {
			/* Service one signal from this session outside either native lock.
			 * Keep the barrier held so QA can observe terminal before release. */
			bool service_signal = ppv2_station_status(cb_station_ledger, &scope, &state) == PPV2_STATION_OK &&
				state == PPV2_STATION_STATE_PENDING;
			pthread_mutex_unlock(&cb_lock);
			if (service_signal) switch_ivr_parse_signal_data(channel->session, SWITCH_FALSE, SWITCH_TRUE);
			nanosleep(&tick, NULL);
			pthread_mutex_lock(&cb_lock);
			now = cb_time(CLOCK_MONOTONIC);
		}
		entry->waiting = false;
		if (entry->hold || now < start || start <= 0 || now - start >= 12 * CB_SECOND) {
			ppv2_station_revoke(cb_station_ledger, &scope);
			pthread_mutex_unlock(&cb_lock);
			return false;
		}
	}
	result = ppv2_station_status(cb_station_ledger, &scope, &state);
	pthread_mutex_unlock(&cb_lock);
	return result == PPV2_STATION_OK && state == PPV2_STATION_STATE_PENDING;
}

/* Runs on Sofia's normal protected path, after SDP/RTP preparation. No
 * channel state mutex, allocation, notification, or NUA call under cb_lock. */
SWITCH_DECLARE(int) switch_poutine_station_commit(switch_core_session_t *session)
{
	cb_station_invite *invite;
	switch_event_t *event;
	ppv2_station_scope scope;
	ppv2_station_transaction transaction;
	enum ppv2_station_result result;
	int64_t committed;
	if (!session) return -1;
	invite = cb_station_private(switch_core_session_get_channel(session));
	if (!invite) return 0;
	if (switch_event_create_subclass(&event, SWITCH_EVENT_CUSTOM, CB_STATION_EVENT) != SWITCH_STATUS_SUCCESS) return -1;
	scope = cb_station_scope(invite);
	transaction = cb_station_transaction(session, invite);
	pthread_mutex_lock(&cb_lock);
	result = ppv2_station_commit(cb_station_ledger, &scope, &transaction, &committed);
	pthread_mutex_unlock(&cb_lock);
	if (result != PPV2_STATION_OK) {
		switch_event_destroy(&event);
		return -1;
	}
	switch_event_add_header_string(event, SWITCH_STACK_BOTTOM, "Unique-ID", transaction.channel);
	switch_event_add_header_string(event, SWITCH_STACK_BOTTOM, "Poutine-Station-Attempt", scope.attempt);
	switch_event_add_header_string(event, SWITCH_STACK_BOTTOM, "Poutine-Station-Generation", scope.generation);
	switch_event_add_header(event, SWITCH_STACK_BOTTOM, "Poutine-Station-Commit-UTC", "%" PRId64, committed);
	switch_event_fire(&event);
	return 1;
}

SWITCH_DECLARE(int) switch_poutine_station_answer_ready(switch_core_session_t *session)
{
	const char *channel;
	cb_station_invite *invite;
	cb_station_control_entry *entry;
	ppv2_station_scope scope;
	enum ppv2_station_result result;
	enum ppv2_station_state state;
	if (!session) return 1;
	invite = cb_station_private(switch_core_session_get_channel(session));
	if (!invite) return 1;
	scope = cb_station_scope(invite);
	channel = switch_core_session_get_uuid(session);
	pthread_mutex_lock(&cb_lock);
	entry = cb_station_find_control(&scope);
	result = entry && channel && !strcmp(entry->channel, channel) ?
		ppv2_station_status(cb_station_ledger, &scope, &state) : PPV2_STATION_IDENTITY;
	pthread_mutex_unlock(&cb_lock);
	return result == PPV2_STATION_OK && state == PPV2_STATION_STATE_COMMITTED;
}

static bool cb_station_split(char *copy, char **argv, size_t argc)
{
	size_t i;
	char *space;
	for (i = 0; i < argc; i++) {
		if (!*copy || *copy == ' ') return false;
		argv[i] = copy;
		space = strchr(copy, ' ');
		if (i == argc - 1) return space == NULL;
		if (!space) return false;
		*space = '\0';
		copy = space + 1;
	}
	return false;
}

static const char *cb_station_result(enum ppv2_station_result result)
{
	switch (result) {
	case PPV2_STATION_OK: return "+OK station-ok";
	case PPV2_STATION_INVALID: return "-ERR station-invalid";
	case PPV2_STATION_IDENTITY: return "-ERR station-identity";
	case PPV2_STATION_USED: return "-ERR station-used";
	case PPV2_STATION_EXPIRED: return "-ERR station-expired";
	case PPV2_STATION_REVOKED: return "-ERR station-revoked";
	case PPV2_STATION_RETIRED: return "-ERR station-retired";
	case PPV2_STATION_CAPACITY: return "-ERR station-capacity";
	case PPV2_STATION_BUSY: return "-ERR station-busy";
	case PPV2_STATION_CLOCK: return "-ERR station-clock";
	case PPV2_STATION_AFTER_COMMIT: return "+OK station-after-commit";
	default: return "-ERR station-system";
	}
}

static const char *cb_station_status_name(enum ppv2_station_state state)
{
	switch (state) {
	case PPV2_STATION_STATE_ARMED: return "armed";
	case PPV2_STATION_STATE_PENDING: return "prepared";
	case PPV2_STATION_STATE_COMMITTED: return "committed";
	case PPV2_STATION_STATE_REVOKED: return "revoked";
	case PPV2_STATION_STATE_RETIRED: return "retired";
	case PPV2_STATION_STATE_TERMINAL: return "terminal";
	case PPV2_STATION_STATE_EXPIRED: return "expired";
	default: return "unknown";
	}
}

static enum ppv2_station_result cb_station_allocate_recipient(const ppv2_station_scope *scope,
	const ppv2_station_transaction *transaction, int64_t original_cutoff, int64_t cutoff, const char *recipient, const ppv2_station_join_window *window,
	int join_mode, const cb_station_control_entry *entry, const char *lease)
{
	cb_permit_t *permit;
	size_t i;
	if (cb_find(scope->attempt, 0) || cb_find(recipient, 1)) return PPV2_STATION_USED;
	for (i = 0; i < cb_count; i++) {
		if (!strcmp(transaction->channel, cb_permits[i].agent)) return PPV2_STATION_USED;
		if (lease && !strcmp(lease, cb_permits[i].station_bridge_lease)) return PPV2_STATION_USED;
	}
	if (cb_count == CB_CAPACITY) return PPV2_STATION_CAPACITY;
	permit = &cb_permits[cb_count++];
	memcpy(permit->agent, transaction->channel, CB_UUID_SIZE);
	memcpy(permit->attempt, scope->attempt, CB_UUID_SIZE);
	memcpy(permit->recipient, recipient, CB_UUID_SIZE);
	permit->utc_cutoff = cutoff;
	permit->mono_cutoff = window->mono_cutoff_us;
	permit->armed_utc = window->utc_us;
	permit->armed_mono = window->mono_us;
	permit->require_admission = 1;
	permit->station_join = entry->window_bridge ? CB_STATION_JOIN_ADMISSION_WINDOW_BRIDGE : join_mode;
	if (entry->window_receipt) {
		permit->station_join = entry->window_receipt_park ? CB_STATION_JOIN_ADMISSION_WINDOW_RECEIPT_PARK : CB_STATION_JOIN_ADMISSION_WINDOW_RECEIPT;
		permit->station_receipt_original_cutoff = original_cutoff;
		permit->station_receipt_original_mono_cutoff = window->original_mono_cutoff_us;
	}
	permit->station_window_send_hold = entry->window_send_hold;
	permit->station_bridge_hold = entry->window_bridge_hold;
	permit->station_bridge_physical = entry->window_receipt_park_bridge;
	permit->ring_ready_utc = entry->ring_ready_utc;
	permit->ring_ready_mono = entry->ring_ready_mono;
	if (lease) memcpy(permit->station_bridge_lease, lease, CB_UUID_SIZE);
	permit->status = "armed";
	return PPV2_STATION_OK;
}

static enum ppv2_station_result cb_station_join_recipient(const ppv2_station_scope *scope, int64_t original_cutoff,
	int64_t effective_cutoff, const char *recipient, int join_mode, const char *lease)
{
	char agent[STATION_UUID_SIZE] = {0};
	cb_station_control_entry *entry;
	switch_core_session_t *session;
	switch_channel_t *channel;
	cb_station_invite *invite;
	enum ppv2_station_result result = PPV2_STATION_IDENTITY;
	if (!strcmp(scope->attempt, recipient)) return PPV2_STATION_INVALID;

	/* Locating a session may block. Copy the immutable candidate UUID, then
	 * recheck the complete identity under the normal channel lock order. */
	pthread_mutex_lock(&cb_lock);
	entry = cb_station_find_control(scope);
	if (entry) memcpy(agent, entry->channel, sizeof(agent));
	pthread_mutex_unlock(&cb_lock);
	if (!agent[0] || !strcmp(agent, recipient) || !(session = switch_core_session_locate(agent))) return result;

	channel = switch_core_session_get_channel(session);
	/* Stage publishes this session-owned record once, before Answer. Fetch it
	 * before taking the state lock because the private lookup takes profile_mutex. */
	invite = cb_station_private(channel);
	switch_mutex_lock(channel->state_mutex);
	if (invite && cb_station_live(channel) && switch_channel_test_flag(channel, CF_ANSWERED) &&
		switch_channel_test_flag(channel, CF_PARK) && !strcmp(scope->generation, invite->generation) &&
		!strcmp(scope->attempt, invite->attempt) && !strcmp(scope->digest, invite->digest)) {
		ppv2_station_transaction transaction = cb_station_transaction(session, invite);
		ppv2_station_join_window window;
		pthread_mutex_lock(&cb_lock);
		entry = cb_station_find_control(scope);
		if (entry && entry->windowed == (join_mode == CB_STATION_JOIN_ADMISSION_WINDOW) &&
			entry->window_receipt_park_bridge == (lease != NULL) &&
			!strcmp(entry->channel, agent) && !strcmp(transaction.channel, agent)) {
			result = ppv2_station_join_admission_window(cb_station_ledger, scope, &transaction, original_cutoff, effective_cutoff, &window);
			if (result == PPV2_STATION_OK)
				result = cb_station_allocate_recipient(scope, &transaction, original_cutoff, effective_cutoff, recipient, &window, join_mode, entry, lease);
		}
		pthread_mutex_unlock(&cb_lock);
	}
	switch_mutex_unlock(channel->state_mutex);
	switch_core_session_rwunlock(session);
	return result;
}

typedef struct {
	ppv2_station_scope scope;
	const char *runtime, *agent, *recipient;
	int64_t original_cutoff, effective_cutoff;
} cb_station_admission_scope;

/* Only the receipt-only station permit with the exact original and admission
 * windows qualifies. The caller holds cb_lock and checked boot and runtime. */
static cb_permit_t *cb_station_admission_identity(const cb_station_admission_scope *scope)
{
	cb_station_control_entry *entry = cb_station_find_control(&scope->scope);
	cb_permit_t *permit = cb_find(scope->scope.attempt, 0);
	if (!entry || !entry->window_receipt || !permit || !cb_recipient_receipt_mode(permit) ||
		strcmp(entry->channel, scope->agent) || strcmp(permit->agent, scope->agent) || strcmp(permit->recipient, scope->recipient) ||
		permit->station_receipt_original_cutoff != scope->original_cutoff || permit->utc_cutoff != scope->effective_cutoff)
		return NULL;
	return permit;
}

static const char *cb_station_admit_recipient(const cb_station_admission_scope *scope, const char *branch, unsigned int cseq,
	int64_t rx_ns, const unsigned char digest[CB_DIGEST_SIZE])
{
	cb_permit_t *permit;
	const char *result = "-ERR recipient-denied-identity";
	pthread_mutex_lock(&cb_lock);
	permit = cb_station_admission_identity(scope);
	if (!permit) goto done;
	if (!permit->bound || !permit->sent || permit->post_clock) {
		result = permit->revoked ? "-ERR recipient-denied-terminal" : "-ERR recipient-denied-unsent";
		goto done;
	}
	if (permit->cseq != cseq || strcmp(permit->branch, branch) || CRYPTO_memcmp(permit->wire_digest, digest, CB_DIGEST_SIZE)) goto done;
	if (permit->recipient_admitted) {
		result = "-ERR recipient-denied-used";
		goto done;
	}
	if (permit->revoked) {
		result = "-ERR recipient-denied-terminal";
		goto done;
	}
	/* The same lock arbitrates the first A/B Hangup's revoke. A losing
	 * admission leaves no RX time, commit time or proof to read. */
	result = cb_recipient_commit_locked(permit, rx_ns / 1000, rx_ns);
done:
	pthread_mutex_unlock(&cb_lock);
	return result;
}

static void cb_station_hex(char *text, const unsigned char *bytes, size_t length)
{
	static const char digits[] = "0123456789abcdef";
	size_t i;
	for (i = 0; i < length; i++) {
		text[2 * i] = digits[bytes[i] >> 4];
		text[2 * i + 1] = digits[bytes[i] & 15];
	}
	text[2 * length] = '\0';
}

static bool cb_station_receipt_audit_live(const cb_permit_t *admitted)
{
	int64_t utc = cb_time(CLOCK_REALTIME), mono = cb_time(CLOCK_MONOTONIC), drift;
	if (utc < admitted->recipient_utc || mono < admitted->armed_mono || utc >= admitted->station_receipt_original_cutoff ||
		mono >= admitted->station_receipt_original_mono_cutoff) return false;
	drift = (utc - admitted->armed_utc) - (mono - admitted->armed_mono);
	return drift >= -CB_CLOCK_TOLERANCE && drift <= CB_CLOCK_TOLERANCE;
}

static bool cb_station_read_recipient_receipt(const cb_station_admission_scope *scope, char *response, size_t response_size)
{
	cb_permit_t *permit, admitted = {0};
	char payload[CB_STATION_COMMAND_SIZE], digest_text[STATION_DIGEST_SIZE];
	char signature_text[2 * CB_STATION_RECEIPT_SIGNATURE_SIZE + 1];
	unsigned char signature[CB_STATION_RECEIPT_SIGNATURE_SIZE];
	EVP_MD_CTX *sign;
	size_t signature_size = sizeof(signature);
	int length;
	bool signed_receipt;
	const char *proof_kind;

	pthread_mutex_lock(&cb_lock);
	permit = cb_station_admission_identity(scope);
	if (permit && permit->bound && permit->sent && permit->recipient_admitted && permit->station_recipient_rx_ns > 0 &&
		permit->recipient_utc > 0 && cb_station_receipt_audit_live(permit)) admitted = *permit;
	pthread_mutex_unlock(&cb_lock);
	if (!admitted.recipient_admitted) return false;
	proof_kind = admitted.station_join == CB_STATION_JOIN_ADMISSION_WINDOW_RECEIPT_PARK ?
		"recipient-admission-park-receipt" : "recipient-admission-receipt";
	/* The first successful send and admission fields never change. Signing
	 * after the snapshot permits concurrent native teardown and cannot reissue. */
	cb_station_hex(digest_text, admitted.wire_digest, sizeof(admitted.wire_digest));
	length = snprintf(payload, sizeof(payload), "station-v2 %s %s %s %s %s %s %s %s %" PRId64 " %" PRId64
		" %s %u %" PRId64 " %" PRId64 " %" PRId64 " %s", proof_kind, scope->scope.boot, scope->runtime, scope->scope.generation,
		scope->scope.attempt, scope->scope.digest, scope->agent, scope->recipient, scope->original_cutoff, scope->effective_cutoff,
		admitted.branch, admitted.cseq, admitted.sent_utc, admitted.station_recipient_rx_ns, admitted.recipient_utc, digest_text);
	if (length < 0 || (size_t)length >= sizeof(payload)) return false;
	sign = EVP_MD_CTX_new();
	if (!sign) return false;
	signed_receipt = EVP_DigestSignInit(sign, NULL, NULL, NULL, cb_station_receipt_key) == 1 &&
		EVP_DigestSign(sign, signature, &signature_size, (const unsigned char *)payload, (size_t)length) == 1 &&
		signature_size == sizeof(signature);
	EVP_MD_CTX_free(sign);
	if (!signed_receipt || !cb_station_receipt_audit_live(&admitted)) return false;
	cb_station_hex(signature_text, signature, signature_size);
	length = snprintf(response, response_size, "+OK %s %s %u %" PRId64 " %" PRId64 " %" PRId64 " %s %s",
		proof_kind, admitted.branch, admitted.cseq, admitted.sent_utc, admitted.station_recipient_rx_ns, admitted.recipient_utc,
		digest_text, signature_text);
	return length > 0 && (size_t)length < response_size;
}

static void cb_station_recipient_admission_control(char *copy, bool reading, char *response, size_t response_size)
{
	char *args[CB_STATION_ADMISSION_ARGS], text[CB_STATION_COMMAND_SIZE];
	unsigned char supplied[CB_DIGEST_SIZE], calculated[EVP_MAX_MD_SIZE], digest[CB_DIGEST_SIZE];
	unsigned int length;
	int count, tail;
	int64_t cseq = 0, rx_ns = 0;
	cb_station_admission_scope scope;
	const char *result = "-ERR station-auth";
	if (!cb_station_receipt_key || !cb_station_split(copy, args, reading ? CB_STATION_ADMISSION_STATUS_ARGS : CB_STATION_ADMISSION_ARGS) ||
		strcmp(args[0], reading ? "recipient-admission-status" : "recipient-admit-receipt") ||
		!cb_uuid(args[1]) || strcmp(args[1], switch_core_get_uuid()) || !cb_uuid(args[2]) || strcmp(args[2], cb_station_runtime) ||
		!cb_uuid(args[3]) || !cb_uuid(args[4]) || !cb_decode_digest(args[5], digest) || !cb_uuid(args[6]) || !cb_uuid(args[7]) ||
		!cb_decode_digest(args[reading ? 10 : 14], supplied)) goto done;
	scope = (cb_station_admission_scope){ {args[1], args[3], args[4], args[5]}, args[2], args[6], args[7],
		cb_positive_decimal(args[8]), cb_positive_decimal(args[9]) };
	if (scope.effective_cutoff <= 0 || scope.original_cutoff < scope.effective_cutoff) goto done;
	count = snprintf(text, sizeof(text), "station-v2 %s %s %s %s %s %s %s %s %s %s",
		args[0], args[1], args[2], args[3], args[4], args[5], args[6], args[7], args[8], args[9]);
	if (count < 0 || (size_t)count >= sizeof(text)) goto done;
	if (!reading) {
		cseq = cb_positive_decimal(args[11]);
		rx_ns = cb_positive_decimal(args[12]);
		if (!cb_branch_token(args[10]) || cseq < 1 || cseq > UINT_MAX || rx_ns < 1000 || !cb_decode_digest(args[13], digest)) goto done;
		tail = snprintf(text + count, sizeof(text) - (size_t)count, " %s %s %s %s", args[10], args[11], args[12], args[13]);
		if (tail < 0 || (size_t)tail >= sizeof(text) - (size_t)count) goto done;
		count += tail;
	}
	if (!HMAC(EVP_sha256(), cb_station_admission_key, sizeof(cb_station_admission_key),
		(const unsigned char *)text, (size_t)count, calculated, &length) || length != CB_DIGEST_SIZE ||
		CRYPTO_memcmp(calculated, supplied, CB_DIGEST_SIZE)) goto done;
	if (reading) {
		if (cb_station_read_recipient_receipt(&scope, response, response_size)) return;
		result = "-ERR recipient-admission-unconfirmed";
	} else {
		result = cb_station_admit_recipient(&scope, args[10], (unsigned int)cseq, rx_ns, digest);
	}
done:
	snprintf(response, response_size, "%s", result);
}

typedef struct {
	ppv2_station_scope scope;
	const char *agent, *recipient, *request, *grant, *lease, *proof;
	int64_t original_cutoff, admission_cutoff, execute_until, park_sequence, park_raw_utc, setup_until;
	bool physical;
} cb_station_bridge_grant;

static bool cb_station_bridge_parked(switch_channel_t *channel)
{
	return cb_station_live(channel) && switch_channel_test_flag(channel, CF_ANSWERED) &&
		switch_channel_test_flag(channel, CF_PARK) && !switch_channel_test_flag(channel, CF_BRIDGED);
}

/* cb_lock is required. Only this selector accepts a newly scoped permit. */
static cb_permit_t *cb_station_bridge_identity(const cb_station_bridge_grant *grant)
{
	cb_station_control_entry *entry = cb_station_find_control(&grant->scope);
	cb_permit_t *permit = cb_find(grant->scope.attempt, 0);
	if (!entry || !entry->window_bridge || entry->window_receipt_park_bridge != grant->physical ||
		!permit || permit->station_bridge_physical != grant->physical ||
		permit->station_join != (grant->physical ? CB_STATION_JOIN_ADMISSION_WINDOW_RECEIPT_PARK : CB_STATION_JOIN_ADMISSION_WINDOW_BRIDGE) ||
		strcmp(entry->channel, grant->agent) || strcmp(permit->agent, grant->agent) ||
		strcmp(permit->recipient, grant->recipient)) return NULL;
	if (grant->physical && (strcmp(permit->station_bridge_lease, grant->lease) ||
		permit->station_receipt_original_cutoff != grant->original_cutoff || permit->utc_cutoff != grant->admission_cutoff ||
		!permit->station_recipient_rx_ns || !permit->station_recipient_parked || permit->station_recipient_answer_report <= 0 ||
		permit->station_recipient_park_sequence != grant->park_sequence || permit->station_recipient_park_raw_utc != grant->park_raw_utc))
		return NULL;
	return permit;
}

static const char *cb_station_request_window_bridge(const cb_station_bridge_grant *grant)
{
	const char *result = "-ERR station-bridge-unavailable";
	switch_core_session_t *a, *b;
	switch_channel_t *agent, *recipient;
	cb_station_invite *invite;
	cb_permit_t *permit;
	cb_station_control_entry *entry;
	ppv2_station_transaction transaction;
	ppv2_station_join_window window, setup;
	switch_size_t recipient_session;
	size_t i;
	bool recipient_parked;

	pthread_mutex_lock(&cb_lock);
	permit = cb_station_bridge_identity(grant);
	if (permit && permit->bridge_requested) result = "-ERR station-bridge-used";
	pthread_mutex_unlock(&cb_lock);
	if (!permit || !strcmp(result, "-ERR station-bridge-used")) return result;

	/* Native Hangup on either leg revokes this exact permit under cb_lock
	 * before it changes channel state. Avoid nesting two channel state locks. */
	b = switch_core_session_locate(grant->recipient);
	if (!b) return result;
	recipient = switch_core_session_get_channel(b);
	recipient_session = switch_core_session_get_id(b);
	switch_mutex_lock(recipient->state_mutex);
	recipient_parked = cb_station_bridge_parked(recipient) && switch_channel_direction(recipient) == SWITCH_CALL_DIRECTION_OUTBOUND;
	switch_mutex_unlock(recipient->state_mutex);
	switch_core_session_rwunlock(b);
	if (!recipient_parked || !(a = switch_core_session_locate(grant->agent))) return result;

	agent = switch_core_session_get_channel(a);
	invite = cb_station_private(agent);
	switch_mutex_lock(agent->state_mutex);
	pthread_mutex_lock(&cb_lock);
	permit = cb_station_bridge_identity(grant);
	if (!permit) goto unlock;
	if (permit->bridge_requested) {
		result = "-ERR station-bridge-used";
		goto unlock;
	}
	if (permit->revoked || !permit->bound || !permit->sent || !permit->recipient_admitted || !permit->recipient_answer_seen ||
		(grant->physical && !cb_station_receipt_audit_live(permit)) ||
		permit->post_clock || permit->no_answer_timer_utc || permit->cancel_utc || !invite || !cb_station_bridge_parked(agent) ||
		strcmp(invite->generation, grant->scope.generation) || strcmp(invite->attempt, grant->scope.attempt) ||
		strcmp(invite->digest, grant->scope.digest)) goto unlock;
	transaction = cb_station_transaction(a, invite);
	if (ppv2_station_join_admission_window(cb_station_ledger, &grant->scope, &transaction,
		grant->original_cutoff, grant->execute_until, &window) != PPV2_STATION_OK) goto unlock;
	if (permit->station_bridge_hold && grant->execute_until - window.utc_us > 4 * CB_SECOND) goto unlock;
	for (i = 0; i < cb_count; i++) {
		if (!strcmp(cb_permits[i].station_bridge_grant, grant->grant)) goto unlock;
		if (grant->physical && (!strcmp(cb_permits[i].station_bridge_request, grant->request) ||
			!strcmp(cb_permits[i].station_bridge_proof, grant->proof))) goto unlock;
	}
	if (grant->setup_until) {
		entry = cb_station_find_control(&grant->scope);
		if (!entry || ppv2_station_join_admission_window(cb_station_ledger, &grant->scope, &transaction,
			grant->original_cutoff, grant->setup_until, &setup) != PPV2_STATION_OK ||
			setup.mono_us >= window.mono_cutoff_us || setup.utc_us >= grant->execute_until ||
			!ppv2_station_media_setup(&entry->media, grant->setup_until, &setup)) goto unlock;
		entry->media_station_session = switch_core_session_get_id(a);
		entry->media_recipient_session = recipient_session;
	}
	if (grant->physical) {
		memcpy(permit->station_bridge_request, grant->request, CB_UUID_SIZE);
		memcpy(permit->station_bridge_proof, grant->proof, STATION_DIGEST_SIZE);
	}
	memcpy(permit->station_bridge_grant, grant->grant, CB_UUID_SIZE);
	permit->station_bridge_armed_utc = window.utc_us;
	permit->station_bridge_armed_mono = window.mono_us;
	permit->station_bridge_utc_cutoff = grant->execute_until;
	permit->station_bridge_mono_cutoff = window.mono_cutoff_us;
	permit->bridge_requested = 1;
	permit->bridge_status = "bridge-queued";
	result = NULL;
unlock:
	pthread_mutex_unlock(&cb_lock);
	switch_mutex_unlock(agent->state_mutex);
	switch_core_session_rwunlock(a);
	if (result) return result;
	/* Never call the UUID executor while holding state_mutex or cb_lock. */
	if (switch_poutine_uuid_bridge(grant->agent, grant->recipient, grant->scope.attempt) == SWITCH_STATUS_SUCCESS) return NULL;
	pthread_mutex_lock(&cb_lock);
	if (!permit->bridge_denial) permit->bridge_denial = "bridge-denied-dispatch";
	permit->bridge_status = permit->bridge_denial;
	pthread_mutex_unlock(&cb_lock);
	return "-ERR station-bridge-dispatch";
}

static void cb_station_bridge_window_control(char *copy, bool physical, bool connected, char *response, size_t response_size)
{
	char *args[CB_STATION_CONNECTED_BRIDGE_ARGS], signed_text[CB_STATION_COMMAND_SIZE];
	unsigned char supplied[CB_DIGEST_SIZE], calculated[EVP_MAX_MD_SIZE], digest[CB_DIGEST_SIZE];
	unsigned int length;
	int count;
	size_t i, used = sizeof("station-v2") - 1;
	size_t argc = connected ? CB_STATION_CONNECTED_BRIDGE_ARGS : physical ? CB_STATION_PHYSICAL_BRIDGE_ARGS : CB_STATION_BRIDGE_ARGS;
	const char *verb = connected ? "bridge-window-physical-connected" : physical ? "bridge-window-physical" : "bridge-window";
	cb_station_bridge_grant grant;
	const char *result = "-ERR station-auth";
	if (!cb_station_bridge_enabled || (physical && !cb_station_receipt_key) || (connected && !cb_station_connected_enabled) ||
		!cb_station_split(copy, args, argc) || strcmp(args[0], verb) ||
		!cb_uuid(args[1]) || strcmp(args[1], switch_core_get_uuid()) || !cb_uuid(args[2]) || strcmp(args[2], cb_station_runtime) ||
		!cb_uuid(args[3]) || !cb_uuid(args[4]) || !cb_decode_digest(args[5], digest) ||
		!cb_uuid(args[6]) || !cb_uuid(args[7]) || !cb_uuid(args[8]) || !cb_uuid(args[9]) ||
		!strcmp(args[8], "00000000-0000-0000-0000-000000000000") || !strcmp(args[9], "00000000-0000-0000-0000-000000000000") ||
		!cb_decode_digest(args[physical ? 11 : 10], digest) || !cb_decode_digest(args[argc - 1], supplied)) goto done;
	grant = (cb_station_bridge_grant){
		.scope = {args[1], args[3], args[4], args[5]}, .agent = args[6], .recipient = args[7], .request = args[8], .grant = args[9],
		.proof = args[physical ? 11 : 10], .original_cutoff = cb_positive_decimal(args[physical ? 14 : 11]),
		.execute_until = cb_positive_decimal(args[physical ? 16 : 12]), .physical = physical,
	};
	if (physical) {
		grant.lease = args[10];
		grant.park_sequence = cb_positive_decimal(args[12]);
		grant.park_raw_utc = cb_positive_decimal(args[13]);
		grant.admission_cutoff = cb_positive_decimal(args[15]);
		if (!cb_uuid(grant.lease) || !strcmp(grant.lease, "00000000-0000-0000-0000-000000000000") ||
			!strcmp(grant.proof, "0000000000000000000000000000000000000000000000000000000000000000") ||
			grant.park_sequence <= 0 || grant.park_raw_utc <= 0 || grant.admission_cutoff <= 0 ||
			grant.admission_cutoff > grant.original_cutoff) goto done;
	}
	if (connected) {
		grant.setup_until = cb_positive_decimal(args[17]);
		if (grant.setup_until < grant.execute_until || grant.setup_until >= grant.original_cutoff) goto done;
	}
	if (grant.execute_until < 1 || grant.original_cutoff < grant.execute_until) goto done;
	memcpy(signed_text, "station-v2", used);
	for (i = 0; i < argc - 1; i++) {
		count = snprintf(signed_text + used, sizeof(signed_text) - used, " %s", args[i]);
		if (count < 0 || (size_t)count >= sizeof(signed_text) - used) goto done;
		used += (size_t)count;
	}
	if (!HMAC(EVP_sha256(), cb_station_bridge_key, sizeof(cb_station_bridge_key),
			(const unsigned char *)signed_text, used, calculated, &length) ||
		length != CB_DIGEST_SIZE || CRYPTO_memcmp(calculated, supplied, CB_DIGEST_SIZE)) goto done;
	result = cb_station_request_window_bridge(&grant);
	if (!result) {
		snprintf(response, response_size, "+OK station-bridge-queued %s", grant.grant);
		return;
	}
done:
	snprintf(response, response_size, "%s", result);
}

/* Called only at the exact native bridge executor's Agent indication. This
 * station needs no SIP renegotiation and must skip generic media/hooks. */
SWITCH_DECLARE(int) switch_poutine_station_bridge_indication(switch_core_session_t *session, const char *recipient, int cleanup)
{
	switch_channel_t *channel;
	cb_station_invite *invite;
	const char *agent;
	cb_permit_t *permit;
	int protected_pair, allowed = 0;
	if (!session || !uuid_valid(recipient) || !switch_core_session_in_thread(session)) return 0;
	channel = switch_core_session_get_channel(session);
	invite = cb_station_private(channel);
	agent = switch_core_session_get_uuid(session);
	if (!invite || !uuid_valid(agent)) return 0;

	pthread_mutex_lock(&cb_lock);
	permit = cb_bridge_pair(agent, recipient, &protected_pair);
	if (permit && (permit->station_join == CB_STATION_JOIN_BRIDGE || cb_station_window_bridge_mode(permit)) &&
		!strcmp(permit->attempt, invite->attempt)) {
		if (cleanup) {
			allowed = permit->station_bridge_indicated && permit->bridge_committed;
			if (allowed) permit->station_bridge_ended = 1;
		} else if (permit->bridge_requested && permit->bridge_scheduled && permit->bridge_entered &&
			!permit->station_bridge_indicated && !permit->bridge_committed && permit->bound && permit->sent &&
			cb_bridge_recipient_ready(permit) && !permit->revoked && cb_bridge_window_live(permit)) {
			permit->station_bridge_indicated = 1;
			allowed = 1;
		}
	}
	pthread_mutex_unlock(&cb_lock);
	return allowed;
}

struct cb_station_end {
	ppv2_station_scope scope;
	const char *station, *recipient, *request;
	int64_t requested_utc, cutoff_utc;
	const char *bridge_grant;
	int64_t bridge_commit_utc;
	const char *media_id, *media_digest;
	int64_t setup_utc, connected_utc;
	switch_size_t recipient_session;
};

/* cb_lock is required. The immutable native pair is ordered; a protected
 * channel cannot acquire a replacement permit or use a stock bridge path. */
static cb_station_control_entry *cb_station_end_identity(const cb_station_end *end, cb_permit_t **permit)
{
	cb_station_control_entry *entry = cb_station_find_control(&end->scope);
	if (!entry || strcmp(entry->channel, end->station)) return NULL;
	*permit = cb_find(end->scope.attempt, 0);
	if (!*permit || !(*permit)->station_bridge_indicated ||
		!(*permit)->bridge_committed || strcmp((*permit)->agent, end->station) ||
		strcmp((*permit)->recipient, end->recipient) || (*permit)->bridge_commit_utc <= 0 ||
		end->requested_utc < (*permit)->bridge_commit_utc) return NULL;
	if (end->bridge_grant) {
		if (!(*permit)->station_bridge_physical || !entry->window_receipt_park_bridge ||
			(*permit)->station_join != CB_STATION_JOIN_ADMISSION_WINDOW_RECEIPT_PARK ||
			strcmp((*permit)->station_bridge_grant, end->bridge_grant) ||
			(*permit)->bridge_commit_utc != end->bridge_commit_utc ||
			end->cutoff_utc > (*permit)->station_receipt_original_cutoff) return NULL;
		if (end->media_id && (!entry->media.promoted || strcmp(entry->media_id, end->media_id) ||
			strcmp(entry->media_digest, end->media_digest) || entry->media.setup_utc_us != end->setup_utc ||
			entry->media.deadline_utc_us != end->connected_utc)) return NULL;
	} else if ((*permit)->station_join != CB_STATION_JOIN_BRIDGE) {
		return NULL;
	}
	return entry;
}

static bool cb_station_end_clock(const cb_station_end *end, int64_t utc, int64_t mono, int64_t mono_cutoff)
{
	return utc >= end->requested_utc && utc < end->cutoff_utc && mono >= 0 && mono < mono_cutoff;
}

/* Anchor the remaining UTC interval to the earlier monotonic sample.
 * A stall around the wall-clock read consumes this interval. */
static int64_t cb_station_end_deadline(const cb_station_end *end, int64_t *commit_utc, int64_t upper_mono_cutoff,
	const ppv2_station_media_lease *media)
{
	int64_t before = cb_time(CLOCK_MONOTONIC);
	int64_t utc = cb_time(CLOCK_REALTIME);
	int64_t after = cb_time(CLOCK_MONOTONIC);
	int64_t remaining, cutoff;
	if (before < 0 || after < before || utc < end->requested_utc || utc >= end->cutoff_utc) return 0;
	if (media && media->setup_utc_us) {
		int64_t media_cutoff;
		if (end->media_id) {
			if (!ppv2_station_media_end_after_setup(media, end->setup_utc, end->connected_utc, utc, before) ||
				!ppv2_station_media_end_after_setup(media, end->setup_utc, end->connected_utc, utc, after)) return 0;
			media_cutoff = media->deadline_mono_us;
		} else {
			if (!ppv2_station_media_end_during_setup(media, utc, after)) return 0;
			media_cutoff = media->setup_mono_us;
		}
		if (media_cutoff < upper_mono_cutoff) upper_mono_cutoff = media_cutoff;
	}
	remaining = end->cutoff_utc - utc;
	if (before > INT64_MAX - remaining) return 0;
	cutoff = before + remaining;
	if (upper_mono_cutoff < cutoff) cutoff = upper_mono_cutoff;
	if (after >= cutoff) return 0;
	*commit_utc = utc;
	return cutoff;
}

static bool cb_station_end_live_bridge(switch_channel_t *channel)
{
	return cb_station_live(channel) && switch_channel_test_flag(channel, CF_ANSWERED) &&
		switch_channel_test_flag(channel, CF_BRIDGED);
}

/* The watchdog owns no channel or ledger locks while asking stock FreeSWITCH
 * to clear the pair. The permit and UUIDs are immutable for this boot. */
static void cb_station_media_hangup(const char *leg, switch_size_t expected, switch_call_direction_t direction)
{
	switch_core_session_t *session = switch_core_session_locate(leg);
	switch_channel_t *channel;
	if (!session) return;
	channel = switch_core_session_get_channel(session);
	if (switch_core_session_get_id(session) == expected && switch_channel_direction(channel) == direction && cb_station_live(channel))
		switch_channel_hangup(channel, SWITCH_CAUSE_NORMAL_CLEARING);
	switch_core_session_rwunlock(session);
}

static void *cb_station_media_watchdog(void *unused)
{
	const struct timespec interval = {0, 10000000};
	struct {
		char station[CB_UUID_SIZE], recipient[CB_UUID_SIZE];
		switch_size_t station_session, recipient_session;
	} retired[CB_CAPACITY];
	size_t i, count;
	int64_t utc, mono;
	(void)unused;
	while (switch_core_running()) {
		count = 0;
		pthread_mutex_lock(&cb_lock);
		utc = cb_time(CLOCK_REALTIME);
		mono = cb_time(CLOCK_MONOTONIC);
		for (i = 0; i < cb_station_control_count; i++) {
			cb_station_control_entry *entry = &cb_station_controls[i];
			cb_permit_t *permit;
			if (!entry->media.setup_utc_us || entry->media_retired) continue;
			permit = cb_find(entry->attempt, 0);
			if (!permit || !permit->bridge_committed || strcmp(permit->agent, entry->channel)) continue;
			if (!permit->revoked && !permit->station_bridge_ended && !ppv2_station_media_expired(&entry->media, utc, mono)) continue;
			entry->media_retired = true;
			permit->revoked = 1;
			retired[count].station_session = entry->media_station_session;
			retired[count].recipient_session = entry->media_recipient_session;
			memcpy(retired[count].station, permit->agent, CB_UUID_SIZE);
			memcpy(retired[count++].recipient, permit->recipient, CB_UUID_SIZE);
		}
		pthread_mutex_unlock(&cb_lock);
		for (i = 0; i < count; i++) {
			cb_station_media_hangup(retired[i].station, retired[i].station_session, SWITCH_CALL_DIRECTION_INBOUND);
			cb_station_media_hangup(retired[i].recipient, retired[i].recipient_session, SWITCH_CALL_DIRECTION_OUTBOUND);
		}
		nanosleep(&interval, NULL);
	}
	return NULL;
}

/* The bridge can reject a frame at the fence even before the watchdog's
 * next scheduling quantum. Both directions read the same immutable lease. */
SWITCH_DECLARE(int) switch_poutine_station_bridge_media_current(const char *first, const char *second)
{
	cb_permit_t *permit;
	size_t i;
	int protected, allowed = 1;
	if (!cb_station_connected_enabled) return 1;
	pthread_mutex_lock(&cb_lock);
	permit = cb_bridge_pair(first, second, &protected);
	if (!permit && protected) permit = cb_bridge_pair(second, first, &protected);
	for (i = 0; permit && i < cb_station_control_count; i++) {
		cb_station_control_entry *entry = &cb_station_controls[i];
		if (!entry->media.setup_utc_us || strcmp(entry->attempt, permit->attempt) || strcmp(entry->channel, permit->agent)) continue;
		if (ppv2_station_media_expired(&entry->media, cb_time(CLOCK_REALTIME), cb_time(CLOCK_MONOTONIC))) permit->revoked = 1;
		allowed = !permit->revoked && !permit->station_bridge_ended && !entry->media_retired;
		break;
	}
	pthread_mutex_unlock(&cb_lock);
	return allowed;
}

static bool cb_station_activate_connected(const cb_station_end *identity, const char *lease, const char *digest,
	int64_t setup_utc, int64_t connected_utc)
{
	switch_core_session_t *session;
	switch_channel_t *channel;
	cb_station_control_entry *entry;
	cb_permit_t *permit;
	cb_station_invite *invite;
	ppv2_station_transaction transaction;
	ppv2_station_join_window window;
	switch_size_t recipient_session;
	bool allowed;
	size_t i;

	/* Never nest session locks. The first terminal path revokes the permit
	 * before releasing the channel, including between these two checks. */
	session = switch_core_session_locate(identity->recipient);
	if (!session) return false;
	channel = switch_core_session_get_channel(session);
	recipient_session = switch_core_session_get_id(session);
	allowed = switch_channel_direction(channel) == SWITCH_CALL_DIRECTION_OUTBOUND && cb_station_end_live_bridge(channel);
	switch_core_session_rwunlock(session);
	if (!allowed || !(session = switch_core_session_locate(identity->station))) return false;
	channel = switch_core_session_get_channel(session);
	switch_mutex_lock(channel->state_mutex);
	pthread_mutex_lock(&cb_lock);
	allowed = false;
	entry = cb_station_end_identity(identity, &permit);
	if (!entry || entry->media_retired || entry->media.promoted || entry->media.setup_utc_us != setup_utc ||
		entry->end_request[0] || permit->revoked || permit->station_bridge_ended ||
		entry->media_station_session != switch_core_session_get_id(session) || entry->media_recipient_session != recipient_session ||
		switch_channel_direction(channel) != SWITCH_CALL_DIRECTION_INBOUND || !cb_station_end_live_bridge(channel)) goto done;
	if (ppv2_station_media_expired(&entry->media, cb_time(CLOCK_REALTIME), cb_time(CLOCK_MONOTONIC))) {
		permit->revoked = 1;
		goto done;
	}
	invite = cb_station_private(channel);
	if (!invite || strcmp(invite->generation, identity->scope.generation) || strcmp(invite->attempt, identity->scope.attempt) ||
		strcmp(invite->digest, identity->scope.digest)) goto done;
	for (i = 0; i < cb_station_control_count; i++) {
		if (!strcmp(cb_station_controls[i].media_id, lease)) goto done;
	}
	transaction = cb_station_transaction(session, invite);
	if (ppv2_station_join_admission_window(cb_station_ledger, &identity->scope, &transaction,
		permit->station_receipt_original_cutoff, connected_utc, &window) != PPV2_STATION_OK) goto done;
	if (ppv2_station_media_expired(&entry->media, window.utc_us, window.mono_us)) {
		permit->revoked = 1;
		goto done;
	}
	if (!ppv2_station_media_promote(&entry->media, connected_utc, &window)) goto done;
	memcpy(entry->media_id, lease, sizeof(entry->media_id));
	memcpy(entry->media_digest, digest, sizeof(entry->media_digest));
	allowed = true;
done:
	pthread_mutex_unlock(&cb_lock);
	switch_mutex_unlock(channel->state_mutex);
	switch_core_session_rwunlock(session);
	return allowed;
}

static void cb_station_connected_control(char *copy, char *response, size_t response_size)
{
	char *args[CB_STATION_CONNECTED_ARGS], signed_text[CB_STATION_COMMAND_SIZE];
	unsigned char supplied[CB_DIGEST_SIZE], calculated[EVP_MAX_MD_SIZE], digest[CB_DIGEST_SIZE];
	unsigned int length;
	size_t i, used = sizeof("station-v2") - 1;
	int count;
	int64_t commit, setup_utc, connected_utc;
	cb_station_end identity;
	if (!cb_station_connected_enabled || !cb_station_split(copy, args, CB_STATION_CONNECTED_ARGS) ||
		strcmp(args[0], "connected-media-physical") || !cb_uuid(args[1]) || strcmp(args[1], switch_core_get_uuid()) ||
		!cb_uuid(args[2]) || strcmp(args[2], cb_station_runtime) || !cb_uuid(args[3]) || !cb_uuid(args[4]) ||
		!cb_decode_digest(args[5], digest) || !cb_uuid(args[6]) || !cb_uuid(args[7]) || !cb_uuid(args[8]) ||
		!cb_uuid(args[10]) || !strcmp(args[10], "00000000-0000-0000-0000-000000000000") ||
		!cb_decode_digest(args[11], digest) || !strcmp(args[11], "0000000000000000000000000000000000000000000000000000000000000000") ||
		!cb_decode_digest(args[14], supplied)) goto denied;
	commit = cb_positive_decimal(args[9]);
	setup_utc = cb_positive_decimal(args[12]);
	connected_utc = cb_positive_decimal(args[13]);
	if (commit <= 0 || setup_utc <= commit || connected_utc <= setup_utc) goto denied;
	memcpy(signed_text, "station-v2", used);
	for (i = 0; i < CB_STATION_CONNECTED_ARGS - 1; i++) {
		count = snprintf(signed_text + used, sizeof(signed_text) - used, " %s", args[i]);
		if (count < 0 || (size_t)count >= sizeof(signed_text) - used) goto denied;
		used += (size_t)count;
	}
	if (!HMAC(EVP_sha256(), cb_station_connected_key, sizeof(cb_station_connected_key),
			(const unsigned char *)signed_text, used, calculated, &length) || length != CB_DIGEST_SIZE ||
		CRYPTO_memcmp(calculated, supplied, CB_DIGEST_SIZE)) goto denied;
	identity = (cb_station_end){.scope = {args[1], args[3], args[4], args[5]}, .station = args[6], .recipient = args[7],
		.bridge_grant = args[8], .bridge_commit_utc = commit, .requested_utc = commit, .cutoff_utc = connected_utc};
	if (!cb_station_activate_connected(&identity, args[10], args[11], setup_utc, connected_utc)) goto denied;
	snprintf(response, response_size, "+OK station-connected %s", args[10]);
	return;
denied:
	snprintf(response, response_size, "-ERR station-connected-denied");
}

/* cb_lock is required. Read the accepted record before live checks because
 * its original command may have completed both leg teardown. */
static const char *cb_station_end_replay(const cb_station_end *end, const cb_station_control_entry *entry,
	int64_t utc, int64_t mono, int64_t *commit_utc)
{
	if (!entry->end_request[0]) return NULL;
	if (strcmp(entry->end_request, end->request) || entry->end_requested_utc != end->requested_utc ||
		entry->end_cutoff_utc != end->cutoff_utc || entry->end_connected != (end->media_id != NULL))
		return end->bridge_grant ? "-ERR station-end-unavailable" : "-ERR station-end-used";
	if (end->bridge_grant) return "+OK station-end-replayed";
	if (!cb_station_end_clock(end, utc, mono, entry->end_cutoff_mono)) return "-ERR station-end-expired";
	*commit_utc = entry->end_commit_utc;
	return "+OK station-end-replayed";
}

static const char *cb_station_end_after_terminal(const cb_station_end *end, int64_t *commit_utc)
{
	cb_station_control_entry *entry;
	cb_permit_t *permit;
	const char *answer = NULL;
	int64_t utc, mono;
	pthread_mutex_lock(&cb_lock);
	entry = cb_station_end_identity(end, &permit);
	if (entry) {
		utc = cb_time(CLOCK_REALTIME);
		mono = cb_time(CLOCK_MONOTONIC);
		answer = cb_station_end_replay(end, entry, utc, mono, commit_utc);
	}
	pthread_mutex_unlock(&cb_lock);
	return answer ? answer : end->bridge_grant ? "-ERR station-end-unavailable" : "-ERR station-end-terminal";
}

/* The original A state lock is held by the first stock Hangup path. A/B
 * terminal and bridge cleanup are serialized by cb_lock, so neither a used
 * decision nor a competing stock terminal can trigger a second effect. */
static int cb_station_physical_end_first(switch_channel_t *channel, const cb_station_end *end, int64_t *commit_utc)
{
	const char *uuid = switch_core_session_get_uuid(channel->session);
	cb_station_control_entry *entry;
	cb_permit_t *permit;
	ppv2_station_snapshot snapshot;
	int64_t commit = 0, mono_cutoff;
	size_t i;
	int won = 0;
	if (!end->bridge_grant || !uuid || strcmp(uuid, end->station) ||
		switch_channel_direction(channel) != SWITCH_CALL_DIRECTION_INBOUND || !cb_station_end_live_bridge(channel))
		return 0;

	pthread_mutex_lock(&cb_lock);
	entry = cb_station_end_identity(end, &permit);
	if (!entry || entry->end_request[0] || permit->revoked || permit->station_bridge_ended ||
		(entry->media.setup_utc_us && (entry->media_retired ||
			entry->media_station_session != switch_core_session_get_id(channel->session) ||
			entry->media_recipient_session != end->recipient_session)) ||
		!cb_station_end_live_bridge(channel) ||
		!cb_station_receipt_audit_live(permit) ||
		ppv2_station_evidence(cb_station_ledger, &end->scope, &snapshot) != PPV2_STATION_OK ||
		snapshot.state != PPV2_STATION_STATE_COMMITTED) goto done;
	for (i = 0; i < cb_station_control_count; i++) {
		if (!strcmp(cb_station_controls[i].end_request, end->request)) goto done;
	}
	mono_cutoff = cb_station_end_deadline(end, &commit, permit->station_receipt_original_mono_cutoff, &entry->media);
	if (!mono_cutoff) goto done;

	memcpy(entry->end_request, end->request, sizeof(entry->end_request));
	entry->end_requested_utc = end->requested_utc;
	entry->end_cutoff_utc = end->cutoff_utc;
	entry->end_cutoff_mono = mono_cutoff;
	entry->end_commit_utc = *commit_utc = commit;
	entry->end_connected = end->media_id != NULL;
	permit->revoked = 1;
	cb_station_native_terminal(uuid);
	channel->opaque_flags |= OCF_HANGUP;
	won = 1;
done:
	pthread_mutex_unlock(&cb_lock);
	return won;
}

static const char *cb_station_stop_pair(const cb_station_end *end, int64_t *commit_utc)
{
	cb_station_control_entry *entry;
	cb_permit_t *permit;
	cb_station_invite *invite;
	ppv2_station_snapshot snapshot;
	switch_core_session_t *session;
	switch_channel_t *channel;
	int64_t utc, mono, local_cutoff = 0;
	bool recipient_live, station_live;
	const char *answer = "-ERR station-end-identity";

	pthread_mutex_lock(&cb_lock);
	entry = cb_station_end_identity(end, &permit);
	utc = cb_time(CLOCK_REALTIME);
	mono = cb_time(CLOCK_MONOTONIC);
	if (entry) {
		answer = cb_station_end_replay(end, entry, utc, mono, commit_utc);
		if (!answer && !cb_station_end_clock(end, utc, mono, INT64_MAX)) answer = "-ERR station-end-expired";
	}
	pthread_mutex_unlock(&cb_lock);
	if (answer) return answer;

	/* Inspect B and release its session pin before taking A's. On either leg,
	 * native hangup revokes this permit under cb_lock before changing state. */
	session = switch_core_session_locate(end->recipient);
	if (!session) return cb_station_end_after_terminal(end, commit_utc);
	channel = switch_core_session_get_channel(session);
	switch_mutex_lock(channel->state_mutex);
	recipient_live = cb_station_end_live_bridge(channel);
	switch_mutex_unlock(channel->state_mutex);
	switch_core_session_rwunlock(session);
	if (!recipient_live || !(session = switch_core_session_locate(end->station)))
		return cb_station_end_after_terminal(end, commit_utc);

	channel = switch_core_session_get_channel(session);
	invite = cb_station_private(channel);
	switch_mutex_lock(channel->state_mutex);
	station_live = cb_station_end_live_bridge(channel);
	pthread_mutex_lock(&cb_lock);
	entry = cb_station_end_identity(end, &permit);
	utc = cb_time(CLOCK_REALTIME);
	mono = cb_time(CLOCK_MONOTONIC);
	answer = "-ERR station-end-identity";
	if (entry) {
		answer = cb_station_end_replay(end, entry, utc, mono, commit_utc);
		if (answer) goto unlock;
		answer = "-ERR station-end-terminal";
		if (permit->revoked || permit->station_bridge_ended || !invite || !station_live ||
			strcmp(invite->generation, end->scope.generation) ||
			strcmp(invite->attempt, end->scope.attempt) || strcmp(invite->digest, end->scope.digest) ||
			ppv2_station_evidence(cb_station_ledger, &end->scope, &snapshot) != PPV2_STATION_OK ||
			snapshot.state != PPV2_STATION_STATE_COMMITTED) goto unlock;

		local_cutoff = cb_station_end_deadline(end, commit_utc, INT64_MAX, NULL);
		if (!local_cutoff) {
			answer = "-ERR station-end-expired";
			goto unlock;
		}
		memcpy(entry->end_request, end->request, sizeof(entry->end_request));
		entry->end_requested_utc = end->requested_utc;
		entry->end_cutoff_utc = end->cutoff_utc;
		entry->end_cutoff_mono = local_cutoff;
		entry->end_commit_utc = *commit_utc;
		answer = "+OK station-end-committed";
	}
unlock:
	pthread_mutex_unlock(&cb_lock);
	switch_mutex_unlock(channel->state_mutex);

	/* A remains pinned and cannot be re-paired. Only the winner may initiate
	 * its stock hangup. The exact bridge's existing exit handles B. No hangup,
	 * media, hook, or signalling call runs under the native permit lock. */
	if (local_cutoff) {
		utc = cb_time(CLOCK_REALTIME);
		mono = cb_time(CLOCK_MONOTONIC);
		if (cb_station_end_clock(end, utc, mono, local_cutoff))
			switch_channel_hangup(channel, SWITCH_CAUSE_NORMAL_CLEARING);
	}
	switch_core_session_rwunlock(session);
	return answer;
}

static void cb_station_end_control(char *command, char *response, size_t response_size)
{
	char *args[CB_STATION_END_ARGS], signed_text[CB_STATION_COMMAND_SIZE];
	unsigned char provided[CB_DIGEST_SIZE], generated[EVP_MAX_MD_SIZE], digest[CB_DIGEST_SIZE];
	unsigned int generated_length;
	cb_station_end end;
	int64_t commit_utc = 0;
	int count;
	const char *answer = "-ERR station-auth";
	if (!cb_station_split(command, args, CB_STATION_END_ARGS) || strcmp(args[0], "end") ||
		!uuid_valid(args[1]) || strcmp(args[1], switch_core_get_uuid()) || !uuid_valid(args[2]) ||
		strcmp(args[2], cb_station_runtime) || !uuid_valid(args[3]) || !uuid_valid(args[4]) ||
		!cb_decode_digest(args[5], digest) || !uuid_valid(args[6]) || !uuid_valid(args[7]) ||
		!uuid_valid(args[8]) || !cb_decode_digest(args[11], provided)) goto done;
	end = (cb_station_end){ .scope = {args[1], args[3], args[4], args[5]}, .station = args[6],
		.recipient = args[7], .request = args[8], .requested_utc = cb_positive_decimal(args[9]), .cutoff_utc = cb_positive_decimal(args[10]) };
	if (end.requested_utc <= 0 || end.cutoff_utc <= end.requested_utc ||
		end.cutoff_utc - end.requested_utc != CB_STATION_END_WINDOW) goto done;
	count = snprintf(signed_text, sizeof(signed_text), "station-v2 end %s %s %s %s %s %s %s %s %s %s",
		args[1], args[2], args[3], args[4], args[5], args[6], args[7], args[8], args[9], args[10]);
	if (count < 0 || (size_t)count >= sizeof(signed_text) ||
		!HMAC(EVP_sha256(), cb_station_signing_key, sizeof(cb_station_signing_key),
			(const unsigned char *)signed_text, (size_t)count, generated, &generated_length) ||
		generated_length != CB_DIGEST_SIZE || CRYPTO_memcmp(generated, provided, CB_DIGEST_SIZE)) goto done;
	answer = cb_station_stop_pair(&end, &commit_utc);
	if (commit_utc > 0) {
		snprintf(response, response_size, "%s %s %" PRId64, answer, end.request, commit_utc);
		return;
	}
done:
	snprintf(response, response_size, "%s", answer);
}

static const char *cb_station_stop_physical_pair(const cb_station_end *end, int64_t *commit_utc)
{
	cb_station_control_entry *entry;
	cb_permit_t *permit;
	switch_core_session_t *session;
	switch_channel_t *channel;
	cb_station_invite *invite;
	const char *answer = "-ERR station-end-unavailable";
	bool recipient_live;
	int64_t utc, mono;
	cb_station_end observed = *end;

	pthread_mutex_lock(&cb_lock);
	entry = cb_station_end_identity(end, &permit);
	if (entry) {
		utc = cb_time(CLOCK_REALTIME);
		mono = cb_time(CLOCK_MONOTONIC);
		answer = cb_station_end_replay(end, entry, utc, mono, commit_utc);
		if (!answer && !cb_station_end_clock(end, utc, mono, permit->station_receipt_original_mono_cutoff))
			answer = "-ERR station-end-expired";
		if (!answer && (permit->revoked || permit->station_bridge_ended)) answer = "-ERR station-end-unavailable";
	}
	pthread_mutex_unlock(&cb_lock);
	if (answer) return answer;

	session = switch_core_session_locate(end->recipient);
	if (!session) return cb_station_end_after_terminal(end, commit_utc);
	channel = switch_core_session_get_channel(session);
	switch_mutex_lock(channel->state_mutex);
	observed.recipient_session = switch_core_session_get_id(session);
	recipient_live = cb_station_end_live_bridge(channel) && switch_channel_direction(channel) == SWITCH_CALL_DIRECTION_OUTBOUND;
	switch_mutex_unlock(channel->state_mutex);
	switch_core_session_rwunlock(session);
	if (!recipient_live || !(session = switch_core_session_locate(end->station)))
		return cb_station_end_after_terminal(end, commit_utc);

	channel = switch_core_session_get_channel(session);
	invite = cb_station_private(channel);
	if (invite && !strcmp(invite->generation, end->scope.generation) && !strcmp(invite->attempt, end->scope.attempt) &&
		!strcmp(invite->digest, end->scope.digest)) {
		/* The existing native bridge exit tears down B after the exact
		 * Agent's ordinary hangup starts. The exclusive native first hook
		 * verifies the whole pair again before setting its terminal flag. */
		(void)poutine_channel_perform_hangup(channel, __FILE__, __func__, __LINE__,
			SWITCH_CAUSE_NORMAL_CLEARING, 0, NULL, &observed, commit_utc);
	}
	switch_core_session_rwunlock(session);
	if (*commit_utc > 0) return "+OK station-end-committed";
	answer = cb_station_end_after_terminal(end, commit_utc);
	if (!strcmp(answer, "-ERR station-end-unavailable") && cb_time(CLOCK_REALTIME) >= end->cutoff_utc)
		return "-ERR station-end-expired";
	return answer;
}

static void cb_station_physical_end_control(char *command, bool connected, char *response, size_t response_size)
{
	char *args[CB_STATION_CONNECTED_END_ARGS], signed_text[CB_STATION_COMMAND_SIZE];
	unsigned char provided[CB_DIGEST_SIZE], generated[EVP_MAX_MD_SIZE], digest[CB_DIGEST_SIZE];
	unsigned int generated_length;
	const char *answer = "-ERR station-auth";
	const char *zero_uuid = "00000000-0000-0000-0000-000000000000";
	const char *verb = connected ? "end-physical-connected" : "end-physical";
	size_t argc = connected ? CB_STATION_CONNECTED_END_ARGS : CB_STATION_PHYSICAL_END_ARGS;
	size_t i, used = sizeof("station-v2") - 1;
	cb_station_end end;
	int count;
	int64_t commit_utc = 0;

	if (!cb_station_physical_end_enabled || (connected && !cb_station_connected_enabled) ||
		!cb_station_split(command, args, argc) || strcmp(args[0], verb) ||
		!cb_uuid(args[1]) || strcmp(args[1], switch_core_get_uuid()) || !cb_uuid(args[2]) || strcmp(args[2], cb_station_runtime) ||
		!cb_uuid(args[3]) || !cb_uuid(args[4]) || !cb_decode_digest(args[5], digest) || !cb_uuid(args[6]) || !cb_uuid(args[7]) ||
		!cb_uuid(args[8]) || !strcmp(args[8], zero_uuid) || !cb_uuid(args[10]) || !strcmp(args[10], zero_uuid) ||
		!cb_decode_digest(args[argc - 1], provided)) goto done;
	end = (cb_station_end){ .scope = {args[1], args[3], args[4], args[5]}, .station = args[6], .recipient = args[7],
		.request = args[10], .requested_utc = cb_positive_decimal(args[11]), .cutoff_utc = cb_positive_decimal(args[12]),
		.bridge_grant = args[8], .bridge_commit_utc = cb_positive_decimal(args[9]) };
	if (end.bridge_commit_utc <= 0 || end.requested_utc < end.bridge_commit_utc ||
		end.cutoff_utc <= end.requested_utc || end.cutoff_utc - end.requested_utc > CB_STATION_END_WINDOW) goto done;
	if (connected) {
		if (!cb_uuid(args[13]) || !strcmp(args[13], zero_uuid) || !cb_decode_digest(args[14], digest) ||
			!strcmp(args[14], "0000000000000000000000000000000000000000000000000000000000000000")) goto done;
		end.media_id = args[13];
		end.media_digest = args[14];
		end.setup_utc = cb_positive_decimal(args[15]);
		end.connected_utc = cb_positive_decimal(args[16]);
		if (end.setup_utc <= end.bridge_commit_utc || end.requested_utc < end.setup_utc ||
			end.cutoff_utc > end.connected_utc) goto done;
	}
	memcpy(signed_text, "station-v2", used);
	for (i = 0; i < argc - 1; i++) {
		count = snprintf(signed_text + used, sizeof(signed_text) - used, " %s", args[i]);
		if (count < 0 || (size_t)count >= sizeof(signed_text) - used) goto done;
		used += (size_t)count;
	}
	if (!HMAC(EVP_sha256(), cb_station_physical_end_key, sizeof(cb_station_physical_end_key),
		(const unsigned char *)signed_text, used, generated, &generated_length) ||
		generated_length != CB_DIGEST_SIZE || CRYPTO_memcmp(generated, provided, CB_DIGEST_SIZE)) goto done;
	answer = cb_station_stop_physical_pair(&end, &commit_utc);
	if (commit_utc > 0) {
		snprintf(response, response_size, "%s %s %" PRId64, answer, end.request, commit_utc);
		return;
	}
done:
	snprintf(response, response_size, "%s", answer);
}

static void cb_station_no_answer_control(char *command, char *response, size_t response_size)
{
	char *args[CB_STATION_ARGS], signed_text[CB_STATION_COMMAND_SIZE];
	unsigned char provided[CB_DIGEST_SIZE], generated[EVP_MAX_MD_SIZE], digest[CB_DIGEST_SIZE];
	unsigned int generated_length;
	ppv2_station_scope scope;
	cb_station_control_entry *entry;
	cb_permit_t *permit;
	int count;
	int64_t timer = 0, seq = 0, utc = 0;
	const char *answer = "-ERR station-auth";
	if (!cb_station_split(command, args, CB_STATION_ARGS) || strcmp(args[0], "no-answer") ||
		!uuid_valid(args[1]) || strcmp(args[1], switch_core_get_uuid()) || !uuid_valid(args[2]) ||
		strcmp(args[2], cb_station_runtime) || !uuid_valid(args[3]) || !uuid_valid(args[4]) ||
		!cb_decode_digest(args[5], digest) || !uuid_valid(args[6]) || !uuid_valid(args[7]) ||
		!cb_decode_digest(args[8], provided)) goto done;
	count = snprintf(signed_text, sizeof(signed_text), "station-v2 no-answer %s %s %s %s %s %s %s",
		args[1], args[2], args[3], args[4], args[5], args[6], args[7]);
	if (count < 0 || (size_t)count >= sizeof(signed_text) ||
		!HMAC(EVP_sha256(), cb_station_signing_key, sizeof(cb_station_signing_key),
			(const unsigned char *)signed_text, (size_t)count, generated, &generated_length) ||
		generated_length != CB_DIGEST_SIZE || CRYPTO_memcmp(generated, provided, CB_DIGEST_SIZE)) goto done;

	scope = (ppv2_station_scope){args[1], args[3], args[4], args[5]};
	pthread_mutex_lock(&cb_lock);
	entry = cb_station_find_control(&scope);
	permit = cb_find(scope.attempt, 0);
	if (entry && permit && permit->station_join == CB_STATION_JOIN_BRIDGE && !strcmp(entry->channel, args[6]) &&
		!strcmp(permit->agent, args[6]) && !strcmp(permit->recipient, args[7])) {
		timer = permit->no_answer_timer_utc;
		seq = permit->no_answer_sequence;
		utc = permit->no_answer_event_utc;
	}
	pthread_mutex_unlock(&cb_lock);
	if (timer > 0 && seq > 0 && utc > 0) {
		snprintf(response, response_size, "+OK station-no-answer %" PRId64 " %" PRId64 " %" PRId64, timer, seq, utc);
		return;
	}
	answer = "-ERR station-no-answer-unconfirmed";
done:
	snprintf(response, response_size, "%s", answer);
}

static void cb_station_physical_no_answer_control(char *command, char *response, size_t response_size)
{
	char *args[CB_STATION_WINDOW_ARGS], signed_text[CB_STATION_COMMAND_SIZE];
	unsigned char provided[CB_DIGEST_SIZE], generated[EVP_MAX_MD_SIZE], digest[CB_DIGEST_SIZE];
	unsigned int generated_length;
	ppv2_station_scope scope;
	cb_station_control_entry *entry;
	cb_permit_t *permit;
	int count;
	const char *answer = "-ERR station-auth";
	if (!cb_station_split(command, args, CB_STATION_WINDOW_ARGS) || strcmp(args[0], "physical-no-answer") ||
		!uuid_valid(args[1]) || strcmp(args[1], switch_core_get_uuid()) || !uuid_valid(args[2]) ||
		strcmp(args[2], cb_station_runtime) || !uuid_valid(args[3]) || !uuid_valid(args[4]) ||
		!cb_decode_digest(args[5], digest) || !uuid_valid(args[6]) || !uuid_valid(args[7]) ||
		!uuid_valid(args[8]) || !cb_decode_digest(args[9], provided)) goto done;
	count = snprintf(signed_text, sizeof(signed_text), "station-v2 physical-no-answer %s %s %s %s %s %s %s %s",
		args[1], args[2], args[3], args[4], args[5], args[6], args[7], args[8]);
	if (count < 0 || (size_t)count >= sizeof(signed_text) ||
		!HMAC(EVP_sha256(), cb_station_signing_key, sizeof(cb_station_signing_key),
			(const unsigned char *)signed_text, (size_t)count, generated, &generated_length) ||
		generated_length != CB_DIGEST_SIZE || CRYPTO_memcmp(generated, provided, CB_DIGEST_SIZE)) goto done;
	scope = (ppv2_station_scope){args[1], args[3], args[4], args[5]};
	pthread_mutex_lock(&cb_lock);
	entry = cb_station_find_control(&scope);
	permit = cb_find(scope.attempt, 0);
	if (entry && permit && permit->station_bridge_physical && !strcmp(entry->channel, args[6]) &&
		!strcmp(permit->agent, args[6]) && !strcmp(permit->recipient, args[7]) &&
		!strcmp(permit->station_bridge_lease, args[8]) && permit->ring_timer_mono > 0 &&
		permit->no_answer_sequence > 0 && permit->no_answer_event_utc > 0) {
		snprintf(response, response_size, "+OK station-physical-no-answer "
			"%" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %s %u",
			permit->ring_progress_utc, permit->ring_progress_mono, permit->no_answer_timer_utc,
			permit->ring_timer_mono, permit->no_answer_sequence, permit->no_answer_event_utc,
			permit->branch, permit->cseq);
		pthread_mutex_unlock(&cb_lock);
		return;
	}
	pthread_mutex_unlock(&cb_lock);
	answer = "-ERR station-physical-no-answer-unconfirmed";
done:
	snprintf(response, response_size, "%s", answer);
}

static void cb_station_cancel_control(char *command, char *response, size_t response_size)
{
	char *args[CB_STATION_CANCEL_ARGS], signed_text[CB_STATION_COMMAND_SIZE];
	unsigned char provided[CB_DIGEST_SIZE], generated[EVP_MAX_MD_SIZE], digest[CB_DIGEST_SIZE];
	unsigned int generated_length;
	cb_station_cancel cancel;
	cb_permit_t *permit;
	switch_core_session_t *session;
	int count;
	bool observing;
	int64_t commit = 0, seq = 0, utc = 0;
	const char *answer = "-ERR station-auth";
	if (!cb_station_split(command, args, CB_STATION_CANCEL_ARGS)) goto done;
	observing = !strcmp(args[0], "cancel-unbridged-status");
	if ((!observing && strcmp(args[0], "cancel-unbridged")) || !uuid_valid(args[1]) ||
		strcmp(args[1], switch_core_get_uuid()) || !uuid_valid(args[2]) || strcmp(args[2], cb_station_runtime) ||
		!uuid_valid(args[3]) || !uuid_valid(args[4]) || !cb_decode_digest(args[5], digest) ||
		!uuid_valid(args[6]) || !uuid_valid(args[7]) || !uuid_valid(args[8]) || !cb_decode_digest(args[10], provided)) goto done;
	cancel = (cb_station_cancel){ {args[1], args[3], args[4], args[5]}, args[6], args[7], args[8], cb_positive_decimal(args[9]) };
	if (cancel.cutoff <= 0) goto done;
	count = snprintf(signed_text, sizeof(signed_text), "station-v2 %s %s %s %s %s %s %s %s %s %s",
		args[0], args[1], args[2], args[3], args[4], args[5], args[6], args[7], args[8], args[9]);
	if (count < 0 || (size_t)count >= sizeof(signed_text) ||
		!HMAC(EVP_sha256(), cb_station_signing_key, sizeof(cb_station_signing_key),
			(const unsigned char *)signed_text, (size_t)count, generated, &generated_length) ||
		generated_length != CB_DIGEST_SIZE || CRYPTO_memcmp(generated, provided, CB_DIGEST_SIZE)) goto done;

	answer = "-ERR station-cancel-unconfirmed";
	if (observing) {
		pthread_mutex_lock(&cb_lock);
		permit = cb_station_cancel_permit(&cancel);
		if (permit && permit->cancel_utc > 0 && !strcmp(permit->cancel_request, cancel.request)) {
			commit = permit->cancel_utc;
			seq = permit->cancel_sequence;
			utc = permit->cancel_event_utc;
		}
		pthread_mutex_unlock(&cb_lock);
		if (commit > 0 && seq > 0 && utc > 0) {
			snprintf(response, response_size, "+OK station-cancel-unbridged %s %" PRId64 " %" PRId64 " %" PRId64,
				cancel.request, commit, seq, utc);
			return;
		}
	} else if ((session = switch_core_session_locate(cancel.recipient))) {
		if (!switch_poutine_station_protected(session)) {
			(void)poutine_channel_perform_hangup(switch_core_session_get_channel(session), __FILE__, __func__, __LINE__,
				SWITCH_CAUSE_ORIGINATOR_CANCEL, 0, &cancel, NULL, &commit);
		}
		switch_core_session_rwunlock(session);
		if (commit > 0) {
			snprintf(response, response_size, "+OK station-cancel-unbridged %s %" PRId64, cancel.request, commit);
			return;
		}
	}
done:
	snprintf(response, response_size, "%s", answer);
}

SWITCH_DECLARE(void) switch_poutine_station_control(const char *command, char *response, size_t response_size)
{
	char copy[CB_STATION_COMMAND_SIZE], signed_text[CB_STATION_COMMAND_SIZE];
	char *args[CB_STATION_PHYSICAL_JOIN_ARGS];
	unsigned char provided[CB_DIGEST_SIZE], generated[EVP_MAX_MD_SIZE], digest[CB_DIGEST_SIZE];
	const char *verb, *boot, *runtime, *generation, *mode, *answer = "-ERR station-auth";
	const char *lease = NULL;
	unsigned int generated_length;
	ppv2_station_scope scope;
	ppv2_station_snapshot snapshot;
	cb_station_control_entry *entry;
	enum ppv2_station_result result = PPV2_STATION_INVALID;
	int count, join_mode = 0;
	int64_t cutoff = 0, effective_cutoff = 0;
	int64_t ring_ready = 0, ring_ready_mono = 0;
	static const char ring_mode[] = "ready-windowed-receipt-park-bridge-ringing-";
	bool opening, retiring, arming, releasing, revoking, observing, windowed, physical_join, window_send_hold = false;
	bool window_bridge = false, window_bridge_hold = false, window_receipt = false, window_receipt_park = false;
	bool window_receipt_park_bridge = false;
	if (!response || !response_size) return;
	if (!command || strnlen(command, sizeof(copy)) == sizeof(copy) ||
		pthread_once(&cb_station_init_once, cb_station_initialize) || !cb_station_ledger) goto done;
	memcpy(copy, command, strlen(command) + 1);
	if (!strncmp(copy, "recipient-admit-receipt ", sizeof("recipient-admit-receipt ") - 1)) {
		cb_station_recipient_admission_control(copy, false, response, response_size);
		return;
	}
	if (!strncmp(copy, "recipient-admission-status ", sizeof("recipient-admission-status ") - 1)) {
		cb_station_recipient_admission_control(copy, true, response, response_size);
		return;
	}
	if (!strncmp(copy, "bridge-window-physical ", sizeof("bridge-window-physical ") - 1)) {
		cb_station_bridge_window_control(copy, true, false, response, response_size);
		return;
	}
	if (!strncmp(copy, "bridge-window-physical-connected ", sizeof("bridge-window-physical-connected ") - 1)) {
		cb_station_bridge_window_control(copy, true, true, response, response_size);
		return;
	}
	if (!strncmp(copy, "connected-media-physical ", sizeof("connected-media-physical ") - 1)) {
		cb_station_connected_control(copy, response, response_size);
		return;
	}
	if (!strncmp(copy, "bridge-window ", sizeof("bridge-window ") - 1)) {
		cb_station_bridge_window_control(copy, false, false, response, response_size);
		return;
	}
	if (!strncmp(copy, "end-physical ", sizeof("end-physical ") - 1)) {
		cb_station_physical_end_control(copy, false, response, response_size);
		return;
	}
	if (!strncmp(copy, "end-physical-connected ", sizeof("end-physical-connected ") - 1)) {
		cb_station_physical_end_control(copy, true, response, response_size);
		return;
	}
	if (!strncmp(copy, "end ", 4)) {
		cb_station_end_control(copy, response, response_size);
		return;
	}
	if (!strncmp(copy, "no-answer ", 10)) {
		cb_station_no_answer_control(copy, response, response_size);
		return;
	}
	if (!strncmp(copy, "physical-no-answer ", sizeof("physical-no-answer ") - 1)) {
		cb_station_physical_no_answer_control(copy, response, response_size);
		return;
	}
	if (!strncmp(copy, "cancel-unbridged ", sizeof("cancel-unbridged ") - 1) ||
		!strncmp(copy, "cancel-unbridged-status ", sizeof("cancel-unbridged-status ") - 1)) {
		cb_station_cancel_control(copy, response, response_size);
		return;
	}
	physical_join = !strncmp(copy, "join-admission-window-physical ", sizeof("join-admission-window-physical ") - 1);
	windowed = physical_join || !strncmp(copy, "join-admission-window ", sizeof("join-admission-window ") - 1);
	if (!cb_station_split(copy, args, physical_join ? CB_STATION_PHYSICAL_JOIN_ARGS :
		windowed ? CB_STATION_WINDOW_ARGS : CB_STATION_ARGS)) goto done;
	verb = args[0]; boot = args[1]; runtime = args[2]; generation = args[3]; mode = args[windowed ? 8 : 7];
	opening = !strcmp(verb, "open"); retiring = !strcmp(verb, "retire"); arming = !strcmp(verb, "arm");
	releasing = !strcmp(verb, "release"); revoking = !strcmp(verb, "revoke"); observing = !strcmp(verb, "status");
	if (windowed) join_mode = CB_STATION_JOIN_ADMISSION_WINDOW;
	else if (!strcmp(verb, "join-bridge")) join_mode = CB_STATION_JOIN_BRIDGE;
	else if (!strcmp(verb, "join")) join_mode = CB_STATION_JOIN_ADMISSION;
	if ((!opening && !retiring && !arming && !releasing && !revoking && !observing && !join_mode) ||
		!uuid_valid(boot) || strcmp(boot, switch_core_get_uuid()) || !uuid_valid(runtime) ||
		strcmp(runtime, cb_station_runtime) || !uuid_valid(generation) || !cb_decode_digest(args[physical_join ? 10 : windowed ? 9 : 8], provided)) goto done;
	if (physical_join) {
		lease = args[9];
		if (!cb_uuid(lease) || !strcmp(lease, "00000000-0000-0000-0000-000000000000")) goto done;
	}
	if (opening || retiring) {
		if (strcmp(args[4], "-") || strcmp(args[5], "-")) goto done;
	} else if (!uuid_valid(args[4]) || !cb_decode_digest(args[5], digest)) {
		goto done;
	}
	if (arming) {
		cutoff = cb_positive_decimal(args[6]);
		window_send_hold = !strcmp(mode, "ready-windowed-hold-send");
		window_bridge_hold = !strcmp(mode, "ready-windowed-bridge-hold") || !strcmp(mode, "ready-windowed-receipt-park-bridge-hold");
		if (!strncmp(mode, ring_mode, sizeof(ring_mode) - 1)) {
			ring_ready = cb_positive_decimal(mode + sizeof(ring_mode) - 1);
			if (ring_ready <= 0 || ring_ready >= cutoff) goto done;
		}
		window_receipt_park_bridge = ring_ready || !strcmp(mode, "ready-windowed-receipt-park-bridge") || !strcmp(mode, "ready-windowed-receipt-park-bridge-hold");
		window_bridge = window_receipt_park_bridge || window_bridge_hold || !strcmp(mode, "ready-windowed-bridge");
		window_receipt_park = window_receipt_park_bridge || !strcmp(mode, "ready-windowed-receipt-park");
		window_receipt = window_receipt_park || !strcmp(mode, "ready-windowed-receipt");
		if (window_bridge && !cb_station_bridge_enabled) goto done;
		if (window_receipt && !cb_station_receipt_key) goto done;
		if (window_bridge_hold) {
			const char *enabled = getenv("POUTINE_STATION_BRIDGE_HOLD_QA");
			if (!enabled || strcmp(enabled, "1")) goto done;
		}
		if (window_send_hold) {
			const char *enabled = getenv("POUTINE_STATION_WINDOW_SEND_HOLD_QA");
			if (!enabled || strcmp(enabled, "1")) goto done;
		}
		if (cutoff < 1 || (!window_send_hold && !window_bridge && !window_receipt && strcmp(mode, "hold") && strcmp(mode, "ready") &&
			strcmp(mode, "ready-windowed"))) goto done;
	} else if (join_mode) {
		cutoff = cb_positive_decimal(args[6]);
		effective_cutoff = windowed ? cb_positive_decimal(args[7]) : cutoff;
		if (effective_cutoff < 1 || effective_cutoff > cutoff || !uuid_valid(mode)) goto done;
	} else if (strcmp(args[6], "0") || strcmp(mode, "-")) {
		goto done;
	}
	if (physical_join) {
		count = snprintf(signed_text, sizeof(signed_text), "station-v2 %s %s %s %s %s %s %s %s %s %s",
			verb, boot, runtime, generation, args[4], args[5], args[6], args[7], mode, lease);
	} else if (windowed) {
		count = snprintf(signed_text, sizeof(signed_text), "station-v2 %s %s %s %s %s %s %s %s %s",
			verb, boot, runtime, generation, args[4], args[5], args[6], args[7], mode);
	} else {
		count = snprintf(signed_text, sizeof(signed_text), "station-v2 %s %s %s %s %s %s %s %s",
			verb, boot, runtime, generation, args[4], args[5], args[6], mode);
	}
	if (count < 0 || (size_t)count >= sizeof(signed_text) ||
		!HMAC(EVP_sha256(), cb_station_signing_key, sizeof(cb_station_signing_key),
			(const unsigned char *)signed_text, (size_t)count, generated, &generated_length) ||
		generated_length != CB_DIGEST_SIZE || CRYPTO_memcmp(generated, provided, CB_DIGEST_SIZE)) goto done;

	scope = (ppv2_station_scope){boot, generation, args[4], args[5]};
	if (join_mode) {
		answer = cb_station_result(cb_station_join_recipient(&scope, cutoff, effective_cutoff, mode, join_mode, lease));
		goto done;
	}
	pthread_mutex_lock(&cb_lock);
	if (opening) {
		result = ppv2_station_open(cb_station_ledger, boot, generation);
	} else if (retiring) {
		result = ppv2_station_retire(cb_station_ledger, boot, generation);
		if (result == PPV2_STATION_OK) {
			size_t i;
			for (i = 0; i < cb_station_control_count; i++) {
				entry = &cb_station_controls[i];
				if (!strcmp(entry->generation, generation)) cb_station_revoke_recipient(entry);
			}
		}
	} else if (arming) {
		if (ring_ready) {
			int64_t utc = cb_time(CLOCK_REALTIME), mono = cb_time(CLOCK_MONOTONIC);
			if (utc <= 0 || mono < 0 || ring_ready <= utc || ring_ready - utc > 5 * CB_SECOND ||
				mono > INT64_MAX - (ring_ready - utc)) {
				pthread_mutex_unlock(&cb_lock);
				goto done;
			}
			ring_ready_mono = mono + (ring_ready - utc);
		}
		result = cb_station_control_count < PPV2_STATION_MAX_PERMITS ?
			ppv2_station_arm(cb_station_ledger, &scope, cutoff) : PPV2_STATION_CAPACITY;
		if (result == PPV2_STATION_OK) {
			entry = &cb_station_controls[cb_station_control_count++];
			memcpy(entry->attempt, scope.attempt, STATION_UUID_SIZE);
			memcpy(entry->generation, scope.generation, STATION_UUID_SIZE);
			memcpy(entry->digest, scope.digest, STATION_DIGEST_SIZE);
			entry->hold = !strcmp(mode, "hold");
			entry->windowed = window_send_hold || window_bridge || window_receipt || !strcmp(mode, "ready-windowed");
			entry->window_send_hold = window_send_hold;
			entry->window_bridge = window_bridge;
			entry->window_bridge_hold = window_bridge_hold;
			entry->window_receipt = window_receipt;
			entry->window_receipt_park = window_receipt_park;
			entry->window_receipt_park_bridge = window_receipt_park_bridge;
			entry->ring_ready_utc = ring_ready;
			entry->ring_ready_mono = ring_ready_mono;
		}
	} else if (revoking) {
		result = ppv2_station_revoke(cb_station_ledger, &scope);
		if ((result == PPV2_STATION_OK || result == PPV2_STATION_AFTER_COMMIT) && (entry = cb_station_find_control(&scope))) {
			cb_station_revoke_recipient(entry);
		}
	} else {
		entry = cb_station_find_control(&scope);
		if (releasing) {
			result = PPV2_STATION_IDENTITY;
			if (entry && entry->hold && entry->waiting) {
				entry->hold = false;
				result = PPV2_STATION_OK;
			}
		} else {
			result = ppv2_station_evidence(cb_station_ledger, &scope, &snapshot);
			if (result == PPV2_STATION_OK) {
				char channel[STATION_UUID_SIZE] = "-";
				const char *status = entry && entry->waiting && snapshot.state == PPV2_STATION_STATE_PENDING ?
					"waiting" : cb_station_status_name(snapshot.state);
				if (entry && entry->channel[0]) memcpy(channel, entry->channel, sizeof(channel));
				pthread_mutex_unlock(&cb_lock);
				snprintf(response, response_size, "+OK station-status %s %s %" PRId64, status, channel,
					snapshot.committed_utc_us);
				return;
			}
		}
	}
	pthread_mutex_unlock(&cb_lock);
	answer = cb_station_result(result);
done:
	snprintf(response, response_size, "%s", answer);
}
