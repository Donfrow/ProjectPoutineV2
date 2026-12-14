#define _POSIX_C_SOURCE 200809L

#include "freeswitch-station-guard.h"

#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>
#include <time.h>

#define CHECK(condition) do { \
    if (!(condition)) { \
        fprintf(stderr, "%s:%d: %s\n", __FILE__, __LINE__, #condition); \
        exit(EXIT_FAILURE); \
    } \
} while (0)

static const char boot[] = "12345678-1234-4234-8234-123456789000";
static const char generation[] = "12345678-1234-4234-8234-123456789001";
static const char next_generation[] = "12345678-1234-4234-8234-123456789002";
static const char attempt[] = "12345678-1234-4234-8234-123456789003";
static const ppv2_station_scope scope = {
    .boot = boot,
    .generation = generation,
    .attempt = attempt,
    .digest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
};
static const ppv2_station_transaction transaction = {
    .channel = "12345678-1234-4234-8234-123456789004",
    .call_id = "exact-attempt@127.0.0.1",
    .branch = "z9hG4bK-exact-attempt",
    .cseq = 7,
    .source_port = 5076,
};

struct fixture_clock {
    int64_t utc;
    int64_t monotonic;
    int64_t sample_span;
    int unavailable;
};

static int sample_clock(void *context, int64_t *utc, int64_t *monotonic_lo, int64_t *monotonic_hi)
{
    const struct fixture_clock *clock = context;
    *utc = clock->utc;
    *monotonic_lo = clock->monotonic;
    *monotonic_hi = clock->monotonic + clock->sample_span;
    return clock->unavailable;
}

static ppv2_station_guard *arm_guard(struct fixture_clock *clock)
{
    ppv2_station_guard *guard = ppv2_station_guard_create_with_clock(boot, sample_clock, clock);
    CHECK(guard != NULL);
    CHECK(ppv2_station_open(guard, boot, generation) == PPV2_STATION_OK);
    CHECK(ppv2_station_arm(guard, &scope, clock->utc + 100000) == PPV2_STATION_OK);
    return guard;
}

static void test_exact_and_replay(void)
{
    struct fixture_clock clock = { .utc = 1000000, .monotonic = 2000000 };
    ppv2_station_guard *guard = arm_guard(&clock);
    ppv2_station_scope altered = scope;
    ppv2_station_transaction mismatch = transaction;
    ppv2_station_snapshot evidence;
    int64_t committed = 0;
    altered.boot = next_generation;
    CHECK(ppv2_station_prepare(guard, &altered, &transaction) != PPV2_STATION_OK);
    altered = scope;
    altered.generation = next_generation;
    CHECK(ppv2_station_prepare(guard, &altered, &transaction) != PPV2_STATION_OK);
    altered = scope;
    altered.digest = "1123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";
    CHECK(ppv2_station_prepare(guard, &altered, &transaction) != PPV2_STATION_OK);
    mismatch.source_port++;
    CHECK(ppv2_station_prepare(guard, &scope, &mismatch) != PPV2_STATION_OK);
    CHECK(ppv2_station_commit(guard, &scope, &transaction, &committed) != PPV2_STATION_OK);
    CHECK(ppv2_station_prepare(guard, &scope, &transaction) == PPV2_STATION_OK);
    mismatch = transaction;
    mismatch.cseq++;
    CHECK(ppv2_station_commit(guard, &scope, &mismatch, &committed) != PPV2_STATION_OK);
    mismatch = transaction;
    mismatch.channel = next_generation;
    CHECK(ppv2_station_terminal(guard, &scope, &mismatch) != PPV2_STATION_OK);
    mismatch = transaction;
    mismatch.branch = "z9hG4bK-different";
    CHECK(ppv2_station_commit(guard, &scope, &mismatch, &committed) != PPV2_STATION_OK);
    mismatch = transaction;
    mismatch.call_id = "different@127.0.0.1";
    CHECK(ppv2_station_commit(guard, &scope, &mismatch, &committed) != PPV2_STATION_OK);
    CHECK(ppv2_station_commit(guard, &scope, &transaction, &committed) == PPV2_STATION_OK);
    CHECK(committed == clock.utc);
    CHECK(ppv2_station_commit(guard, &scope, &transaction, &committed) != PPV2_STATION_OK);
    CHECK(ppv2_station_arm(guard, &scope, clock.utc + 100000) != PPV2_STATION_OK);
    CHECK(ppv2_station_revoke(guard, &scope) == PPV2_STATION_AFTER_COMMIT);
    CHECK(ppv2_station_retire(guard, boot, generation) == PPV2_STATION_OK);
    CHECK(ppv2_station_evidence(guard, &scope, &evidence) == PPV2_STATION_OK);
    CHECK(!evidence.terminal && evidence.committed_utc_us == clock.utc);
    CHECK(ppv2_station_terminal_by_channel(guard, transaction.channel) == PPV2_STATION_OK);
    CHECK(ppv2_station_evidence(guard, &scope, &evidence) == PPV2_STATION_OK);
    CHECK(evidence.terminal && evidence.committed_utc_us == clock.utc);
    CHECK(ppv2_station_commit(guard, &scope, &transaction, &committed) != PPV2_STATION_OK);
    ppv2_station_guard_destroy(guard);
    puts("PASS exact tuple, one logical grant and matched termination");
}

static void test_deadlines(void)
{
    for (int scenario = 0; scenario < 4; scenario++) {
        struct fixture_clock clock = { .utc = 1000000, .monotonic = 2000000 };
        ppv2_station_guard *guard = arm_guard(&clock);
        int64_t committed = 0;
        clock.utc += 1000;
        clock.monotonic += 1000;
        CHECK(ppv2_station_prepare(guard, &scope, &transaction) == PPV2_STATION_OK);
        if (scenario == 0) {
            clock.utc += 99000;
        } else if (scenario == 1) {
            clock.monotonic += 99000;
        } else if (scenario == 2) {
            clock.unavailable = 1;
        } else {
            clock.utc -= 500;
            clock.monotonic += 500;
        }
        CHECK(ppv2_station_commit(guard, &scope, &transaction, &committed) != PPV2_STATION_OK);
        ppv2_station_guard_destroy(guard);
    }
    puts("PASS strict UTC and monotonic cutoffs, clock failure and observed rollback");
}

static void test_retire(void)
{
    struct fixture_clock clock = { .utc = 1000000, .monotonic = 2000000 };
    ppv2_station_guard *guard = arm_guard(&clock);
    int64_t committed = 0;
    CHECK(ppv2_station_prepare(guard, &scope, &transaction) == PPV2_STATION_OK);
    CHECK(ppv2_station_retire(guard, boot, generation) == PPV2_STATION_OK);
    CHECK(ppv2_station_open(guard, boot, next_generation) == PPV2_STATION_OK);
    CHECK(ppv2_station_open(guard, boot, generation) != PPV2_STATION_OK);
    CHECK(ppv2_station_arm(guard, &scope, clock.utc + 100000) != PPV2_STATION_OK);
    CHECK(ppv2_station_commit(guard, &scope, &transaction, &committed) != PPV2_STATION_OK);
    CHECK(ppv2_station_terminal(guard, &scope, &transaction) == PPV2_STATION_OK);
    ppv2_station_guard_destroy(guard);
    puts("PASS a retired generation denies old attempts and accepts exact terminal evidence");
}

static void test_recipient_join_deadline(void)
{
    const int64_t cutoff = 1100000;
    for (int scenario = 0; scenario < 2; scenario++) {
        struct fixture_clock clock = { .utc = 1000000, .monotonic = 2000000 };
        ppv2_station_guard *guard = arm_guard(&clock);
        ppv2_station_join_window window;
        ppv2_station_transaction other = transaction;
        int64_t committed = 0;
        CHECK(ppv2_station_prepare(guard, &scope, &transaction) == PPV2_STATION_OK);
        CHECK(ppv2_station_join(guard, &scope, &transaction, cutoff, &window) == PPV2_STATION_IDENTITY);
        CHECK(ppv2_station_commit(guard, &scope, &transaction, &committed) == PPV2_STATION_OK);

        clock.utc += scenario == 0 ? 10100 : 9900;
        clock.monotonic += 10000;
        clock.sample_span = 25;
        other.channel = next_generation;
        CHECK(ppv2_station_join(guard, &scope, &other, cutoff, &window) == PPV2_STATION_IDENTITY);
        CHECK(ppv2_station_join(guard, &scope, &transaction, cutoff + 1, &window) == PPV2_STATION_IDENTITY);
        CHECK(ppv2_station_join(guard, &scope, &transaction, cutoff, &window) == PPV2_STATION_OK);
        CHECK(window.utc_us == clock.utc && window.mono_us == clock.monotonic + clock.sample_span);
        CHECK(window.mono_cutoff_us == (scenario == 0 ? 2099900 : 2100000));

        if (scenario == 0) {
            clock.utc = cutoff - 1;
            clock.monotonic = 2099900;
            CHECK(ppv2_station_join(guard, &scope, &transaction, cutoff, &window) == PPV2_STATION_EXPIRED);
        } else {
            CHECK(ppv2_station_revoke(guard, &scope) == PPV2_STATION_AFTER_COMMIT);
            CHECK(ppv2_station_join(guard, &scope, &transaction, cutoff, &window) == PPV2_STATION_REVOKED);
        }
        ppv2_station_guard_destroy(guard);
    }
    puts("PASS recipient join requires exact committed station and inherits the earliest cutoff");
}

static void test_clock_bracket(void)
{
    struct fixture_clock clock = { .utc = 1000000, .monotonic = 2000000, .sample_span = 500 };
    ppv2_station_guard *guard = arm_guard(&clock);
    int64_t committed = 0;
    clock.utc += 10000;
    clock.monotonic += 10000;
    CHECK(ppv2_station_prepare(guard, &scope, &transaction) == PPV2_STATION_OK);
    clock.utc = 1099750;
    clock.monotonic = 2099750;
    CHECK(ppv2_station_commit(guard, &scope, &transaction, &committed) == PPV2_STATION_EXPIRED);
    ppv2_station_guard_destroy(guard);

    guard = arm_guard(&clock);
    clock.sample_span = 3000;
    CHECK(ppv2_station_prepare(guard, &scope, &transaction) == PPV2_STATION_CLOCK);
    clock.sample_span = 0;
    CHECK(ppv2_station_prepare(guard, &scope, &transaction) == PPV2_STATION_CLOCK);
    ppv2_station_guard_destroy(guard);
    puts("PASS clock bracket across cutoff and wide samples fail closed");
}

static void test_terminal_before_commit(void)
{
    struct fixture_clock clock = { .utc = 1000000, .monotonic = 2000000 };
    ppv2_station_guard *guard = arm_guard(&clock);
    ppv2_station_snapshot evidence;
    int64_t committed = 0;
    CHECK(ppv2_station_terminal_by_channel(guard, transaction.channel) == PPV2_STATION_IDENTITY);
    CHECK(ppv2_station_prepare(guard, &scope, &transaction) == PPV2_STATION_OK);
    CHECK(ppv2_station_terminal_by_channel(guard, next_generation) == PPV2_STATION_IDENTITY);
    CHECK(ppv2_station_terminal_by_channel(guard, transaction.channel) == PPV2_STATION_OK);
    CHECK(ppv2_station_terminal_by_channel(guard, transaction.channel) == PPV2_STATION_OK);
    CHECK(ppv2_station_commit(guard, &scope, &transaction, &committed) != PPV2_STATION_OK);
    CHECK(ppv2_station_evidence(guard, &scope, &evidence) == PPV2_STATION_OK);
    CHECK(evidence.terminal && evidence.committed_utc_us == 0);
    ppv2_station_guard_destroy(guard);
    puts("PASS exact terminal before commitment prevents authorization");
}

struct race {
    ppv2_station_guard *guard;
    pthread_barrier_t start;
    enum ppv2_station_result committed;
    enum ppv2_station_result revoked;
};

static void await_race(struct race *race)
{
    int status = pthread_barrier_wait(&race->start);
    CHECK(status == 0 || status == PTHREAD_BARRIER_SERIAL_THREAD);
}

static void *commit_station(void *context)
{
    struct race *race = context;
    int64_t committed = 0;
    await_race(race);
    race->committed = ppv2_station_commit(race->guard, &scope, &transaction, &committed);
    return NULL;
}

static void test_revoke_ordering(void)
{
    for (int iteration = 0; iteration < 64; iteration++) {
        struct fixture_clock clock = { .utc = 1000000, .monotonic = 2000000 };
        struct race race = { .guard = arm_guard(&clock) };
        pthread_t commit_thread;
        CHECK(ppv2_station_prepare(race.guard, &scope, &transaction) == PPV2_STATION_OK);
        CHECK(pthread_barrier_init(&race.start, NULL, 2) == 0);
        CHECK(pthread_create(&commit_thread, NULL, commit_station, &race) == 0);
        await_race(&race);
        race.revoked = ppv2_station_revoke(race.guard, &scope);
        CHECK(pthread_join(commit_thread, NULL) == 0);
        CHECK((race.committed == PPV2_STATION_OK && race.revoked == PPV2_STATION_AFTER_COMMIT) ||
              (race.committed == PPV2_STATION_REVOKED && race.revoked == PPV2_STATION_OK));
        CHECK(pthread_barrier_destroy(&race.start) == 0);
        ppv2_station_guard_destroy(race.guard);
    }
    puts("PASS racing commitment and revocation preserve one order");
}

static void test_capacity(void)
{
    struct fixture_clock clock = { .utc = 1000000, .monotonic = 2000000 };
    ppv2_station_guard *guard = arm_guard(&clock);
    ppv2_station_scope additional = scope;
    char id[37];
    char digest[65];
    int64_t committed = 0;
    additional.attempt = id;
    additional.digest = digest;
    CHECK(ppv2_station_revoke(guard, &scope) == PPV2_STATION_OK);
    for (unsigned i = 1; i <= PPV2_STATION_MAX_PERMITS; i++) {
        CHECK(snprintf(id, sizeof(id), "12345678-1234-4234-8234-%012u", i) == 36);
        CHECK(snprintf(digest, sizeof(digest), "%064x", i) == 64);
        CHECK(ppv2_station_arm(guard, &additional, clock.utc + 100000) ==
              (i < PPV2_STATION_MAX_PERMITS ? PPV2_STATION_OK : PPV2_STATION_CAPACITY));
    }
    CHECK(ppv2_station_arm(guard, &scope, clock.utc + 100000) != PPV2_STATION_OK);
    CHECK(ppv2_station_commit(guard, &scope, &transaction, &committed) != PPV2_STATION_OK);
    ppv2_station_guard_destroy(guard);
    puts("PASS bounded permits refuse to evict a revoked attempt");
}

static void test_generation_capacity(void)
{
    struct fixture_clock clock = { .utc = 1000000, .monotonic = 2000000 };
    ppv2_station_guard *guard = arm_guard(&clock);
    char id[37];
    CHECK(ppv2_station_retire(guard, boot, generation) == PPV2_STATION_OK);
    for (unsigned i = 1; i <= PPV2_STATION_MAX_GENERATIONS; i++) {
        CHECK(snprintf(id, sizeof(id), "12345678-1234-4234-8234-1%011u", i) == 36);
        CHECK(ppv2_station_open(guard, boot, id) ==
              (i < PPV2_STATION_MAX_GENERATIONS ? PPV2_STATION_OK : PPV2_STATION_CAPACITY));
        if (i < PPV2_STATION_MAX_GENERATIONS) {
            CHECK(ppv2_station_retire(guard, boot, id) == PPV2_STATION_OK);
        }
    }
    CHECK(ppv2_station_open(guard, boot, generation) != PPV2_STATION_OK);
    ppv2_station_guard_destroy(guard);
    puts("PASS bounded generation history refuses to evict a retired generation");
}

static void test_early_control(void)
{
    struct fixture_clock clock = { .utc = 1000000, .monotonic = 2000000 };
    ppv2_station_guard *guard = ppv2_station_guard_create_with_clock(boot, sample_clock, &clock);
    CHECK(guard != NULL);
    CHECK(ppv2_station_retire(guard, boot, next_generation) == PPV2_STATION_OK);
    CHECK(ppv2_station_open(guard, boot, next_generation) == PPV2_STATION_RETIRED);
    CHECK(ppv2_station_open(guard, boot, generation) == PPV2_STATION_OK);
    CHECK(ppv2_station_revoke(guard, &scope) == PPV2_STATION_OK);
    CHECK(ppv2_station_arm(guard, &scope, clock.utc + 100000) == PPV2_STATION_REVOKED);
    ppv2_station_guard_destroy(guard);
    puts("PASS early retire and revoke deny delayed open and arm");
}

static void test_connected_media_lease(void)
{
    ppv2_station_media_lease lease = {0}, late;
    ppv2_station_join_window setup = {.utc_us = 100, .mono_us = 200,
        .mono_cutoff_us = 250, .original_mono_cutoff_us = 300};
    ppv2_station_join_window connected = {.utc_us = 130, .mono_us = 230,
        .mono_cutoff_us = 300, .original_mono_cutoff_us = 300};

    CHECK(!ppv2_station_media_setup(&lease, 100, &setup));
    CHECK(ppv2_station_media_setup(&lease, 150, &setup));
    CHECK(!ppv2_station_media_setup(&lease, 160, &setup));
    CHECK(!ppv2_station_media_expired(&lease, 149, 249));
    CHECK(ppv2_station_media_expired(&lease, 150, 249));
    CHECK(ppv2_station_media_expired(&lease, 149, 250));
    CHECK(ppv2_station_media_expired(&lease, 99, 200));
    CHECK(ppv2_station_media_expired(&lease, 100, 199));

    late = lease;
    connected.mono_us = 250;
    CHECK(!ppv2_station_media_promote(&late, 220, &connected));
    connected.mono_us = 230;
    connected.utc_us = 150;
    CHECK(!ppv2_station_media_promote(&late, 220, &connected));
    connected.utc_us = 130;
    connected.mono_cutoff_us = 301;
    CHECK(!ppv2_station_media_promote(&late, 220, &connected));
    connected.mono_cutoff_us = 300;
    CHECK(!ppv2_station_media_promote(&lease, 150, &connected));
    CHECK(ppv2_station_media_promote(&lease, 220, &connected));
    CHECK(!ppv2_station_media_promote(&lease, 225, &connected));
    CHECK(!ppv2_station_media_expired(&lease, 151, 251));
    CHECK(!ppv2_station_media_expired(&lease, 219, 299));
    CHECK(ppv2_station_media_expired(&lease, 220, 299));
    CHECK(ppv2_station_media_expired(&lease, 219, 300));
    puts("PASS connected media promotes once before setup and preserves the original monotonic cap");
}

static void test_connected_end_windows(void)
{
    ppv2_station_media_lease lease = {0};
    const ppv2_station_join_window setup = {.utc_us = 100, .mono_us = 200,
        .mono_cutoff_us = 250, .original_mono_cutoff_us = 300};
    const ppv2_station_join_window connected = {.utc_us = 130, .mono_us = 230,
        .mono_cutoff_us = 290, .original_mono_cutoff_us = 300};

    CHECK(!ppv2_station_media_end_during_setup(&lease, 99, 199));
    CHECK(!ppv2_station_media_end_after_setup(&lease, 150, 220, 150, 250));
    CHECK(ppv2_station_media_setup(&lease, 150, &setup));
    CHECK(ppv2_station_media_end_during_setup(&lease, 149, 249));
    CHECK(!ppv2_station_media_end_after_setup(&lease, 150, 220, 150, 250));
    CHECK(ppv2_station_media_promote(&lease, 220, &connected));

    CHECK(lease.setup_mono_us == 250 && lease.deadline_mono_us == 290);
    CHECK(ppv2_station_media_end_during_setup(&lease, 149, 249));
    CHECK(!ppv2_station_media_end_during_setup(&lease, 150, 249));
    CHECK(!ppv2_station_media_end_during_setup(&lease, 149, 250));
    CHECK(!ppv2_station_media_end_during_setup(&lease, 99, 249));
    CHECK(!ppv2_station_media_end_during_setup(&lease, 149, 199));

    CHECK(!ppv2_station_media_end_after_setup(&lease, 150, 220, 149, 250));
    CHECK(!ppv2_station_media_end_after_setup(&lease, 150, 220, 150, 249));
    CHECK(!ppv2_station_media_end_after_setup(&lease, 149, 220, 150, 250));
    CHECK(!ppv2_station_media_end_after_setup(&lease, 150, 221, 150, 250));
    CHECK(ppv2_station_media_end_after_setup(&lease, 150, 220, 150, 250));
    CHECK(ppv2_station_media_end_after_setup(&lease, 150, 220, 219, 289));
    CHECK(!ppv2_station_media_end_after_setup(&lease, 150, 220, 220, 289));
    CHECK(!ppv2_station_media_end_after_setup(&lease, 150, 220, 219, 290));
    puts("PASS physical End uses separate original setup and exact promoted media windows");
}

static void test_system_clock(void)
{
    struct timespec now;
    int64_t utc;
    int64_t committed = 0;
    ppv2_station_guard *guard = ppv2_station_guard_create(boot);
    CHECK(guard != NULL);
    CHECK(clock_gettime(CLOCK_REALTIME, &now) == 0);
    utc = (int64_t)now.tv_sec * 1000000 + now.tv_nsec / 1000;
    CHECK(ppv2_station_open(guard, boot, generation) == PPV2_STATION_OK);
    CHECK(ppv2_station_arm(guard, &scope, utc + 12000000) == PPV2_STATION_OK);
    CHECK(ppv2_station_prepare(guard, &scope, &transaction) == PPV2_STATION_OK);
    CHECK(ppv2_station_commit(guard, &scope, &transaction, &committed) == PPV2_STATION_OK);
    CHECK(utc <= committed && committed < utc + 12000000);
    ppv2_station_guard_destroy(guard);
    puts("PASS system clock commitment returns its bounded UTC sample");
}

int main(void)
{
    test_exact_and_replay();
    test_deadlines();
    test_recipient_join_deadline();
    test_clock_bracket();
    test_retire();
    test_terminal_before_commit();
    test_revoke_ordering();
    test_capacity();
    test_generation_capacity();
    test_early_control();
    test_connected_media_lease();
    test_connected_end_windows();
    test_system_clock();
    return EXIT_SUCCESS;
}
