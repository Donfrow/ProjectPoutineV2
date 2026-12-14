#ifndef PPV2_FREESWITCH_STATION_GUARD_H
#define PPV2_FREESWITCH_STATION_GUARD_H

#include <stdbool.h>
#include <stdint.h>

#define PPV2_STATION_LISTENER_PORT 5074
#define PPV2_STATION_SOURCE_PORT 5076
#define PPV2_STATION_MAX_PERMITS 64
#define PPV2_STATION_MAX_GENERATIONS 64

/* Standalone ledger for the disposable station fixture. Its trusted caller must
 * authenticate control, verify the signed arm scope, and hash the exact token.
 * It must also verify unproxied IPv4 loopback UDP to the fixed listener, source
 * port, and exact sip:7004@127.0.0.1:5074 address before preparing a transaction.
 * No API here opens sockets, answers SIP, or publishes a FreeSWITCH event. */
typedef struct ppv2_station_guard ppv2_station_guard;

typedef struct ppv2_station_scope {
	const char *boot;
	const char *generation;
	const char *attempt;
	const char *digest; /* SHA-256 in lowercase hex. */
} ppv2_station_scope;

typedef struct ppv2_station_transaction {
	const char *channel;
	const char *call_id;
	const char *branch;
	uint32_t cseq;
	uint16_t source_port;
} ppv2_station_transaction;

enum ppv2_station_result {
	PPV2_STATION_OK = 0,
	PPV2_STATION_INVALID,
	PPV2_STATION_IDENTITY,
	PPV2_STATION_USED,
	PPV2_STATION_EXPIRED,
	PPV2_STATION_REVOKED,
	PPV2_STATION_RETIRED,
	PPV2_STATION_CAPACITY,
	PPV2_STATION_BUSY,
	PPV2_STATION_CLOCK,
	PPV2_STATION_SYSTEM,
	PPV2_STATION_AFTER_COMMIT
};

enum ppv2_station_state {
	PPV2_STATION_STATE_ARMED,
	PPV2_STATION_STATE_PENDING,
	PPV2_STATION_STATE_COMMITTED,
	PPV2_STATION_STATE_REVOKED,
	PPV2_STATION_STATE_RETIRED,
	PPV2_STATION_STATE_TERMINAL,
	PPV2_STATION_STATE_EXPIRED
};

typedef struct ppv2_station_snapshot {
	enum ppv2_station_state state;
	int64_t committed_utc_us; /* Zero until commitment. Kept through teardown. */
	bool terminal;
} ppv2_station_snapshot;

/* Arguments are immutable for the call. The guard copies all retained identity.
 * Destruction requires the owner to stop and join all callers first. */
ppv2_station_guard *ppv2_station_guard_create(const char *boot);
void ppv2_station_guard_destroy(ppv2_station_guard *guard);

#ifdef PPV2_STATION_TEST_CLOCK
/* Test clock supplies the same bounded bracket as the real clock. It returns
 * zero on success and must not reenter the guard. */
typedef int (*ppv2_station_clock_fn)(void *, int64_t *utc_us, int64_t *mono_lo_us, int64_t *mono_hi_us);
ppv2_station_guard *ppv2_station_guard_create_with_clock(const char *boot,
	ppv2_station_clock_fn clock, void *context);
#endif

enum ppv2_station_result ppv2_station_open(ppv2_station_guard *guard, const char *boot, const char *generation);
enum ppv2_station_result ppv2_station_arm(ppv2_station_guard *guard, const ppv2_station_scope *scope,
	int64_t utc_cutoff_us);
enum ppv2_station_result ppv2_station_prepare(ppv2_station_guard *guard, const ppv2_station_scope *scope,
	const ppv2_station_transaction *transaction);

/* The only successful commitment, with its clock sample as output. A caller
 * integrating SIP must separately interlock publication of the native answer. */
enum ppv2_station_result ppv2_station_commit(ppv2_station_guard *guard, const ppv2_station_scope *scope,
	const ppv2_station_transaction *transaction, int64_t *committed_utc_us);

typedef struct ppv2_station_join_window {
	int64_t utc_us, mono_us, mono_cutoff_us;
	int64_t original_mono_cutoff_us;
} ppv2_station_join_window;

/* Native connected media retains its original setup fence after promotion. */
typedef struct ppv2_station_media_lease {
	int64_t setup_utc_us, setup_mono_us, armed_utc_us, armed_mono_us, original_mono_us;
	int64_t deadline_utc_us, deadline_mono_us;
	bool promoted;
} ppv2_station_media_lease;

bool ppv2_station_media_setup(ppv2_station_media_lease *lease, int64_t setup_utc_us,
	const ppv2_station_join_window *window);
bool ppv2_station_media_expired(const ppv2_station_media_lease *lease, int64_t utc_us, int64_t mono_us);
bool ppv2_station_media_promote(ppv2_station_media_lease *lease, int64_t connected_utc_us,
	const ppv2_station_join_window *window);
bool ppv2_station_media_end_during_setup(const ppv2_station_media_lease *lease, int64_t utc_us, int64_t mono_us);
bool ppv2_station_media_end_after_setup(const ppv2_station_media_lease *lease, int64_t setup_utc_us,
	int64_t connected_utc_us, int64_t utc_us, int64_t mono_us);

/* Rechecks a committed exact station at the unchanged deadline. The shared
 * native caller still owns its channel lock and the one-shot recipient slot. */
enum ppv2_station_result ppv2_station_join(ppv2_station_guard *guard, const ppv2_station_scope *scope,
	const ppv2_station_transaction *transaction, int64_t utc_cutoff_us, ppv2_station_join_window *window);

/* A shorter recipient window uses the same original station commitment and
 * cannot expire the station itself. */
enum ppv2_station_result ppv2_station_join_admission_window(ppv2_station_guard *guard, const ppv2_station_scope *scope,
	const ppv2_station_transaction *transaction, int64_t original_cutoff_us, int64_t effective_cutoff_us,
	ppv2_station_join_window *window);

/* Revocation never clears an existing commitment. AFTER_COMMIT means the
 * caller must reconcile the exact transaction through native teardown. A
 * trusted revoke may fence an exact attempt before arm. On CAPACITY, no new
 * attempt can arm during this boot, but the exact revoke was not recorded. */
enum ppv2_station_result ppv2_station_revoke(ppv2_station_guard *guard, const ppv2_station_scope *scope);
enum ppv2_station_result ppv2_station_terminal(ppv2_station_guard *guard, const ppv2_station_scope *scope,
	const ppv2_station_transaction *transaction);
/* Only a trusted native terminal hook may supply the local channel UUID. An
 * unbound UUID fails. This operation exposes no scope, token, or receipt. */
enum ppv2_station_result ppv2_station_terminal_by_channel(ppv2_station_guard *guard, const char *channel);
/* Retirement may precede open. On CAPACITY no new generation can open, but
 * the exact retirement was not recorded. */
enum ppv2_station_result ppv2_station_retire(ppv2_station_guard *guard, const char *boot, const char *generation);

/* Read-only evidence never authorizes a retry or performs an expiry check. */
enum ppv2_station_result ppv2_station_status(ppv2_station_guard *guard, const ppv2_station_scope *scope,
	enum ppv2_station_state *state);
enum ppv2_station_result ppv2_station_evidence(ppv2_station_guard *guard, const ppv2_station_scope *scope,
	ppv2_station_snapshot *snapshot);

#endif
