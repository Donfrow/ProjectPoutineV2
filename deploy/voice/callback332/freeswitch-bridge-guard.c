/* Included by the staged v4 FreeSWITCH guard. The v3 source remains unchanged. */

SWITCH_DECLARE(switch_status_t) switch_poutine_uuid_bridge(const char *agent, const char *recipient, const char *attempt);

static cb_permit_t *cb_bridge_pair(const char *agent, const char *recipient, int *protected)
{
	size_t i;
	*protected = 0;
	for (i = 0; i < cb_count; i++) {
		cb_permit_t *p = &cb_permits[i];
		if (!strcmp(agent, p->agent) && !strcmp(recipient, p->recipient)) {
			*protected = 1;
			return p;
		}
		if (!strcmp(agent, p->agent) || !strcmp(agent, p->recipient) ||
			!strcmp(recipient, p->agent) || !strcmp(recipient, p->recipient)) *protected = 1;
	}
	return NULL;
}

SWITCH_DECLARE(int) switch_poutine_bridge_protected(const char *agent, const char *recipient)
{
	int protected;
	pthread_mutex_lock(&cb_lock);
	cb_bridge_pair(agent, recipient, &protected);
	pthread_mutex_unlock(&cb_lock);
	return protected;
}

/* The private UUID bridge path must consume this exact dispatch token before
 * the stock UUID setup may change either channel. Ordinary UUID bridge has no token. */
SWITCH_DECLARE(int) switch_poutine_bridge_schedule(const char *agent, const char *recipient, const char *attempt)
{
	cb_permit_t *p;
	int protected, result = 0;
	pthread_mutex_lock(&cb_lock);
	p = cb_bridge_pair(agent, recipient, &protected);
	if (protected || attempt) {
		result = -1;
		if (p && attempt && !strcmp(p->attempt, attempt) && p->bridge_requested && !p->bridge_scheduled &&
			p->bound && p->sent && !p->revoked && !cb_expired(p)) {
			p->bridge_scheduled = 1;
			result = 1;
		}
	}
	pthread_mutex_unlock(&cb_lock);
	return result;
}

/* The real native UUID executor is the only caller. This is a second one-shot
 * claim, stored outside the session state native UUID bridge resets. */
SWITCH_DECLARE(int) switch_poutine_bridge_enter(const char *agent, const char *recipient)
{
	cb_permit_t *p;
	int protected, result = 0;
	pthread_mutex_lock(&cb_lock);
	p = cb_bridge_pair(agent, recipient, &protected);
	if (protected) {
		result = -1;
		if (p && p->bridge_scheduled && !p->bridge_entered) {
			p->bridge_entered = 1;
			result = 1;
		}
	}
	pthread_mutex_unlock(&cb_lock);
	return result;
}

SWITCH_DECLARE(int) switch_poutine_bridge_wait(const char *agent, const char *recipient)
{
	cb_permit_t *p;
	int protected, result = 0;
	int64_t until, now;
	const struct timespec check = {0, 5000000};
	pthread_mutex_lock(&cb_lock);
	p = cb_bridge_pair(agent, recipient, &protected);
	if (!p || !p->bridge_entered || p->bridge_committed) goto done;
	if (p->bridge_blocked) {
		p->bridge_status = "bridge-waiting";
		until = cb_time(CLOCK_MONOTONIC) + 12 * CB_SECOND;
		do {
			pthread_mutex_unlock(&cb_lock);
			nanosleep(&check, NULL);
			pthread_mutex_lock(&cb_lock);
			now = cb_time(CLOCK_MONOTONIC);
		} while (p->bridge_blocked && now >= 0 && now < until);
		if (p->bridge_blocked) {
			p->revoked = 1;
			p->bridge_denial = "bridge-denied-barrier";
			goto done;
		}
	}
	result = 1;
done:
	pthread_mutex_unlock(&cb_lock);
	return result;
}

SWITCH_DECLARE(int) switch_poutine_bridge_commit(const char *agent, const char *recipient, int live_answered,
	char attempt[CB_UUID_SIZE], int64_t *commit_utc)
{
	cb_permit_t *p;
	int protected, result = 0;
	pthread_mutex_lock(&cb_lock);
	p = cb_bridge_pair(agent, recipient, &protected);
	if (!p || !p->bridge_entered || p->bridge_blocked || p->bridge_committed) goto done;
	if (p->revoked || !live_answered) {
		p->bridge_denial = "bridge-denied-terminal";
	} else {
		int64_t utc = cb_time(CLOCK_REALTIME);
		int64_t mono = cb_time(CLOCK_MONOTONIC);
		if (utc < 0 || mono < 0 || utc >= p->utc_cutoff || mono >= p->mono_cutoff) {
			p->bridge_denial = "bridge-denied-expired";
		} else if (p->bound && p->sent && !p->post_clock) {
			p->bridge_committed = 1;
			p->bridge_status = "bridge-committed";
			memcpy(attempt, p->attempt, CB_UUID_SIZE);
			*commit_utc = utc;
			result = 1;
		}
	}
done:
	pthread_mutex_unlock(&cb_lock);
	return result;
}

/* Expose denial only after the native bridge thread has cleaned up its
 * speculative channel fields. The immutable attempted/requested fence stays. */
SWITCH_DECLARE(void) switch_poutine_bridge_finish_denial(const char *agent, const char *recipient)
{
	cb_permit_t *p;
	int protected;
	pthread_mutex_lock(&cb_lock);
	p = cb_bridge_pair(agent, recipient, &protected);
	if (p && p->bridge_scheduled && !p->bridge_committed) {
		p->bridge_status = p->bridge_denial ? p->bridge_denial : "bridge-denied-terminal";
	}
	pthread_mutex_unlock(&cb_lock);
}

static const char *cb_bridge_request(const char *attempt, const char *mode)
{
	cb_permit_t *p;
	char agent[CB_UUID_SIZE], recipient[CB_UUID_SIZE];
	int blocked = !strcmp(mode, "block");
	const char *result = "-ERR unknown-permit";
	if (!cb_uuid(attempt) || (!blocked && strcmp(mode, "ready"))) return "-ERR invalid-bridge";
	pthread_mutex_lock(&cb_lock);
	p = cb_find(attempt, 0);
	if (!p) goto done;
	if (p->bridge_requested) {
		result = "-ERR bridge-already-requested";
		goto done;
	}
	if (!p->bound || !p->sent || p->post_clock || p->revoked || cb_expired(p)) {
		result = "-ERR bridge-denied";
		goto done;
	}
	p->bridge_requested = 1;
	p->bridge_blocked = blocked;
	p->bridge_status = "bridge-queued";
	memcpy(agent, p->agent, CB_UUID_SIZE);
	memcpy(recipient, p->recipient, CB_UUID_SIZE);
	pthread_mutex_unlock(&cb_lock);
	/* The native implementation locates sessions and schedules their state
	 * transitions outside cb_lock. A failed dispatch remains one-shot. */
	if (switch_poutine_uuid_bridge(agent, recipient, attempt) == SWITCH_STATUS_SUCCESS) return "+OK bridge-queued";
	pthread_mutex_lock(&cb_lock);
	p->bridge_status = "bridge-denied-dispatch";
	result = "-ERR bridge-denied-dispatch";
done:
	pthread_mutex_unlock(&cb_lock);
	return result;
}
