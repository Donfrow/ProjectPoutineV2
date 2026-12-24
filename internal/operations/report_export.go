package operations

import (
	"bytes"
	"encoding/csv"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

type ReviewCohort struct {
	Segments  int64    `json:"segments"`
	Submitted int64    `json:"submitted"`
	Average   *float64 `json:"average"`
}

// Choose a single current revision before applying the submission window.
// A later reopen removes the prior submission even outside the queried dates.
const reviewQuery = `WITH current_reviews AS (
 SELECT DISTINCT ON(task_id,leg_id,segment_id,evaluator_id,card_id) task_id,leg_id,segment_id,recorded_at,submitted_at,score
 FROM v2_history.review_facts WHERE tenant_id=$1
 ORDER BY task_id,leg_id,segment_id,evaluator_id,card_id,revision DESC
) SELECT count(DISTINCT (task_id,leg_id,segment_id)) FILTER(WHERE recorded_at >=$2 AND recorded_at<$3),
 count(*) FILTER(WHERE submitted_at >=$2 AND submitted_at<$3),
 avg(score) FILTER(WHERE submitted_at >=$2 AND submitted_at<$3) FROM current_reviews`

func CivilRange(first, last, zone string) (time.Time, time.Time, error) {
	var zero time.Time
	if zone != "UTC" && !strings.Contains(zone, "/") || len(zone) > 80 {
		return zero, zero, ErrInput
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return zero, zero, ErrInput
	}
	from, e1 := time.ParseInLocation(time.DateOnly, first, loc)
	to, e2 := time.ParseInLocation(time.DateOnly, last, loc)
	if e1 != nil || e2 != nil || from.IsZero() || from.Format(time.DateOnly) != first || to.Format(time.DateOnly) != last || !to.After(from) || to.After(from.AddDate(0, 0, 31)) {
		return zero, zero, ErrInput
	}
	return from.UTC(), to.UTC(), nil
}

func safeLabel(name string) string {
	clean := strings.TrimSpace(name)
	if clean != name || strings.HasPrefix(clean, "=") || strings.HasPrefix(clean, "-") || strings.HasPrefix(clean, "+") || strings.HasPrefix(clean, "@") {
		return "'" + name
	}
	return name
}

func (r Report) CSV(zone string) ([]byte, error) {
	if r.QueuesTruncated || len(r.Queues) > maxReportQueues {
		return nil, ErrInput
	}
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.UseCRLF = true
	w.Write([]string{"Metric version", "Time zone", "From UTC inclusive", "To UTC exclusive", "Snapshot UTC", "Scope", "Queue", "Entered", "Completed", "Visits", "Transfer arrivals", "Transfer outs", "Accepted legs", "Reviewed segments by end", "Submitted evaluations", "Mean submitted score"})
	prefix := []string{r.Version, safeLabel(zone), r.From.Format(time.RFC3339Nano), r.To.Format(time.RFC3339Nano), r.AsOf.Format(time.RFC3339Nano)}
	n := func(x int64) string { return strconv.FormatInt(x, 10) }
	var seg, count, avg string
	if r.Reviews != nil {
		seg = n(r.Reviews.Segments)
		count = n(r.Reviews.Submitted)
		if r.Reviews.Average != nil {
			avg = strconv.FormatFloat(*r.Reviews.Average, 'f', 2, 64)
		}
	}
	w.Write(append(prefix, "Tenant", "", n(r.Entered), n(r.Completed), n(r.QueueVisits), n(r.TransferArrivals), n(r.TransferOuts), n(r.AcceptedLegs), seg, count, avg))
	for _, q := range r.Queues {
		w.Write(append(prefix, "Queue", safeLabel(q.Name), "", "", n(q.Visits), n(q.TransferArrivals), n(q.TransferOuts), n(q.Pickups), "", "", ""))
	}
	w.Flush()
	if w.Error() != nil || b.Len() > 256<<10 {
		return nil, ErrInput
	}
	return b.Bytes(), nil
}
