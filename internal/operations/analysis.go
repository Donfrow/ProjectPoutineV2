package operations

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// HRP-2/3. Each view selects its own event cohort. Subsequent outcomes are
// visible as of the same repeatable-read snapshot, even outside the window.
type AnalysisQuery struct {
	View, Interval, From, To, Zone, QueueID string
	Agent, Channel                          string
}

type Analysis struct {
	View             string     `json:"view"`
	Interval         string     `json:"interval"`
	From             time.Time  `json:"from"`
	To               time.Time  `json:"to"`
	Zone             string     `json:"zone"`
	AsOf             time.Time  `json:"asOf"`
	LatestReceivedAt *time.Time `json:"latestReceivedAt"`
	MetricVersion    string     `json:"metricVersion"`
	Truncated        bool       `json:"truncated"`
	Rows             []any      `json:"rows"`
}

type AnalysisPeriod struct {
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	QueueID string    `json:"queueId"`
	Queue   string    `json:"queue"`
}

type Performance struct {
	*AnalysisPeriod
	Pickups   int64    `json:"pickups"`
	Completed int64    `json:"completed"`
	Wait      Duration `json:"wait"`
	Handling  Duration `json:"handling"`
	WrapUp    Duration `json:"wrapUp"`
}

type QueueActivity struct {
	Performance
	Visits int64 `json:"visits"`
}

type AgentActivity struct {
	Performance
	AgentID     string `json:"agentId"`
	Agent       string `json:"agent"`
	Transferred int64  `json:"transferred"`
}

type Abandonment struct {
	*AnalysisPeriod
	Visits           int64    `json:"visits"`
	Pickups          int64    `json:"pickups"`
	Abandoned        int64    `json:"abandoned"`
	TimedOut         int64    `json:"timedOut"`
	Unresolved       int64    `json:"unresolved"`
	LossWait         Duration `json:"lossWait"`
	AbandonedPercent *float64 `json:"abandonedPercent"`
}

type TransferFlow struct {
	*AnalysisPeriod
	DestinationID string   `json:"destinationId"`
	Destination   string   `json:"destination"`
	Transferred   int64    `json:"transferred"`
	Pickups       int64    `json:"pickups"`
	Completed     int64    `json:"completed"`
	Forwarded     int64    `json:"forwarded"`
	Lost          int64    `json:"lost"`
	Unresolved    int64    `json:"unresolved"`
	Wait          Duration `json:"wait"`
}

type ReviewActivity struct {
	*AnalysisPeriod
	Segments        int64    `json:"segments"`
	Covered         int64    `json:"covered"`
	CoveragePercent *float64 `json:"coveragePercent"`
	Submitted       int64    `json:"submitted"`
	Average         *float64 `json:"average"`
}

type DispositionMix struct {
	*AnalysisPeriod
	DispositionID string `json:"dispositionId"`
	Disposition   string `json:"disposition"`
	Receipt       bool   `json:"receipt"`
	Completed     int64  `json:"completed"`
}

func (q AnalysisQuery) cuts() ([]time.Time, error) {
	if q.View != "agents" && (q.Agent != "" || q.Channel != "") ||
		!utf8.ValidString(q.Agent) || utf8.RuneCountInString(q.Agent) > 100 || strings.ContainsAny(q.Agent, "\x00\r\n") {
		return nil, ErrInput
	}
	switch q.Channel {
	case "", "chat", "sms", "email", "voice", "voicemail", "whatsapp", "customapi", "synthetic":
	default:
		return nil, ErrInput
	}
	if analysisSQL[q.View] == "" || q.QueueID != "" && !uuidPattern.MatchString(q.QueueID) {
		return nil, ErrInput
	}
	var step time.Duration
	switch q.Interval {
	case "day":
	case "hour":
		step = time.Hour
	case "15m":
		step = 15 * time.Minute
	default:
		return nil, ErrInput
	}
	from, to, err := CivilRange(q.From, q.To, q.Zone)
	if err != nil {
		return nil, ErrInput
	}
	days, _, err := dayStarts(from, to, q.Zone)
	if err != nil || step == 0 {
		return days, err
	}
	var cuts []time.Time
	for i := 1; i < len(days); i++ {
		for t := days[i-1]; t.Before(days[i]); t = t.Add(step) {
			cuts = append(cuts, t)
		}
	}
	return append(cuts, to), nil
}

func (s *Store) Analyze(ctx context.Context, tenant string, q AnalysisQuery) (Analysis, error) {
	cuts, err := q.cuts()
	if err != nil {
		return Analysis{}, err
	}
	return tenantTx(ctx, s.reportingDB, tenant, true, func(tx *sql.Tx) (Analysis, error) {
		out := Analysis{View: q.View, Interval: q.Interval, From: cuts[0], To: cuts[len(cuts)-1], Zone: q.Zone,
			MetricVersion: "1.0", Rows: []any{}}
		err := tx.QueryRowContext(ctx, `SELECT transaction_timestamp(),
			(SELECT received_at FROM v2_history.events WHERE tenant_id=$1 ORDER BY received_at DESC LIMIT 1)`,
			tenant).Scan(&out.AsOf, &out.LatestReceivedAt)
		if err != nil {
			return Analysis{}, err
		}
		var queue any
		if q.QueueID != "" {
			queue = q.QueueID
		}
		args := []any{tenant, out.From, out.To, cuts, queue, maxReportQueues + 1}
		if q.View == "agents" {
			args = append(args, q.Agent, q.Channel)
		}
		rows, err := tx.QueryContext(ctx, analysisSQL[q.View], args...)
		if err != nil {
			return Analysis{}, err
		}
		defer rows.Close()
		for rows.Next() {
			if len(out.Rows) == maxReportQueues {
				out.Truncated = true
				break
			}
			item, err := scanAnalysis(rows, q.View, cuts)
			if err != nil {
				return Analysis{}, err
			}
			out.Rows = append(out.Rows, item)
		}
		return out, rows.Err()
	})
}

func percent(n, d int64) *float64 {
	if d == 0 {
		return nil
	}
	v := float64(n) * 100 / float64(d)
	return &v
}

func scanAnalysis(rows *sql.Rows, view string, cuts []time.Time) (any, error) {
	period := &AnalysisPeriod{}
	var bucket int
	scan := func(values ...any) error {
		err := rows.Scan(append([]any{&bucket, &period.QueueID, &period.Queue}, values...)...)
		if err != nil {
			return err
		}
		if bucket < 1 || bucket >= len(cuts) {
			return errors.New("invalid analysis interval")
		}
		period.Start, period.End = cuts[bucket-1], cuts[bucket]
		return nil
	}
	performance := func(p *Performance, extra ...any) error {
		p.AnalysisPeriod = period
		fields := []any{&p.Pickups, &p.Completed, &p.Wait.AverageSeconds, &p.Wait.Measured,
			&p.Handling.AverageSeconds, &p.Handling.Measured, &p.WrapUp.AverageSeconds, &p.WrapUp.Measured}
		return scan(append(fields, extra...)...)
	}
	switch view {
	case "queues":
		r := new(QueueActivity)
		return r, performance(&r.Performance, &r.Visits)
	case "agents":
		r := new(AgentActivity)
		return r, performance(&r.Performance, &r.AgentID, &r.Agent, &r.Transferred)
	case "abandonment":
		r := &Abandonment{AnalysisPeriod: period}
		err := scan(&r.Visits, &r.Pickups, &r.Abandoned, &r.TimedOut, &r.LossWait.AverageSeconds, &r.LossWait.Measured)
		r.Unresolved = r.Visits - r.Abandoned - r.Pickups - r.TimedOut
		r.AbandonedPercent = percent(r.Abandoned, r.Abandoned+r.Pickups)
		return r, err
	case "transfers":
		r := &TransferFlow{AnalysisPeriod: period}
		err := scan(&r.DestinationID, &r.Destination, &r.Transferred, &r.Pickups, &r.Completed, &r.Forwarded, &r.Lost,
			&r.Wait.AverageSeconds, &r.Wait.Measured)
		r.Unresolved = r.Transferred - r.Completed - r.Forwarded - r.Lost
		return r, err
	case "reviews":
		r := &ReviewActivity{AnalysisPeriod: period}
		err := scan(&r.Segments, &r.Covered, &r.Submitted, &r.Average)
		r.CoveragePercent = percent(r.Covered, r.Segments)
		return r, err
	case "dispositions":
		r := &DispositionMix{AnalysisPeriod: period}
		return r, scan(&r.DispositionID, &r.Disposition, &r.Receipt, &r.Completed)
	}
	return nil, ErrInput
}
