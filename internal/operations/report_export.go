package operations

import (
	"bytes"
	"encoding/csv"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"projectpoutinev2/internal/reportwire"
)

type ReviewCohort struct {
	Segments  int64    `json:"segments"`
	Submitted int64    `json:"submitted"`
	Average   *float64 `json:"average"`
}

// Both windows can use tenant/date indexes. A newer revision excludes the
// candidate even when the newer row falls outside both windows (a reopen).
const reviewQuery = `WITH current_reviews AS (
 SELECT task_id,leg_id,segment_id,recorded_at,submitted_at,score
 FROM v2_history.review_facts f
 WHERE tenant_id=$1 AND ((recorded_at >=$2 AND recorded_at<$3) OR (submitted_at >=$2 AND submitted_at<$3))
  AND NOT EXISTS (
   SELECT FROM v2_history.review_facts newer
   WHERE newer.tenant_id=f.tenant_id AND newer.task_id=f.task_id AND newer.leg_id=f.leg_id
    AND newer.segment_id=f.segment_id AND newer.evaluator_id=f.evaluator_id
    AND newer.card_id=f.card_id AND newer.revision>f.revision
  )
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
	if e1 != nil || e2 != nil || from.IsZero() || from.Year() < 1 || from.UTC().Year() < 1 || to.UTC().Year() > 9999 ||
		from.Format(time.DateOnly) != first || to.Format(time.DateOnly) != last || !to.After(from) || to.After(from.AddDate(0, 0, 31)) {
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
	return r.csv(zone, false)
}

// DailyCSV preserves the summary columns and adds the local day and abandoned
// count. Only a complete civil-date snapshot may be exported in this format.
func (r Report) DailyCSV(zone string) ([]byte, error) {
	if zone != r.Zone || len(r.Daily) == 0 {
		return nil, ErrInput
	}
	_, days, err := dayStarts(r.From, r.To, zone)
	if err != nil || len(days) != len(r.Daily) {
		return nil, ErrInput
	}
	for i, day := range days {
		if r.Daily[i].Date != day.Date {
			return nil, ErrInput
		}
	}
	return r.csv(zone, true)
}

func (r Report) csv(zone string, daily bool) ([]byte, error) {
	if r.QueuesTruncated || len(r.Queues) > maxReportQueues {
		return nil, ErrInput
	}
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.UseCRLF = true
	w.Write(reportwire.CSVHeader(daily))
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
	tenant := append(prefix, "Tenant", "", n(r.Entered), n(r.Completed), n(r.QueueVisits), n(r.TransferArrivals), n(r.TransferOuts), n(r.AcceptedLegs), seg, count, avg)
	if daily {
		tenant = append(tenant, "", n(r.Abandoned))
	}
	w.Write(tenant)
	for _, q := range r.Queues {
		row := append(prefix, "Queue", safeLabel(q.Name), "", "", n(q.Visits), n(q.TransferArrivals), n(q.TransferOuts), n(q.Pickups), "", "", "")
		if daily {
			row = append(row, "", "")
		}
		w.Write(row)
	}
	if daily {
		for _, d := range r.Daily {
			w.Write(append(prefix, "Day", "", n(d.Entered), n(d.Completed), "", "", "", n(d.AcceptedLegs), "", "", "", d.Date, n(d.Abandoned)))
		}
	}
	w.Flush()
	if w.Error() != nil || b.Len() > reportwire.MaxCSVBytes {
		return nil, ErrInput
	}
	return b.Bytes(), nil
}
