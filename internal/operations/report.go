package operations

import (
	"context"
	"database/sql"
	"time"
)

type Duration struct {
	AverageSeconds *float64 `json:"averageSeconds"`
	Measured       int64    `json:"measured"`
}

type Report struct {
	From             time.Time  `json:"from"`
	To               time.Time  `json:"to"`
	AsOf             time.Time  `json:"asOf"`
	LatestReceivedAt *time.Time `json:"latestReceivedAt"`
	Entered          int64      `json:"entered"`
	Completed        int64      `json:"completed"`
	Abandoned        int64      `json:"abandoned"`
	VoiceTimedOut    int64      `json:"voiceTimedOut"`
	VoiceInterrupted int64      `json:"voiceInterrupted"`
	Wait             Duration   `json:"wait"`
	Handling         Duration   `json:"handling"`
	WrapUp           Duration   `json:"wrapUp"`
}

// For microsecond-based event storage, round each exclusive/inclusive comparison
// point upward to the first stored instant at or after the requested timestamp.
func ceilingMicrosecond(t time.Time) time.Time {
	floor := t.Truncate(time.Microsecond)
	if floor.Equal(t) {
		return floor
	}
	return floor.Add(time.Microsecond)
}

func (s *Store) Report(ctx context.Context, tenant string, from, to time.Time) (Report, error) {
	if from.IsZero() || !to.After(from) || to.Sub(from) > 31*24*time.Hour {
		return Report{}, ErrInput
	}
	return tenantTx(ctx, s.reportingDB, tenant, true, func(tx *sql.Tx) (Report, error) {
		out := Report{From: from.UTC(), To: to.UTC()}
		var received sql.NullTime
		var wait, handling, wrap sql.NullFloat64
		err := tx.QueryRowContext(ctx, reportQuery, tenant, ceilingMicrosecond(from), ceilingMicrosecond(to)).Scan(
			&out.AsOf, &received, &out.Entered, &out.Completed, &out.Abandoned, &out.VoiceTimedOut, &out.VoiceInterrupted,
			&wait, &out.Wait.Measured, &handling, &out.Handling.Measured, &wrap, &out.WrapUp.Measured)
		if err != nil {
			return Report{}, err
		}
		out.AsOf = out.AsOf.UTC()
		if received.Valid {
			instant := received.Time.UTC()
			out.LatestReceivedAt = &instant
		}
		if wait.Valid {
			out.Wait.AverageSeconds = &wait.Float64
		}
		if handling.Valid {
			out.Handling.AverageSeconds = &handling.Float64
		}
		if wrap.Valid {
			out.WrapUp.AverageSeconds = &wrap.Float64
		}
		return out, nil
	})
}

// Cohort cutoffs apply to outcome counts and completion cohort
// selection. Life-cycle stages for a completed interaction can predate the range.
const reportQuery = `WITH completed AS (
	SELECT DISTINCT ON (interaction_id) interaction_id,revision,occurred_at FROM v2_history.events
	WHERE tenant_id = $1 AND kind = 'interaction.completed' AND occurred_at >= $2 AND occurred_at < $3
	ORDER BY interaction_id,revision DESC
), durations AS (
	SELECT
		CASE WHEN e.occurred_at <= a.occurred_at AND a.occurred_at <= c.occurred_at
		     THEN extract(epoch FROM a.occurred_at - e.occurred_at) END AS wait,
		CASE WHEN w.kind = 'interaction.wrap_up' AND a.revision < w.revision AND a.occurred_at <= w.occurred_at AND w.occurred_at <= c.occurred_at
		     THEN extract(epoch FROM w.occurred_at - a.occurred_at) END AS handling,
		CASE WHEN w.occurred_at <= c.occurred_at THEN extract(epoch FROM c.occurred_at - w.occurred_at) END AS wrap_up
	FROM completed AS c
	LEFT JOIN v2_history.events AS e ON e.tenant_id = $1 AND e.interaction_id = c.interaction_id
		AND e.kind = 'interaction.enqueued' AND e.revision = 1 AND e.revision < c.revision
	LEFT JOIN LATERAL (
		SELECT revision,occurred_at FROM v2_history.events AS ev
		WHERE ev.tenant_id = $1 AND ev.interaction_id = c.interaction_id
			AND ev.kind IN ('offer.accepted', 'interaction.voice_bridged') AND ev.revision < c.revision
		ORDER BY ev.revision DESC LIMIT 1
	) AS a ON TRUE
	LEFT JOIN LATERAL (
		SELECT revision,occurred_at,kind FROM v2_history.events AS ev
		WHERE ev.tenant_id = $1 AND ev.interaction_id = c.interaction_id
			AND ev.kind IN ('interaction.wrap_up', 'interaction.voice_wrap_unconfirmed') AND ev.revision < c.revision
		ORDER BY ev.revision DESC LIMIT 1
	) AS w ON TRUE
)
SELECT clock_timestamp(),(SELECT received_at FROM v2_history.events WHERE tenant_id = $1 ORDER BY received_at DESC LIMIT 1),
	(SELECT count(*) FROM v2_history.events WHERE tenant_id = $1 AND kind = 'interaction.enqueued' AND revision = 1
	 AND occurred_at >= $2 AND occurred_at < $3), count(*),
	(SELECT count(DISTINCT interaction_id) FROM v2_history.events WHERE tenant_id = $1 AND kind = 'interaction.abandoned'
	 AND occurred_at >= $2 AND occurred_at < $3),
	(SELECT count(DISTINCT interaction_id) FROM v2_history.events WHERE tenant_id = $1 AND kind = 'interaction.voice_timed_out'
	 AND occurred_at >= $2 AND occurred_at < $3),
	(SELECT count(DISTINCT interaction_id) FROM v2_history.events WHERE tenant_id = $1
	 AND kind IN ('interaction.interrupted', 'interaction.voice_end_unknown', 'interaction.voice_connect_failed',
	              'interaction.voice_wrap_unconfirmed') AND occurred_at >= $2 AND occurred_at < $3),
	avg(wait)::double precision,count(wait),avg(handling)::double precision,count(handling),avg(wrap_up)::double precision,count(wrap_up)
FROM durations`
