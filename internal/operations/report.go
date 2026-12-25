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

const maxReportQueues = 200

type QueueReport struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Visits           int64    `json:"visits"`
	TransferArrivals int64    `json:"transferArrivals"`
	TransferOuts     int64    `json:"transferOuts"`
	Pickups          int64    `json:"pickups"`
	Wait             Duration `json:"wait"`
	Handling         Duration `json:"handling"`
	WrapUp           Duration `json:"wrapUp"`
}

type Report struct {
	Daily              []DayReport   `json:"daily,omitempty"`
	Zone               string        `json:"zone,omitempty"`
	AcceptedLegs       int64         `json:"acceptedLegs"`
	Reviews            *ReviewCohort `json:"reviews"`
	Version            string        `json:"metricVersion"`
	From               time.Time     `json:"from"`
	To                 time.Time     `json:"to"`
	AsOf               time.Time     `json:"asOf"`
	LatestReceivedAt   *time.Time    `json:"latestReceivedAt"`
	Entered            int64         `json:"entered"`
	Completed          int64         `json:"completed"`
	Abandoned          int64         `json:"abandoned"`
	VoiceTimedOut      int64         `json:"voiceTimedOut"`
	VoiceInterrupted   int64         `json:"voiceInterrupted"`
	QueueVisits        int64         `json:"queueVisits"`
	TransferArrivals   int64         `json:"transferArrivals"`
	TransferOuts       int64         `json:"transferOuts"`
	VoicemailEntered   int64         `json:"voicemailEntered"`
	VoicemailAccepted  int64         `json:"voicemailAccepted"`
	VoicemailCompleted int64         `json:"voicemailCompleted"`
	LiveVoicePickups   int64         `json:"liveVoicePickups"`
	Wait               Duration      `json:"wait"`
	Handling           Duration      `json:"handling"`
	WrapUp             Duration      `json:"wrapUp"`
	Queues             []QueueReport `json:"queues"`
	QueuesTruncated    bool          `json:"queuesTruncated"`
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
	return s.report(ctx, tenant, from, to, "")
}

func (s *Store) ReportDates(ctx context.Context, tenant, first, last, zone string) (Report, error) {
	from, to, err := CivilRange(first, last, zone)
	if err != nil {
		return Report{}, err
	}
	return s.report(ctx, tenant, from, to, zone)
}

func (s *Store) report(ctx context.Context, tenant string, from, to time.Time, zone string) (Report, error) {
	return tenantTx(ctx, s.reportingDB, tenant, true, func(tx *sql.Tx) (Report, error) {
		out := Report{From: from.UTC(), To: to.UTC(), Version: "3.44.1"}
		var received sql.NullTime
		start, end := ceilingMicrosecond(from), ceilingMicrosecond(to)
		err := tx.QueryRowContext(ctx, reportQuery, tenant, start, end).Scan(
			&out.AsOf, &received, &out.Entered, &out.Completed, &out.Abandoned, &out.VoiceTimedOut, &out.VoiceInterrupted,
			&out.TransferArrivals, &out.TransferOuts, &out.Wait.AverageSeconds, &out.Wait.Measured,
			&out.Handling.AverageSeconds, &out.Handling.Measured, &out.WrapUp.AverageSeconds, &out.WrapUp.Measured)
		if err != nil {
			return Report{}, err
		}
		err = tx.QueryRowContext(ctx, `SELECT
			count(*) FILTER (WHERE i.work_kind='voicemail' AND e.kind='interaction.enqueued'),
			count(*) FILTER (WHERE i.work_kind='voicemail' AND e.kind='offer.accepted'),
			count(*) FILTER (WHERE i.work_kind='voicemail' AND e.kind='interaction.completed'),
			count(*) FILTER (WHERE i.work_kind='standard' AND e.kind='interaction.voice_bridged')
			FROM v2_history.events e JOIN v2_routing.interactions i ON i.tenant_id=e.tenant_id AND i.id=e.interaction_id
			WHERE e.tenant_id=$1 AND e.occurred_at>=$2 AND e.occurred_at<$3
			  AND e.kind IN ('interaction.enqueued','offer.accepted','interaction.completed','interaction.voice_bridged')`, tenant, start, end).
			Scan(&out.VoicemailEntered, &out.VoicemailAccepted, &out.VoicemailCompleted, &out.LiveVoicePickups)
		if err != nil {
			return Report{}, err
		}
		out.QueueVisits = out.Entered + out.TransferArrivals
		// Count pickup events by their immutable task/revision key independently
		// of optional review multiplicity and the queue display cap.
		var available bool
		if err = tx.QueryRowContext(ctx, `SELECT count(*),to_regclass('v2_history.review_facts') IS NOT NULL
		 FROM v2_history.events WHERE tenant_id=$1 AND occurred_at>=$2 AND occurred_at<$3
		 AND kind IN ('offer.accepted','interaction.voice_bridged')`, tenant, start, end).Scan(&out.AcceptedLegs, &available); err != nil {
			return Report{}, err
		}
		if available {
			out.Reviews = &ReviewCohort{}
			if err = tx.QueryRowContext(ctx, reviewQuery, tenant, start, end).Scan(&out.Reviews.Segments, &out.Reviews.Submitted, &out.Reviews.Average); err != nil {
				return Report{}, err
			}
		}
		out.AsOf = out.AsOf.UTC()
		if received.Valid {
			instant := received.Time.UTC()
			out.LatestReceivedAt = &instant
		}
		if zone != "" {
			out.Zone = zone
			out.Daily, err = dailyReports(ctx, tx, tenant, start, end, zone)
			if err != nil {
				return Report{}, err
			}
		}
		out.Queues, err = queueReports(ctx, tx, tenant, start, end)
		if len(out.Queues) > maxReportQueues {
			out.Queues = out.Queues[:maxReportQueues]
			out.QueuesTruncated = true
		}
		return out, err
	})
}

func queueReports(ctx context.Context, tx *sql.Tx, tenant string, start, end time.Time) ([]QueueReport, error) {
	rows, err := tx.QueryContext(ctx, queueReportQuery, tenant, start, end, maxReportQueues+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	queues := []QueueReport{}
	for rows.Next() {
		var queue QueueReport
		if err := rows.Scan(&queue.ID, &queue.Name, &queue.Visits, &queue.TransferArrivals, &queue.TransferOuts, &queue.Pickups,
			&queue.Wait.AverageSeconds, &queue.Wait.Measured, &queue.Handling.AverageSeconds, &queue.Handling.Measured,
			&queue.WrapUp.AverageSeconds, &queue.WrapUp.Measured); err != nil {
			return nil, err
		}
		queues = append(queues, queue)
	}
	return queues, rows.Err()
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
		AND e.kind IN ('interaction.enqueued', 'interaction.voice_transfer_arrived') AND e.revision = 1 AND e.revision < c.revision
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
	(SELECT count(*) FROM v2_history.events WHERE tenant_id = $1 AND kind = 'interaction.voice_transfer_arrived' AND revision = 1
	 AND occurred_at >= $2 AND occurred_at < $3),
	(SELECT count(*) FROM v2_history.events WHERE tenant_id = $1 AND kind = 'interaction.voice_transferred'
	 AND occurred_at >= $2 AND occurred_at < $3),
	avg(wait)::double precision,count(wait),avg(handling)::double precision,count(handling),avg(wrap_up)::double precision,count(wrap_up)
FROM durations`

// A queue visit uses the routed task's identity. Outcomes have their own UTC
// event cohorts, and a preceding stage of the same task may predate the window.
const queueReportQuery = `WITH window_events AS (
	SELECT i.queue_id,e.interaction_id,e.revision,e.kind,e.occurred_at
	FROM v2_history.events AS e
	JOIN v2_routing.interactions AS i ON i.tenant_id=e.tenant_id AND i.id=e.interaction_id
	WHERE e.tenant_id=$1 AND e.occurred_at >= $2 AND e.occurred_at < $3
	  AND e.kind IN ('interaction.enqueued','interaction.voice_transfer_arrived','offer.accepted','interaction.voice_bridged',
	                'interaction.voice_transferred','interaction.wrap_up','interaction.completed')
), visible_queues AS (
	SELECT q.id,q.name
	FROM v2_routing.queues AS q JOIN (SELECT DISTINCT queue_id FROM window_events) AS active ON active.queue_id=q.id
	WHERE q.tenant_id=$1 ORDER BY lower(q.name),q.id LIMIT $4
), samples AS (
	SELECT e.queue_id,e.kind,e.revision,
	       extract(epoch FROM (e.occurred_at - previous.occurred_at))::double precision AS elapsed
	FROM window_events AS e JOIN visible_queues AS q ON q.id=e.queue_id
	LEFT JOIN LATERAL (
		SELECT p.occurred_at FROM v2_history.events AS p
		WHERE p.tenant_id=$1 AND p.interaction_id=e.interaction_id AND p.revision<e.revision
		  AND p.kind IN ('interaction.enqueued','interaction.voice_transfer_arrived','offer.accepted','interaction.voice_bridged',
		                'interaction.wrap_up','interaction.voice_wrap_unconfirmed')
		  AND CASE
		    WHEN e.kind IN ('offer.accepted','interaction.voice_bridged')
		      THEN p.kind IN ('interaction.enqueued','interaction.voice_transfer_arrived') AND p.revision=1
		    WHEN e.kind IN ('interaction.voice_transferred','interaction.wrap_up')
		      THEN p.kind IN ('offer.accepted','interaction.voice_bridged')
		    WHEN e.kind='interaction.completed'
		      THEN p.kind IN ('interaction.wrap_up','interaction.voice_wrap_unconfirmed')
		    ELSE false END
		ORDER BY p.revision DESC LIMIT 1
	) AS previous ON previous.occurred_at <= e.occurred_at
)
SELECT q.id,q.name,
       count(*) FILTER (WHERE s.revision=1 AND s.kind IN ('interaction.enqueued','interaction.voice_transfer_arrived')),
       count(*) FILTER (WHERE s.revision=1 AND s.kind='interaction.voice_transfer_arrived'),
       count(*) FILTER (WHERE s.kind='interaction.voice_transferred'),
       count(*) FILTER (WHERE s.kind IN ('offer.accepted','interaction.voice_bridged')),
       avg(s.elapsed) FILTER (WHERE s.kind IN ('offer.accepted','interaction.voice_bridged')),
       count(s.elapsed) FILTER (WHERE s.kind IN ('offer.accepted','interaction.voice_bridged')),
       avg(s.elapsed) FILTER (WHERE s.kind IN ('interaction.voice_transferred','interaction.wrap_up')),
       count(s.elapsed) FILTER (WHERE s.kind IN ('interaction.voice_transferred','interaction.wrap_up')),
       avg(s.elapsed) FILTER (WHERE s.kind='interaction.completed'),
       count(s.elapsed) FILTER (WHERE s.kind='interaction.completed')
FROM visible_queues AS q JOIN samples AS s ON s.queue_id=q.id
GROUP BY q.id,q.name ORDER BY lower(q.name),q.id`
