#ifndef _POSIX_C_SOURCE
#define _POSIX_C_SOURCE 200809L
#endif

#include "freeswitch-station-guard.h"

#include <pthread.h>
#include <stddef.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#define STATION_UUID_SIZE 37
#define STATION_DIGEST_SIZE 65
#define STATION_TOKEN_SIZE 128
#define STATION_SECOND_US INT64_C(1000000)
#define STATION_CUTOFF_LIMIT_US (30 * STATION_SECOND_US)
#define STATION_CLOCK_TOLERANCE_US INT64_C(2000)
#define STATION_CLOCK_SAMPLE_GAP_US INT64_C(2000)

struct station_generation {
	char id[STATION_UUID_SIZE];
	bool retired;
};

struct station_permit {
	const struct station_generation *generation;
	char attempt[STATION_UUID_SIZE];
	char digest[STATION_DIGEST_SIZE];
	char channel[STATION_UUID_SIZE];
	char call_id[STATION_TOKEN_SIZE];
	char branch[STATION_TOKEN_SIZE];
	uint32_t cseq;
	int64_t armed_utc_us;
	int64_t armed_mono_lo_us;
	int64_t armed_mono_hi_us;
	int64_t last_utc_us;
	int64_t last_mono_lo_us;
	int64_t last_mono_hi_us;
	int64_t utc_cutoff_us;
	int64_t mono_cutoff_us;
	int64_t committed_utc_us;
	enum ppv2_station_result fence;
	bool terminal;
};

struct station_sample {
	int64_t utc_us;
	int64_t mono_lo_us;
	int64_t mono_hi_us;
};

struct ppv2_station_guard {
	pthread_mutex_t mutex;
	char boot[STATION_UUID_SIZE];
	struct station_generation generations[PPV2_STATION_MAX_GENERATIONS];
	struct station_generation *active;
	struct station_permit permits[PPV2_STATION_MAX_PERMITS];
	size_t generation_count;
	size_t permit_count;
#ifdef PPV2_STATION_TEST_CLOCK
	ppv2_station_clock_fn clock;
	void *clock_context;
#endif
};

static bool uuid_valid(const char *value)
{
	size_t i;
	static const char *zero = "00000000-0000-0000-0000-000000000000";
	if (!value || strnlen(value, STATION_UUID_SIZE) != STATION_UUID_SIZE - 1 || !strcmp(value, zero)) return false;
	for (i = 0; i < STATION_UUID_SIZE - 1; i++) {
		char c = value[i];
		if (i == 8 || i == 13 || i == 18 || i == 23) {
			if (c != '-') return false;
		} else if (!strchr("0123456789abcdef", c)) {
			return false;
		}
	}
	return true;
}

static bool scope_valid(const ppv2_station_scope *scope)
{
	return scope && uuid_valid(scope->boot) && uuid_valid(scope->generation) && uuid_valid(scope->attempt) && scope->digest &&
		strnlen(scope->digest, STATION_DIGEST_SIZE) == STATION_DIGEST_SIZE - 1 &&
		strspn(scope->digest, "0123456789abcdef") == STATION_DIGEST_SIZE - 1;
}

static bool transaction_valid(const ppv2_station_transaction *transaction)
{
	static const char sip_token[] = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-.!%*_+`'~";
	const char *rest;
	size_t length;
	if (!transaction || !uuid_valid(transaction->channel) || transaction->source_port != PPV2_STATION_SOURCE_PORT ||
		!transaction->call_id || !transaction->branch || !transaction->cseq || transaction->cseq > INT32_MAX) return false;
	length = strnlen(transaction->branch, STATION_TOKEN_SIZE);
	if (length <= 7 || length == STATION_TOKEN_SIZE || strncmp(transaction->branch, "z9hG4bK", 7) ||
		strspn(transaction->branch, sip_token) != length) return false;

	/* The fixture emits a token with an optional single @token suffix. */
	length = strnlen(transaction->call_id, STATION_TOKEN_SIZE);
	if (!length || length == STATION_TOKEN_SIZE) return false;
	rest = transaction->call_id + strspn(transaction->call_id, sip_token);
	if (!*rest) return true;
	if (rest == transaction->call_id || *rest != '@' || !rest[1]) return false;
	return !rest[1 + strspn(rest + 1, sip_token)];
}

static bool read_clock(clockid_t clock, int64_t *microseconds)
{
	struct timespec value;
	int64_t fraction;
	if (clock_gettime(clock, &value) || value.tv_sec < 0 || value.tv_nsec < 0 || value.tv_nsec >= 1000000000L) return false;
	fraction = value.tv_nsec / 1000;
	if (value.tv_sec > (INT64_MAX - fraction) / STATION_SECOND_US) return false;
	*microseconds = value.tv_sec * STATION_SECOND_US + fraction;
	return *microseconds > 0;
}

static bool clock_bracket_valid(const struct station_sample *sample)
{
	return sample->utc_us > 0 && sample->mono_lo_us > 0 && sample->mono_hi_us >= sample->mono_lo_us &&
		sample->mono_hi_us - sample->mono_lo_us <= STATION_CLOCK_SAMPLE_GAP_US;
}

static bool sample_clock(const ppv2_station_guard *guard, struct station_sample *sample)
{
#ifdef PPV2_STATION_TEST_CLOCK
	if (guard->clock) {
		return !guard->clock(guard->clock_context, &sample->utc_us, &sample->mono_lo_us, &sample->mono_hi_us) &&
			clock_bracket_valid(sample);
	}
#else
	(void)guard;
#endif
	/* Anchor to the lower bound, then use the upper bound to check the deadline. */
	return read_clock(CLOCK_MONOTONIC, &sample->mono_lo_us) && read_clock(CLOCK_REALTIME, &sample->utc_us) &&
		read_clock(CLOCK_MONOTONIC, &sample->mono_hi_us) && clock_bracket_valid(sample);
}

ppv2_station_guard *ppv2_station_guard_create(const char *boot)
{
	ppv2_station_guard *guard;
	if (!uuid_valid(boot)) return NULL;
	guard = calloc(1, sizeof(*guard));
	if (!guard) return NULL;
	if (pthread_mutex_init(&guard->mutex, NULL)) {
		free(guard);
		return NULL;
	}
	memcpy(guard->boot, boot, STATION_UUID_SIZE);
	return guard;
}

#ifdef PPV2_STATION_TEST_CLOCK
ppv2_station_guard *ppv2_station_guard_create_with_clock(const char *boot, ppv2_station_clock_fn clock, void *context)
{
	ppv2_station_guard *guard;
	if (!clock) return NULL;
	guard = ppv2_station_guard_create(boot);
	if (guard) {
		guard->clock = clock;
		guard->clock_context = context;
	}
	return guard;
}
#endif

void ppv2_station_guard_destroy(ppv2_station_guard *guard)
{
	if (guard) {
		pthread_mutex_destroy(&guard->mutex);
		free(guard);
	}
}

static enum ppv2_station_result unlock(ppv2_station_guard *guard, enum ppv2_station_result result)
{
	pthread_mutex_unlock(&guard->mutex);
	return result;
}

static struct station_generation *find_generation(ppv2_station_guard *guard, const char *generation)
{
	size_t i;
	for (i = 0; i < guard->generation_count; i++) {
		if (!strcmp(guard->generations[i].id, generation)) return &guard->generations[i];
	}
	return NULL;
}

static enum ppv2_station_result lock_generation(ppv2_station_guard *guard, const char *boot, const char *generation)
{
	if (!guard || !uuid_valid(boot) || !uuid_valid(generation)) return PPV2_STATION_INVALID;
	if (strcmp(guard->boot, boot)) return PPV2_STATION_IDENTITY;
	return pthread_mutex_lock(&guard->mutex) ? PPV2_STATION_SYSTEM : PPV2_STATION_OK;
}

static struct station_generation *remember_generation(ppv2_station_guard *guard, const char *generation)
{
	struct station_generation *entry;
	if (guard->generation_count == PPV2_STATION_MAX_GENERATIONS) return NULL;
	entry = &guard->generations[guard->generation_count++];
	memcpy(entry->id, generation, STATION_UUID_SIZE);
	return entry;
}

enum ppv2_station_result ppv2_station_open(ppv2_station_guard *guard, const char *boot, const char *generation)
{
	struct station_generation *entry;
	enum ppv2_station_result result = lock_generation(guard, boot, generation);
	if (result != PPV2_STATION_OK) return result;
	entry = find_generation(guard, generation);
	if (entry) return unlock(guard, entry->retired ? PPV2_STATION_RETIRED : PPV2_STATION_OK);
	if (guard->active) return unlock(guard, PPV2_STATION_BUSY);
	entry = remember_generation(guard, generation);
	if (!entry) return unlock(guard, PPV2_STATION_CAPACITY);
	guard->active = entry;
	return unlock(guard, PPV2_STATION_OK);
}

static struct station_permit *find_permit(ppv2_station_guard *guard, const ppv2_station_scope *scope)
{
	size_t i;
	for (i = 0; i < guard->permit_count; i++) {
		struct station_permit *entry = &guard->permits[i];
		if (!strcmp(scope->attempt, entry->attempt) && !strcmp(scope->generation, entry->generation->id) && !strcmp(scope->digest, entry->digest)) {
			return entry;
		}
	}
	return NULL;
}

static bool permit_identity_used(const ppv2_station_guard *guard, const ppv2_station_scope *scope)
{
	size_t i;
	for (i = 0; i < guard->permit_count; i++) {
		const struct station_permit *entry = &guard->permits[i];
		if (!strcmp(scope->attempt, entry->attempt) || !strcmp(scope->digest, entry->digest)) return true;
	}
	return false;
}

static struct station_permit *remember_permit(ppv2_station_guard *guard, const ppv2_station_scope *scope,
	const struct station_generation *generation)
{
	struct station_permit *permit = &guard->permits[guard->permit_count++];
	permit->generation = generation;
	memcpy(permit->attempt, scope->attempt, STATION_UUID_SIZE);
	memcpy(permit->digest, scope->digest, STATION_DIGEST_SIZE);
	return permit;
}

enum ppv2_station_result ppv2_station_arm(ppv2_station_guard *guard, const ppv2_station_scope *scope, int64_t utc_cutoff_us)
{
	enum ppv2_station_result result;
	struct station_generation *generation;
	struct station_permit *permit;
	struct station_sample sample = {0};
	int64_t remaining, mono_cutoff_us;
	if (!scope_valid(scope) || utc_cutoff_us <= 0) return PPV2_STATION_INVALID;
	result = lock_generation(guard, scope->boot, scope->generation);
	if (result != PPV2_STATION_OK) return result;
	generation = find_generation(guard, scope->generation);
	if (!generation) return unlock(guard, PPV2_STATION_IDENTITY);
	if (generation->retired) return unlock(guard, PPV2_STATION_RETIRED);
	permit = find_permit(guard, scope);
	if (permit && permit->fence == PPV2_STATION_REVOKED) return unlock(guard, PPV2_STATION_REVOKED);
	if (permit_identity_used(guard, scope)) return unlock(guard, PPV2_STATION_USED);
	if (guard->permit_count == PPV2_STATION_MAX_PERMITS) return unlock(guard, PPV2_STATION_CAPACITY);
	if (!sample_clock(guard, &sample)) return unlock(guard, PPV2_STATION_CLOCK);
	if (sample.utc_us >= utc_cutoff_us) return unlock(guard, PPV2_STATION_EXPIRED);
	remaining = utc_cutoff_us - sample.utc_us;
	if (remaining > STATION_CUTOFF_LIMIT_US || sample.mono_lo_us > INT64_MAX - remaining) {
		return unlock(guard, PPV2_STATION_INVALID);
	}
	mono_cutoff_us = sample.mono_lo_us + remaining;
	if (sample.mono_hi_us >= mono_cutoff_us) return unlock(guard, PPV2_STATION_EXPIRED);
	permit = remember_permit(guard, scope, generation);
	permit->armed_utc_us = permit->last_utc_us = sample.utc_us;
	permit->armed_mono_lo_us = permit->last_mono_lo_us = sample.mono_lo_us;
	permit->armed_mono_hi_us = permit->last_mono_hi_us = sample.mono_hi_us;
	permit->utc_cutoff_us = utc_cutoff_us;
	permit->mono_cutoff_us = mono_cutoff_us;
	return unlock(guard, PPV2_STATION_OK);
}

static enum ppv2_station_result lock_permit(ppv2_station_guard *guard, const ppv2_station_scope *scope, struct station_permit **permit)
{
	enum ppv2_station_result result;
	if (!scope_valid(scope)) return PPV2_STATION_INVALID;
	result = lock_generation(guard, scope->boot, scope->generation);
	if (result != PPV2_STATION_OK) return result;
	*permit = find_permit(guard, scope);
	return *permit ? PPV2_STATION_OK : unlock(guard, PPV2_STATION_IDENTITY);
}

static enum ppv2_station_result permit_result(const struct station_permit *permit)
{
	if (permit->generation->retired) return PPV2_STATION_RETIRED;
	if (permit->terminal) return PPV2_STATION_REVOKED;
	return permit->fence;
}

static enum ppv2_station_result check_deadline(ppv2_station_guard *guard, struct station_permit *permit, int64_t *utc_us)
{
	struct station_sample sample = {0};
	int64_t wall_elapsed, mono_elapsed_lo, mono_elapsed_hi;
	if (!sample_clock(guard, &sample) || sample.utc_us < permit->last_utc_us ||
		sample.mono_lo_us < permit->last_mono_lo_us || sample.mono_hi_us < permit->last_mono_hi_us) {
		return permit->fence = PPV2_STATION_CLOCK;
	}
	if (sample.utc_us >= permit->utc_cutoff_us || sample.mono_hi_us >= permit->mono_cutoff_us) return permit->fence = PPV2_STATION_EXPIRED;
	wall_elapsed = sample.utc_us - permit->armed_utc_us;
	mono_elapsed_lo = sample.mono_lo_us - permit->armed_mono_hi_us;
	mono_elapsed_hi = sample.mono_hi_us - permit->armed_mono_lo_us;
	if (wall_elapsed < mono_elapsed_lo - STATION_CLOCK_TOLERANCE_US ||
		wall_elapsed > mono_elapsed_hi + STATION_CLOCK_TOLERANCE_US) return permit->fence = PPV2_STATION_CLOCK;
	permit->last_utc_us = sample.utc_us;
	permit->last_mono_lo_us = sample.mono_lo_us;
	permit->last_mono_hi_us = sample.mono_hi_us;
	*utc_us = sample.utc_us;
	return PPV2_STATION_OK;
}

enum ppv2_station_result ppv2_station_prepare(ppv2_station_guard *guard, const ppv2_station_scope *scope,
	const ppv2_station_transaction *transaction)
{
	struct station_permit *permit;
	enum ppv2_station_result result;
	int64_t utc_us = 0;
	size_t i;
	if (!transaction_valid(transaction)) return PPV2_STATION_INVALID;
	result = lock_permit(guard, scope, &permit);
	if (result != PPV2_STATION_OK) return result;
	result = permit_result(permit);
	if (result != PPV2_STATION_OK) return unlock(guard, result);
	if (permit->channel[0]) return unlock(guard, PPV2_STATION_USED);
	for (i = 0; i < guard->permit_count; i++) {
		const struct station_permit *entry = &guard->permits[i];
		if (!strcmp(transaction->channel, entry->channel) || !strcmp(transaction->call_id, entry->call_id)) {
			return unlock(guard, PPV2_STATION_USED);
		}
	}
	result = check_deadline(guard, permit, &utc_us);
	if (result == PPV2_STATION_OK) {
		memcpy(permit->channel, transaction->channel, STATION_UUID_SIZE);
		memcpy(permit->call_id, transaction->call_id, strlen(transaction->call_id) + 1);
		memcpy(permit->branch, transaction->branch, strlen(transaction->branch) + 1);
		permit->cseq = transaction->cseq;
	}
	return unlock(guard, result);
}

static bool matches_transaction(const struct station_permit *permit, const ppv2_station_transaction *transaction)
{
	return permit->channel[0] && !strcmp(permit->channel, transaction->channel) && !strcmp(permit->call_id, transaction->call_id) &&
		!strcmp(permit->branch, transaction->branch) && permit->cseq == transaction->cseq;
}

enum ppv2_station_result ppv2_station_commit(ppv2_station_guard *guard, const ppv2_station_scope *scope,
	const ppv2_station_transaction *transaction, int64_t *committed_utc_us)
{
	struct station_permit *permit;
	enum ppv2_station_result result;
	int64_t utc_us = 0;
	if (!committed_utc_us) return PPV2_STATION_INVALID;
	*committed_utc_us = 0;
	if (!transaction_valid(transaction)) return PPV2_STATION_INVALID;
	result = lock_permit(guard, scope, &permit);
	if (result != PPV2_STATION_OK) return result;
	result = permit_result(permit);
	if (result != PPV2_STATION_OK) return unlock(guard, result);
	if (!matches_transaction(permit, transaction)) return unlock(guard, PPV2_STATION_IDENTITY);
	if (permit->committed_utc_us) return unlock(guard, PPV2_STATION_USED);
	result = check_deadline(guard, permit, &utc_us);
	if (result == PPV2_STATION_OK) {
		permit->committed_utc_us = utc_us;
		*committed_utc_us = utc_us;
	}
	return unlock(guard, result);
}

enum ppv2_station_result ppv2_station_join_admission_window(ppv2_station_guard *guard, const ppv2_station_scope *scope,
	const ppv2_station_transaction *transaction, int64_t original_cutoff_us, int64_t effective_cutoff_us,
	ppv2_station_join_window *window)
{
	struct station_permit *permit;
	enum ppv2_station_result result;
	int64_t remaining, joined_cutoff;
	if (!window || !transaction_valid(transaction) || effective_cutoff_us <= 0 || effective_cutoff_us > original_cutoff_us)
		return PPV2_STATION_INVALID;
	*window = (ppv2_station_join_window){0};
	result = lock_permit(guard, scope, &permit);
	if (result != PPV2_STATION_OK) return result;
	if (!matches_transaction(permit, transaction) || !permit->committed_utc_us || permit->utc_cutoff_us != original_cutoff_us) {
		return unlock(guard, PPV2_STATION_IDENTITY);
	}
	result = permit_result(permit);
	if (result != PPV2_STATION_OK) return unlock(guard, result);
	result = check_deadline(guard, permit, &window->utc_us);
	if (result != PPV2_STATION_OK) return unlock(guard, result);
	if (effective_cutoff_us <= window->utc_us) return unlock(guard, PPV2_STATION_EXPIRED);
	remaining = effective_cutoff_us - window->utc_us;
	if (permit->last_mono_lo_us > INT64_MAX - remaining) return unlock(guard, PPV2_STATION_CLOCK);
	joined_cutoff = permit->last_mono_lo_us + remaining;
	window->mono_us = permit->last_mono_hi_us;
	window->original_mono_cutoff_us = permit->mono_cutoff_us;
	window->mono_cutoff_us = joined_cutoff < permit->mono_cutoff_us ? joined_cutoff : permit->mono_cutoff_us;
	if (window->mono_us >= window->mono_cutoff_us) {
		if (effective_cutoff_us == original_cutoff_us) permit->fence = PPV2_STATION_EXPIRED;
		return unlock(guard, PPV2_STATION_EXPIRED);
	}
	return unlock(guard, PPV2_STATION_OK);
}

enum ppv2_station_result ppv2_station_join(ppv2_station_guard *guard, const ppv2_station_scope *scope,
	const ppv2_station_transaction *transaction, int64_t utc_cutoff_us, ppv2_station_join_window *window)
{
	return ppv2_station_join_admission_window(guard, scope, transaction, utc_cutoff_us, utc_cutoff_us, window);
}

bool ppv2_station_media_setup(ppv2_station_media_lease *lease, int64_t setup_utc_us,
	const ppv2_station_join_window *window)
{
	if (lease->setup_utc_us || window->utc_us <= 0 || window->mono_us < 0 ||
		setup_utc_us <= window->utc_us || window->mono_us >= window->mono_cutoff_us ||
		window->mono_cutoff_us > window->original_mono_cutoff_us) return false;
	*lease = (ppv2_station_media_lease){.setup_utc_us = setup_utc_us, .setup_mono_us = window->mono_cutoff_us,
		.armed_utc_us = window->utc_us,
		.armed_mono_us = window->mono_us, .original_mono_us = window->original_mono_cutoff_us,
		.deadline_utc_us = setup_utc_us, .deadline_mono_us = window->mono_cutoff_us};
	return true;
}

bool ppv2_station_media_expired(const ppv2_station_media_lease *lease, int64_t utc_us, int64_t mono_us)
{
	return utc_us < lease->armed_utc_us || mono_us < lease->armed_mono_us ||
		utc_us >= lease->deadline_utc_us || mono_us >= lease->deadline_mono_us;
}

bool ppv2_station_media_promote(ppv2_station_media_lease *lease, int64_t connected_utc_us,
	const ppv2_station_join_window *window)
{
	if (!lease->setup_utc_us || lease->promoted || connected_utc_us <= lease->setup_utc_us ||
		ppv2_station_media_expired(lease, window->utc_us, window->mono_us) ||
		window->original_mono_cutoff_us != lease->original_mono_us ||
		window->mono_us >= window->mono_cutoff_us || window->mono_cutoff_us > lease->original_mono_us) return false;
	lease->deadline_utc_us = connected_utc_us;
	lease->deadline_mono_us = window->mono_cutoff_us;
	lease->promoted = true;
	return true;
}

bool ppv2_station_media_end_during_setup(const ppv2_station_media_lease *lease, int64_t utc_us, int64_t mono_us)
{
	return lease->setup_utc_us > 0 && utc_us >= lease->armed_utc_us && mono_us >= lease->armed_mono_us &&
		utc_us < lease->setup_utc_us && mono_us < lease->setup_mono_us && !ppv2_station_media_expired(lease, utc_us, mono_us);
}

bool ppv2_station_media_end_after_setup(const ppv2_station_media_lease *lease, int64_t setup_utc_us,
	int64_t connected_utc_us, int64_t utc_us, int64_t mono_us)
{
	return lease->promoted && setup_utc_us > 0 && setup_utc_us == lease->setup_utc_us &&
		connected_utc_us == lease->deadline_utc_us && utc_us >= lease->setup_utc_us && mono_us >= lease->setup_mono_us &&
		!ppv2_station_media_expired(lease, utc_us, mono_us);
}

enum ppv2_station_result ppv2_station_revoke(ppv2_station_guard *guard, const ppv2_station_scope *scope)
{
	struct station_generation *generation;
	struct station_permit *permit;
	enum ppv2_station_result result;
	if (!scope_valid(scope)) return PPV2_STATION_INVALID;
	result = lock_generation(guard, scope->boot, scope->generation);
	if (result != PPV2_STATION_OK) return result;
	permit = find_permit(guard, scope);
	if (!permit) {
		/* A trusted revoke can arrive before its arm. Keep that cancellation. */
		generation = find_generation(guard, scope->generation);
		if (!generation || permit_identity_used(guard, scope)) return unlock(guard, PPV2_STATION_IDENTITY);
		if (generation->retired) return unlock(guard, PPV2_STATION_RETIRED);
		if (guard->permit_count == PPV2_STATION_MAX_PERMITS) return unlock(guard, PPV2_STATION_CAPACITY);
		permit = remember_permit(guard, scope, generation);
	}
	if (permit->fence == PPV2_STATION_OK) permit->fence = PPV2_STATION_REVOKED;
	return unlock(guard, permit->committed_utc_us ? PPV2_STATION_AFTER_COMMIT : PPV2_STATION_OK);
}

enum ppv2_station_result ppv2_station_terminal(ppv2_station_guard *guard, const ppv2_station_scope *scope,
	const ppv2_station_transaction *transaction)
{
	struct station_permit *permit;
	enum ppv2_station_result result;
	if (!transaction_valid(transaction)) return PPV2_STATION_INVALID;
	result = lock_permit(guard, scope, &permit);
	if (result != PPV2_STATION_OK) return result;
	if (!matches_transaction(permit, transaction)) return unlock(guard, PPV2_STATION_IDENTITY);
	permit->terminal = true;
	return unlock(guard, PPV2_STATION_OK);
}

enum ppv2_station_result ppv2_station_terminal_by_channel(ppv2_station_guard *guard, const char *channel)
{
	size_t i;
	if (!guard || !uuid_valid(channel)) return PPV2_STATION_INVALID;
	if (pthread_mutex_lock(&guard->mutex)) return PPV2_STATION_SYSTEM;
	for (i = 0; i < guard->permit_count; i++) {
		struct station_permit *permit = &guard->permits[i];
		if (permit->channel[0] && !strcmp(permit->channel, channel)) {
			permit->terminal = true;
			return unlock(guard, PPV2_STATION_OK);
		}
	}
	return unlock(guard, PPV2_STATION_IDENTITY);
}

enum ppv2_station_result ppv2_station_retire(ppv2_station_guard *guard, const char *boot, const char *generation)
{
	struct station_generation *entry;
	enum ppv2_station_result result = lock_generation(guard, boot, generation);
	if (result != PPV2_STATION_OK) return result;
	entry = find_generation(guard, generation);
	if (!entry) entry = remember_generation(guard, generation);
	if (!entry) return unlock(guard, PPV2_STATION_CAPACITY);
	entry->retired = true;
	if (guard->active == entry) guard->active = NULL;
	return unlock(guard, PPV2_STATION_OK);
}

static enum ppv2_station_state permit_state(const struct station_permit *permit)
{
	if (permit->terminal) return PPV2_STATION_STATE_TERMINAL;
	if (permit->generation->retired) return PPV2_STATION_STATE_RETIRED;
	if (permit->fence == PPV2_STATION_EXPIRED) return PPV2_STATION_STATE_EXPIRED;
	if (permit->fence != PPV2_STATION_OK) return PPV2_STATION_STATE_REVOKED;
	if (permit->committed_utc_us) return PPV2_STATION_STATE_COMMITTED;
	return permit->channel[0] ? PPV2_STATION_STATE_PENDING : PPV2_STATION_STATE_ARMED;
}

enum ppv2_station_result ppv2_station_evidence(ppv2_station_guard *guard, const ppv2_station_scope *scope,
	ppv2_station_snapshot *snapshot)
{
	struct station_permit *permit;
	enum ppv2_station_result result;
	if (!snapshot) return PPV2_STATION_INVALID;
	result = lock_permit(guard, scope, &permit);
	if (result != PPV2_STATION_OK) return result;
	snapshot->state = permit_state(permit);
	snapshot->committed_utc_us = permit->committed_utc_us;
	snapshot->terminal = permit->terminal;
	return unlock(guard, PPV2_STATION_OK);
}

enum ppv2_station_result ppv2_station_status(ppv2_station_guard *guard, const ppv2_station_scope *scope, enum ppv2_station_state *state)
{
	ppv2_station_snapshot snapshot;
	enum ppv2_station_result result;
	if (!state) return PPV2_STATION_INVALID;
	result = ppv2_station_evidence(guard, scope, &snapshot);
	if (result == PPV2_STATION_OK) *state = snapshot.state;
	return result;
}
