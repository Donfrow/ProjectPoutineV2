/* Isolated 3.32 qualification only. Included by switch_channel.c so that
 * registration and revocation share the native channel state transition. */
#include <arpa/inet.h>
#include <errno.h>
#include <pthread.h>
#include <stdint.h>
#include <sys/socket.h>
#include <time.h>

#define CB_CAPACITY 64
#define CB_UUID_SIZE 37
#define CB_BRANCH_SIZE 128
#define CB_SECOND 1000000LL

typedef struct {
	char agent[CB_UUID_SIZE];
	char attempt[CB_UUID_SIZE];
	char recipient[CB_UUID_SIZE];
	char branch[CB_BRANCH_SIZE];
	unsigned int cseq;
	int64_t utc_cutoff, mono_cutoff;
	int blocked, post_clock, revoked, bound, attempted, sent;
	const char *status;
} cb_permit_t;

/* A disposable boot has deliberately bounded, non-evicting tombstones.
 * Ordering: channel state_mutex -> cb_lock. The Sofia path acquires cb_lock
 * alone and never calls session, channel, logging, or event APIs under it. */
static pthread_mutex_t cb_lock = PTHREAD_MUTEX_INITIALIZER;
static cb_permit_t cb_permits[CB_CAPACITY];
static size_t cb_count;

static int64_t cb_time(clockid_t clock)
{
	struct timespec now;
	if (clock_gettime(clock, &now)) return -1;
	return (int64_t) now.tv_sec * CB_SECOND + now.tv_nsec / 1000;
}

static int cb_expired(const cb_permit_t *permit)
{
	int64_t utc = cb_time(CLOCK_REALTIME), mono = cb_time(CLOCK_MONOTONIC);
	return utc < 0 || mono < 0 || utc >= permit->utc_cutoff || mono >= permit->mono_cutoff;
}

static int cb_uuid(const char *id)
{
	int i;
	if (!id || strlen(id) != CB_UUID_SIZE - 1) return 0;
	for (i = 0; i < CB_UUID_SIZE - 1; i++) {
		char c = id[i];
		if (i == 8 || i == 13 || i == 18 || i == 23) {
			if (c != '-') return 0;
		} else if (!((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f'))) {
			return 0;
		}
	}
	return 1;
}

static cb_permit_t *cb_find(const char *id, int recipient)
{
	size_t i;
	for (i = 0; i < cb_count; i++) {
		cb_permit_t *p = &cb_permits[i];
		if (!strcmp(id, recipient ? p->recipient : p->attempt)) return p;
	}
	return NULL;
}

/* Called while the Agent channel's state_mutex is held, before terminal commit. */
static void cb_revoke_channel(switch_channel_t *channel)
{
	const char *uuid;
	size_t i;
	if (!channel->session) return;
	uuid = switch_core_session_get_uuid(channel->session);
	pthread_mutex_lock(&cb_lock);
	for (i = 0; uuid && i < cb_count; i++) {
		cb_permit_t *p = &cb_permits[i];
		if (!strcmp(uuid, p->agent) || !strcmp(uuid, p->recipient)) p->revoked = 1;
	}
	pthread_mutex_unlock(&cb_lock);
}

/* Called from the native outbound B session, before NUA queues its first INVITE. */
SWITCH_DECLARE(int) switch_poutine_callback_bind_recipient(const char *recipient, const char *attempt, const char *call_id)
{
	cb_permit_t *p;
	int allowed = 0;
	if (!cb_uuid(recipient) || !cb_uuid(attempt) || !call_id || strcmp(recipient, call_id)) return 0;
	pthread_mutex_lock(&cb_lock);
	p = cb_find(recipient, 1);
	if (p && !p->bound && !p->revoked && !cb_expired(p) && !strcmp(attempt, p->attempt)) {
		p->bound = 1;
		allowed = 1;
	}
	pthread_mutex_unlock(&cb_lock);
	return allowed;
}

SWITCH_DECLARE(int) switch_poutine_callback_teardown_allowed(const char *call_id)
{
	cb_permit_t *p;
	int allowed;
	if (!cb_uuid(call_id)) return 0;
	pthread_mutex_lock(&cb_lock);
	p = cb_find(call_id, 1);
	allowed = p && p->bound && p->attempted;
	pthread_mutex_unlock(&cb_lock);
	return allowed;
}

static int cb_socket(int fd, const struct msghdr *msg)
{
	struct sockaddr_in src;
	const struct sockaddr_in *dst;
	socklen_t len = sizeof(src);
	int type;
	socklen_t type_len = sizeof(type);
	if (!msg || !msg->msg_name || msg->msg_namelen != sizeof(*dst) || msg->msg_control || msg->msg_controllen) return 0;
	dst = (const struct sockaddr_in *) msg->msg_name;
	return dst->sin_family == AF_INET && dst->sin_addr.s_addr == htonl(INADDR_LOOPBACK) && dst->sin_port == htons(5078)
		&& getsockname(fd, (struct sockaddr *) &src, &len) == 0 && len == sizeof(src)
		&& src.sin_family == AF_INET && src.sin_addr.s_addr == htonl(INADDR_LOOPBACK) && src.sin_port == htons(5072)
		&& getsockopt(fd, SOL_SOCKET, SO_TYPE, &type, &type_len) == 0 && type == SOCK_DGRAM;
}

SWITCH_DECLARE(int) switch_poutine_callback_send(const char *call_id, const char *branch, unsigned int cseq, int fd, const struct msghdr *msg)
{
	cb_permit_t *p;
	int result = -1, error = ECANCELED;
	int64_t until, now;
	const struct timespec check = {0, 5000000};
	if (!cb_uuid(call_id) || !branch || strncmp(branch, "z9hG4bK", 7) || strlen(branch) >= CB_BRANCH_SIZE || !cseq || !cb_socket(fd, msg)) {
		errno = ECANCELED;
		return -1;
	}
	pthread_mutex_lock(&cb_lock);
	p = cb_find(call_id, 1);
	if (!p || !p->bound) goto deny;
	if (p->blocked && !p->attempted) {
		p->status = "waiting";
		until = cb_time(CLOCK_MONOTONIC) + 12 * CB_SECOND;
		do {
			pthread_mutex_unlock(&cb_lock);
			nanosleep(&check, NULL);
			pthread_mutex_lock(&cb_lock);
			now = cb_time(CLOCK_MONOTONIC);
		} while (p->blocked && now >= 0 && now < until);
		if (p->blocked) {
			p->revoked = 1;
			p->status = "denied-barrier";
			goto deny;
		}
	}
	if (p->revoked) {
		p->status = "denied-terminal";
		goto deny;
	}
	if (p->attempted && (!p->sent || p->cseq != cseq || strcmp(p->branch, branch))) {
		p->status = "denied-transaction";
		goto deny;
	}
	if (cb_expired(p)) {
		p->status = "denied-expired";
		goto deny;
	}
	if (!p->attempted) {
		p->attempted = 1;
		p->cseq = cseq;
		memcpy(p->branch, branch, strlen(branch) + 1);
		if (p->post_clock) {
			/* Deliberately widens the userspace scheduler gap for the negative
			 * timing control. This mode belongs to the disposable build only. */
			int64_t remaining = p->mono_cutoff - cb_time(CLOCK_MONOTONIC) + 30000;
			if (remaining > 0 && remaining < 4 * CB_SECOND) {
				struct timespec pause = {remaining / CB_SECOND, remaining % CB_SECOND * 1000};
				while (nanosleep(&pause, &pause) && errno == EINTR) {}
			}
		}
	}
	/* One syscall. Sofia's ordinary su_vsend retries EAGAIN internally. */
	result = (int) sendmsg(fd, msg, MSG_DONTWAIT | MSG_NOSIGNAL);
	if (result > 0) {
		p->sent = 1;
		p->status = p->post_clock ? "sent-after-test-pause" : "sent";
	} else {
		error = errno;
		p->revoked = 1;
		p->status = "denied-send";
	}
deny:
	pthread_mutex_unlock(&cb_lock);
	if (result < 0) errno = error;
	return result;
}

static const char *cb_arm(const char *agent, const char *attempt, const char *recipient, const char *deadline, const char *mode)
{
	char *end;
	int64_t cutoff, mono, utc;
	switch_core_session_t *session;
	switch_channel_t *channel;
	const char *status = "-ERR agent-not-live";
	const char *marker, *binding;
	int blocked = !strcmp(mode, "block"), post_clock = !strcmp(mode, "post-clock");
	if (!cb_uuid(agent) || !cb_uuid(attempt) || !cb_uuid(recipient)
		|| !strcmp(agent, recipient) || !strcmp(agent, attempt) || !strcmp(attempt, recipient)
		|| (!blocked && !post_clock && strcmp(mode, "ready"))) return "-ERR invalid-arm";
	errno = 0;
	cutoff = strtoll(deadline, &end, 10);
	if (end == deadline || *end || errno || cutoff <= 0) return "-ERR invalid-deadline";
	session = switch_core_session_locate(agent);
	if (!session) return status;
	channel = switch_core_session_get_channel(session);
	marker = switch_channel_get_variable(channel, "poutine_voice_observer");
	binding = switch_channel_get_variable(channel, "poutine_callback_attempt");
	if (!marker || strcmp(marker, "v2-station") || !binding || strcmp(binding, attempt)) goto unlock_session;
	switch_mutex_lock(channel->state_mutex);
	if (channel->state >= CS_HANGUP || (channel->opaque_flags & OCF_HANGUP) || !switch_channel_test_flag(channel, CF_ANSWERED)) goto unlock_state;
	pthread_mutex_lock(&cb_lock);
	mono = cb_time(CLOCK_MONOTONIC);
	utc = cb_time(CLOCK_REALTIME);
	if (mono < 0 || utc < 0 || cutoff <= utc || cutoff - utc > (post_clock ? 3 : 30) * CB_SECOND) {
		status = "-ERR invalid-deadline";
	} else if (cb_count == CB_CAPACITY || cb_find(attempt, 0) || cb_find(recipient, 1)) {
		status = "-ERR permit-unavailable";
	} else {
		size_t i;
		for (i = 0; i < cb_count; i++) {
			if (!strcmp(agent, cb_permits[i].agent)) break;
		}
		if (i == cb_count) {
			cb_permit_t *p = &cb_permits[cb_count++];
			memcpy(p->agent, agent, CB_UUID_SIZE);
			memcpy(p->attempt, attempt, CB_UUID_SIZE);
			memcpy(p->recipient, recipient, CB_UUID_SIZE);
			p->utc_cutoff = cutoff;
			p->mono_cutoff = mono + (cutoff - utc);
			p->blocked = blocked;
			p->post_clock = post_clock;
			p->status = "armed";
			status = "+OK armed";
		} else {
			status = "-ERR agent-already-bound";
		}
	}
	pthread_mutex_unlock(&cb_lock);
unlock_state:
	switch_mutex_unlock(channel->state_mutex);
unlock_session:
	switch_core_session_rwunlock(session);
	return status;
}

SWITCH_DECLARE(const char *) switch_poutine_callback_control(const char *command, char **argv, int argc)
{
	cb_permit_t *p;
	const char *result = "-ERR unknown-permit";
	if (!strcmp(command, "arm") && argc == 5) return cb_arm(argv[0], argv[1], argv[2], argv[3], argv[4]);
	if (argc != 1 || !cb_uuid(argv[0])) return "-ERR invalid-command";
	pthread_mutex_lock(&cb_lock);
	p = cb_find(argv[0], 0);
	if (p && !strcmp(command, "status")) {
		/* Status is a fixed enum string. The API supplies the +OK prefix. */
		result = p->status;
	} else if (p && !strcmp(command, "release")) {
		if (p->blocked) {
			p->blocked = 0;
			p->status = "released";
			result = "+OK released";
		} else {
			result = "-ERR not-blocked";
		}
	} else if (p && !strcmp(command, "cancel")) {
		p->revoked = 1;
		result = "+OK cancelled";
	} else if (p && !strcmp(command, "check-bridge")) {
		result = p->sent && !p->post_clock && !p->revoked && !cb_expired(p) ? "+OK bridge-allowed" : "-ERR bridge-denied";
	}
	pthread_mutex_unlock(&cb_lock);
	return result;
}
