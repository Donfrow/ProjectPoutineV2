package operations

// HRP-2. Bucket on event time, never ingestion time. Go supplies the actual
// UTC cuts for each local date, so the two occurrences of a repeated hour
// cannot collapse into one. The only SQL fragments are constants.
var analysisSQL = map[string]string{
	"queues": entryCohort + visitStages + performanceMetrics + `,
		count(*) FROM samples GROUP BY bucket,queue_id,name
		ORDER BY bucket DESC,lower(name),queue_id LIMIT $6`,
	"agents": pickupCohort + visitStages + performanceMetrics + `,
		coalesce(agent_id::text,''),coalesce(agent_name,''),count(sent)
		FROM samples GROUP BY bucket,queue_id,name,agent_id,agent_name
		ORDER BY bucket DESC,lower(name),queue_id,lower(agent_name),agent_id LIMIT $6`,
	"abandonment":  entryCohort + lossMetrics,
	"transfers":    transferMetrics,
	"dispositions": dispositionMetrics,
	"reviews":      reviewMetrics,
}

const cohortFields = `WITH cohort AS (
	SELECT width_bucket(e.occurred_at,$4::timestamptz[]) AS bucket,
	       i.queue_id,q.name,e.interaction_id AS task_id,e.occurred_at AS anchor,`

const cohortTables = `
	FROM v2_history.events e
	JOIN v2_routing.interactions i ON i.tenant_id=e.tenant_id AND i.id=e.interaction_id
	JOIN v2_routing.queues q ON q.tenant_id=i.tenant_id AND q.id=i.queue_id`

const cohortWindow = `
	WHERE e.tenant_id=$1 AND e.occurred_at>=$2 AND e.occurred_at<$3
	  AND ($5::uuid IS NULL OR i.queue_id=$5)`

// The metadata read is restricted to a projected event. Keeping the join
// optional preserves the unknown group for a missing historical binding.
const eventMetadata = `
	LEFT JOIN LATERAL v2_routing.report_task_v1(e.interaction_id,e.revision,e.kind) m ON true`

const entryCohort = cohortFields + `NULL::uuid AS agent_id,NULL::text AS agent_name` +
	cohortTables + cohortWindow + `
	  AND e.revision=1 AND e.kind IN ('interaction.enqueued','interaction.voice_transfer_arrived')
)`

const pickupCohort = cohortFields + `m.agent_id,m.agent_name` +
	cohortTables + eventMetadata + cohortWindow + `
	  AND e.kind IN ('offer.accepted','interaction.voice_bridged')
	  AND ($7='' OR strpos(lower(m.agent_name),lower($7))>0)
	  AND ($8='' OR m.channel=$8)
)`

// A routed task has one entry and at most one pickup, confirmed finish,
// wrap-up and completion. A transfer starts a new task. Check revision and
// time order separately on each measured span. An unconfirmed media end
// begins wrap-up, but cannot supply an elapsed handling duration.
const visitStages = `,samples AS (
	SELECT c.*,s.picked,s.done,s.sent,
	   CASE WHEN s.picked>=s.entered THEN extract(epoch FROM s.picked-s.entered) END AS wait_s,
	   CASE WHEN s.finish>=s.picked AND s.finish_rev>s.pickup_rev
	        THEN extract(epoch FROM s.finish-s.picked) END AS handling_s,
	   CASE WHEN s.done>=s.wrapped AND s.done_rev>s.wrap_rev
	        THEN extract(epoch FROM s.done-s.wrapped) END AS wrap_s
	FROM cohort c
	CROSS JOIN LATERAL (
		SELECT
			max(occurred_at) FILTER(WHERE revision=1 AND kind IN ('interaction.enqueued','interaction.voice_transfer_arrived')) AS entered,
			max(occurred_at) FILTER(WHERE kind IN ('offer.accepted','interaction.voice_bridged')) AS picked,
			max(revision) FILTER(WHERE kind IN ('offer.accepted','interaction.voice_bridged')) AS pickup_rev,
			max(occurred_at) FILTER(WHERE kind IN ('interaction.wrap_up','interaction.voice_transferred')) AS finish,
			max(revision) FILTER(WHERE kind IN ('interaction.wrap_up','interaction.voice_transferred')) AS finish_rev,
			max(occurred_at) FILTER(WHERE kind IN ('interaction.wrap_up','interaction.voice_wrap_unconfirmed')) AS wrapped,
			max(revision) FILTER(WHERE kind IN ('interaction.wrap_up','interaction.voice_wrap_unconfirmed')) AS wrap_rev,
			max(occurred_at) FILTER(WHERE kind='interaction.completed') AS done,
			max(revision) FILTER(WHERE kind='interaction.completed') AS done_rev,
			max(occurred_at) FILTER(WHERE kind='interaction.voice_transferred') AS sent
		FROM v2_history.events WHERE tenant_id=$1 AND interaction_id=c.task_id
	) s
)`

const performanceMetrics = `
SELECT bucket,queue_id,name,count(picked),count(done),
       avg(wait_s)::float8,count(wait_s),avg(handling_s)::float8,count(handling_s),
       avg(wrap_s)::float8,count(wrap_s)`

// A switch timeout is not caller abandonment. Missing or contradictory
// outcomes supply neither a known pickup nor a known abandonment.
const lossMetrics = `,outcomes AS (
	SELECT c.*,s.kind,
	       CASE WHEN s.kind='interaction.abandoned' AND s.at_time>=c.anchor
	            THEN extract(epoch FROM s.at_time-c.anchor) END AS wait_s
	FROM cohort c
	CROSS JOIN LATERAL (
		SELECT CASE WHEN count(*)=1 THEN min(kind) END AS kind,min(occurred_at) AS at_time
		FROM v2_history.events WHERE tenant_id=$1 AND interaction_id=c.task_id
		  AND kind IN ('offer.accepted','interaction.voice_bridged','interaction.abandoned','interaction.voice_timed_out')
	) s
)
SELECT bucket,queue_id,name,count(*),
       count(*) FILTER(WHERE kind IN ('offer.accepted','interaction.voice_bridged')),
       count(*) FILTER(WHERE kind='interaction.abandoned'),
       count(*) FILTER(WHERE kind='interaction.voice_timed_out'),
       avg(wait_s)::float8,count(wait_s)
FROM outcomes GROUP BY bucket,queue_id,name
ORDER BY bucket DESC,lower(name),queue_id LIMIT $6`

// Match only the immediate, projected destination. A subsequent transfer
// appears as forwarded here and as its own source in its own time bucket.
const transferMetrics = cohortFields + `m.destination_id` +
	cohortTables + eventMetadata + cohortWindow + `
	  AND e.kind='interaction.voice_transferred'
),hops AS (
	SELECT c.*,dest.id AS dest_id,dest.name AS dest_name,s.outcome,s.picked,
	       CASE WHEN s.picked>=s.arrived THEN extract(epoch FROM s.picked-s.arrived) END AS wait_s
	FROM cohort c
	LEFT JOIN v2_routing.interactions i ON i.tenant_id=$1 AND i.id=c.destination_id
	LEFT JOIN v2_routing.queues dest ON dest.tenant_id=i.tenant_id AND dest.id=i.queue_id
	CROSS JOIN LATERAL (
		SELECT max(occurred_at) FILTER(WHERE kind='interaction.voice_transfer_arrived' AND revision=1) AS arrived,
		       max(occurred_at) FILTER(WHERE kind='interaction.voice_bridged') AS picked,
		       (array_agg(kind ORDER BY revision DESC) FILTER(WHERE kind IN
		          ('interaction.completed','interaction.voice_transferred','interaction.abandoned','interaction.voice_timed_out')))[1] AS outcome
		FROM v2_history.events WHERE tenant_id=$1 AND interaction_id=c.destination_id
	) s
)
SELECT bucket,queue_id,name,coalesce(dest_id::text,''),coalesce(dest_name,''),
       count(*),count(picked),count(*) FILTER(WHERE outcome='interaction.completed'),
       count(*) FILTER(WHERE outcome='interaction.voice_transferred'),
       count(*) FILTER(WHERE outcome IN ('interaction.abandoned','interaction.voice_timed_out')),
       avg(wait_s)::float8,count(wait_s)
FROM hops GROUP BY bucket,queue_id,name,dest_id,dest_name
ORDER BY bucket DESC,lower(name),queue_id,lower(dest_name),dest_id LIMIT $6`

const dispositionMetrics = cohortFields +
	`m.disposition_id,m.disposition_label,coalesce(m.receipt,false) AS recorded` +
	cohortTables + eventMetadata + cohortWindow + `
	  AND e.kind='interaction.completed'
)
SELECT bucket,queue_id,name,coalesce(disposition_id,''),coalesce(disposition_label,''),recorded,count(*)
FROM cohort GROUP BY bucket,queue_id,name,disposition_id,disposition_label,recorded
ORDER BY bucket DESC,lower(name),queue_id,disposition_label,disposition_id,recorded LIMIT $6`

// Coverage uses distinct recorded segments having at least one currently
// submitted review. Submission count and mean score have their own cohort.
// A later reopen suppresses the old submission even outside the date filter.
const reviewMetrics = `WITH current_reviews AS (
	SELECT f.task_id,f.leg_id,f.segment_id,f.recorded_at,f.submitted_at,f.score,
	       CASE WHEN $5::uuid IS NOT NULL THEN q.id::text ELSE '' END AS queue_id,
	       CASE WHEN $5::uuid IS NOT NULL THEN q.name ELSE '' END AS name
	FROM v2_history.review_facts f
	JOIN v2_routing.interactions i ON i.tenant_id=f.tenant_id AND i.id=f.task_id
	JOIN v2_routing.queues q ON q.tenant_id=i.tenant_id AND q.id=i.queue_id
	WHERE f.tenant_id=$1 AND ($5::uuid IS NULL OR i.queue_id=$5)
	  AND ((f.recorded_at>=$2 AND f.recorded_at<$3) OR (f.submitted_at>=$2 AND f.submitted_at<$3))
	  AND NOT EXISTS (
	    SELECT FROM v2_history.review_facts newer
	    WHERE newer.tenant_id=f.tenant_id AND newer.task_id=f.task_id AND newer.leg_id=f.leg_id
	      AND newer.segment_id=f.segment_id AND newer.evaluator_id=f.evaluator_id
	      AND newer.card_id=f.card_id AND newer.revision>f.revision
	  )
),observations AS (
	SELECT f.*,o.recording,width_bucket(o.observed_at,$4::timestamptz[]) AS bucket
	FROM current_reviews f
	CROSS JOIN LATERAL (VALUES(true,f.recorded_at),(false,f.submitted_at)) o(recording,observed_at)
	WHERE o.observed_at>=$2 AND o.observed_at<$3
)
SELECT bucket,queue_id,name,
       count(DISTINCT (task_id,leg_id,segment_id)) FILTER(WHERE recording),
       count(DISTINCT (task_id,leg_id,segment_id)) FILTER(WHERE recording AND submitted_at IS NOT NULL),
       count(*) FILTER(WHERE NOT recording),avg(score) FILTER(WHERE NOT recording)
FROM observations GROUP BY bucket,queue_id,name ORDER BY bucket DESC LIMIT $6`
