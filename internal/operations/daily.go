package operations

import (
	"context"
	"database/sql"
	"time"
)

// Use the same Go zone database as CivilRange. Keep zero-event dates and
// apply the same half-open cutoffs as the aggregate in its read snapshot.
type DayReport struct {
	Date         string `json:"date"`
	Entered      int64  `json:"entered"`
	AcceptedLegs int64  `json:"acceptedLegs"`
	Completed    int64  `json:"completed"`
	Abandoned    int64  `json:"abandoned"`
}

func dayStarts(from, to time.Time, zone string) ([]time.Time, []DayReport, error) {
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return nil, nil, ErrInput
	}
	var cuts []time.Time
	var days []DayReport
	start := from
	for start.Before(to) {
		if len(days) == 31 {
			return nil, nil, ErrInput
		}
		local := start.In(loc)
		days = append(days, DayReport{Date: local.Format(time.DateOnly)})
		cuts = append(cuts, start.UTC())
		// Midnight can be missing or repeated. Find the first instant
		// outside this civil date without assuming a 24-hour interval.
		next := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, loc)
		isToday := func(instant time.Time) bool {
			date := instant.In(loc)
			return date.Year() == local.Year() && date.YearDay() == local.YearDay()
		}
		if !isToday(next.Add(-time.Second)) || isToday(next) {
			lo, hi := start.Unix(), to.Unix()
			for hi-lo > 1 {
				mid := lo + (hi-lo)/2
				if isToday(time.Unix(mid, 0)) {
					lo = mid
				} else {
					hi = mid
				}
			}
			next = time.Unix(hi, 0)
		}
		if !next.After(start) || next.After(to) {
			return nil, nil, ErrInput
		}
		start = next
	}
	return append(cuts, to.UTC()), days, nil
}

func dailyReports(ctx context.Context, tx *sql.Tx, tenant string, start, end time.Time, zone string) ([]DayReport, error) {
	cuts, days, err := dayStarts(start, end, zone)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `
		WITH periods AS (
			SELECT t AS first,lead(t) OVER(ORDER BY t) AS last
			FROM unnest($2::timestamptz[]) AS t
		)
		SELECT count(*) FILTER (WHERE e.kind='interaction.enqueued' AND e.revision=1),
			count(*) FILTER (WHERE e.kind IN ('offer.accepted','interaction.voice_bridged')),
			count(DISTINCT e.interaction_id) FILTER (WHERE e.kind='interaction.completed'),
			count(DISTINCT e.interaction_id) FILTER (WHERE e.kind='interaction.abandoned')
		FROM periods p LEFT JOIN v2_history.events e ON e.tenant_id=$1
			AND e.occurred_at>=p.first AND e.occurred_at<p.last
			AND e.kind IN ('interaction.enqueued','offer.accepted','interaction.voice_bridged','interaction.completed','interaction.abandoned')
		WHERE p.last IS NOT NULL GROUP BY p.first ORDER BY p.first`, tenant, cuts)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for i := range days {
		if !rows.Next() {
			if err = rows.Err(); err != nil {
				return nil, err
			}
			return nil, sql.ErrNoRows
		}
		d := &days[i]
		if err = rows.Scan(&d.Entered, &d.AcceptedLegs, &d.Completed, &d.Abandoned); err != nil {
			return nil, err
		}
	}
	return days, rows.Err()
}
