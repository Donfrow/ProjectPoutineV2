// Package workflowauthor persists immutable tenant workflow snapshots.
package workflowauthor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"projectpoutinev2/internal/workflow"
)

const (
	maxRevisions = 100
	maxWorkflows = 100
	maxSnapshot  = 128 << 10
)

var (
	ErrNotFound = errors.New("workflow or revision is unavailable")
	ErrConflict = errors.New("workflow changed or its name is in use. Reload before trying again")
	ErrInput    = errors.New("check the workflow name, channel, role and revision")
	ErrLimit    = errors.New("local workflow or revision limit reached")
)

type InvalidGraph struct{ Issues []workflow.Issue }

func (*InvalidGraph) Error() string { return "check the workflow validation issues" }

type Summary struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Channel string `json:"channel"`
	Role    string `json:"role"`
	Head    int64  `json:"head"`
	Active  int64  `json:"active"`
}

type RevisionInfo struct {
	Number    int64     `json:"number"`
	Digest    string    `json:"digest"`
	CreatedAt time.Time `json:"createdAt"`
}

type Revision struct {
	RevisionInfo
	Graph     workflow.Graph `json:"graph"`
	GraphText string         `json:"graphText"`
}

type Publication struct {
	Number    int64     `json:"number"`
	Previous  int64     `json:"previous"`
	CreatedAt time.Time `json:"createdAt"`
}

type Detail struct {
	Summary
	Revision    Revision       `json:"revision"`
	Revisions   []RevisionInfo `json:"revisions"`
	Publication *Publication   `json:"publication,omitempty"`
}

type Store struct{ db *sql.DB }

func New(db *sql.DB) *Store { return &Store{db: db} }

func tenantTx[T any](ctx context.Context, db *sql.DB, tenant string, readOnly bool, run func(*sql.Tx) (T, error)) (T, error) {
	var zero T
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: readOnly})
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true)`, tenant); err != nil {
		return zero, err
	}
	result, err := run(tx)
	if err != nil {
		return zero, err
	}
	if err := tx.Commit(); err != nil {
		return zero, err
	}
	return result, nil
}

const summaryColumns = `id::text,name,channel,role,head,active`

type scanner interface{ Scan(...any) error }

func readSummary(source scanner) (Summary, error) {
	var value Summary
	err := source.Scan(&value.ID, &value.Name, &value.Channel, &value.Role, &value.Head, &value.Active)
	if errors.Is(err, sql.ErrNoRows) {
		return Summary{}, ErrNotFound
	}
	return value, err
}

func (s *Store) List(ctx context.Context, tenant string) ([]Summary, error) {
	return tenantTx(ctx, s.db, tenant, true, func(tx *sql.Tx) ([]Summary, error) {
		rows, err := tx.QueryContext(ctx, `SELECT `+summaryColumns+` FROM v2_workflow.workflows
			WHERE tenant_id=$1 ORDER BY lower(name),id LIMIT 100`, tenant)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		list := make([]Summary, 0)
		for rows.Next() {
			item, err := readSummary(rows)
			if err != nil {
				return nil, err
			}
			list = append(list, item)
		}
		return list, rows.Err()
	})
}

func findSummary(ctx context.Context, tx *sql.Tx, tenant, id string, locked bool) (Summary, error) {
	query := `SELECT ` + summaryColumns + ` FROM v2_workflow.workflows WHERE tenant_id=$1 AND id=$2`
	if locked {
		query += " FOR UPDATE"
	}
	return readSummary(tx.QueryRowContext(ctx, query, tenant, id))
}

func snapshot(graph workflow.Graph, number int64) ([]byte, string, error) {
	graph.Revision = "r" + strconv.FormatInt(number, 10)
	if issues := workflow.Validate(graph); len(issues) != 0 {
		return nil, "", &InvalidGraph{Issues: issues}
	}
	data, err := json.Marshal(graph)
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxSnapshot {
		return nil, "", ErrLimit
	}
	return data, digest(data), nil
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func loadRevision(ctx context.Context, tx *sql.Tx, tenant, id string, number int64) (Revision, error) {
	var item Revision
	var data []byte
	err := tx.QueryRowContext(ctx, `SELECT number,digest,snapshot,created_at FROM v2_workflow.revisions
		WHERE tenant_id=$1 AND workflow_id=$2 AND number=$3`, tenant, id, number).
		Scan(&item.Number, &item.Digest, &data, &item.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Revision{}, ErrNotFound
	}
	if err != nil {
		return Revision{}, err
	}
	if digest(data) != item.Digest || json.Unmarshal(data, &item.Graph) != nil {
		return Revision{}, errors.New("invalid stored workflow snapshot")
	}
	var formatted bytes.Buffer
	if err := json.Indent(&formatted, data, "", "  "); err != nil {
		return Revision{}, err
	}
	item.GraphText = formatted.String()
	return item, nil
}

func detail(ctx context.Context, tx *sql.Tx, tenant string, summary Summary) (Detail, error) {
	current, err := loadRevision(ctx, tx, tenant, summary.ID, summary.Head)
	if err != nil {
		return Detail{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT number,digest,created_at FROM v2_workflow.revisions
		WHERE tenant_id=$1 AND workflow_id=$2 AND number<=$3 ORDER BY number DESC LIMIT 100`,
		tenant, summary.ID, summary.Head)
	if err != nil {
		return Detail{}, err
	}
	defer rows.Close()
	value := Detail{Summary: summary, Revision: current, Revisions: make([]RevisionInfo, 0)}
	for rows.Next() {
		var item RevisionInfo
		if err := rows.Scan(&item.Number, &item.Digest, &item.CreatedAt); err != nil {
			return Detail{}, err
		}
		value.Revisions = append(value.Revisions, item)
	}
	return value, rows.Err()
}

func (s *Store) Get(ctx context.Context, tenant, id string) (Detail, error) {
	return tenantTx(ctx, s.db, tenant, true, func(tx *sql.Tx) (Detail, error) {
		summary, err := findSummary(ctx, tx, tenant, id, false)
		if err != nil {
			return Detail{}, err
		}
		return detail(ctx, tx, tenant, summary)
	})
}

func (s *Store) Revision(ctx context.Context, tenant, id string, number int64) (Revision, error) {
	return tenantTx(ctx, s.db, tenant, true, func(tx *sql.Tx) (Revision, error) {
		return loadRevision(ctx, tx, tenant, id, number)
	})
}

func appendRevision(ctx context.Context, tx *sql.Tx, tenant, actor string, summary Summary, number int64, data []byte, hash string) (Detail, error) {
	var graph workflow.Graph
	if err := json.Unmarshal(data, &graph); err != nil {
		return Detail{}, err
	}
	if err := validateDeclarations(ctx, tx, tenant, graph, nil); err != nil {
		return Detail{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO v2_workflow.revisions
		(tenant_id,workflow_id,number,digest,snapshot,author_id) VALUES ($1,$2,$3,$4,$5,$6)`,
		tenant, summary.ID, number, hash, data, actor); err != nil {
		return Detail{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE v2_workflow.workflows SET head=$3 WHERE tenant_id=$1 AND id=$2`, tenant, summary.ID, number); err != nil {
		return Detail{}, err
	}
	summary.Head = number
	return detail(ctx, tx, tenant, summary)
}

func (s *Store) Create(ctx context.Context, tenant, actor, name string, graph workflow.Graph) (Detail, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 120 || strings.ContainsAny(name, "\x00\r\n") {
		return Detail{}, ErrInput
	}
	data, hash, err := snapshot(graph, 1)
	if err != nil {
		return Detail{}, err
	}
	return tenantTx(ctx, s.db, tenant, false, func(tx *sql.Tx) (Detail, error) {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,159053))`, tenant); err != nil {
			return Detail{}, err
		}
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM v2_workflow.workflows WHERE tenant_id=$1`, tenant).Scan(&count); err != nil {
			return Detail{}, err
		}
		if count >= maxWorkflows {
			return Detail{}, ErrLimit
		}
		summary, err := readSummary(tx.QueryRowContext(ctx, `INSERT INTO v2_workflow.workflows (tenant_id,name,channel,role)
			VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING RETURNING `+summaryColumns, tenant, name, graph.Channel, graph.Role))
		if errors.Is(err, ErrNotFound) {
			return Detail{}, ErrConflict
		}
		if err != nil {
			return Detail{}, err
		}
		return appendRevision(ctx, tx, tenant, actor, summary, 1, data, hash)
	})
}

func (s *Store) Save(ctx context.Context, tenant, actor, id string, expectedHead int64, graph workflow.Graph) (Detail, error) {
	return tenantTx(ctx, s.db, tenant, false, func(tx *sql.Tx) (Detail, error) {
		summary, err := findSummary(ctx, tx, tenant, id, true)
		if err != nil {
			return Detail{}, err
		}
		if summary.Head != expectedHead {
			return Detail{}, ErrConflict
		}
		if graph.Channel != summary.Channel || graph.Role != summary.Role {
			return Detail{}, ErrInput
		}
		if summary.Head >= maxRevisions {
			return Detail{}, ErrLimit
		}
		number := summary.Head + 1
		data, hash, err := snapshot(graph, number)
		if err != nil {
			return Detail{}, err
		}
		return appendRevision(ctx, tx, tenant, actor, summary, number, data, hash)
	})
}

func (s *Store) Publish(ctx context.Context, tenant, actor, id string, expectedHead, expectedActive int64) (Detail, error) {
	return s.publish(ctx, tenant, actor, id, expectedHead, expectedActive, workflow.ValidateSynthetic)
}

func (s *Store) PublishVoice(ctx context.Context, tenant, actor, id string, expectedHead, expectedActive int64) (Detail, error) {
	return s.publish(ctx, tenant, actor, id, expectedHead, expectedActive, workflow.ValidateVoiceGraph)
}

func (s *Store) PublishBookedVoice(ctx context.Context, tenant, actor, id string, expectedHead, expectedActive int64) (Detail, error) {
	return s.publish(ctx, tenant, actor, id, expectedHead, expectedActive, workflow.ValidateBookedVoiceGraph)
}

func (s *Store) PublishCallbackAlert(ctx context.Context, tenant, actor, id string, expectedHead, expectedActive int64) (Detail, error) {
	return s.publish(ctx, tenant, actor, id, expectedHead, expectedActive, workflow.ValidateCallbackAlert)
}

func (s *Store) publish(ctx context.Context, tenant, actor, id string, expectedHead, expectedActive int64,
	validate func(workflow.Graph) []workflow.Issue) (Detail, error) {
	return tenantTx(ctx, s.db, tenant, false, func(tx *sql.Tx) (Detail, error) {
		summary, err := findSummary(ctx, tx, tenant, id, true)
		if err != nil {
			return Detail{}, err
		}
		var publication Publication
		err = tx.QueryRowContext(ctx, `SELECT number,previous,created_at FROM v2_workflow.publications
			WHERE tenant_id=$1 AND workflow_id=$2 AND number=$3`, tenant, id, expectedHead).
			Scan(&publication.Number, &publication.Previous, &publication.CreatedAt)
		if err == nil {
			if publication.Previous != expectedActive {
				return Detail{}, ErrConflict
			}
			item, err := loadRevision(ctx, tx, tenant, id, expectedHead)
			if err != nil {
				return Detail{}, err
			}
			if issues := validate(item.Graph); len(issues) != 0 {
				return Detail{}, &InvalidGraph{Issues: issues}
			}
			response, err := detail(ctx, tx, tenant, summary)
			response.Publication = &publication
			return response, err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Detail{}, err
		}
		if summary.Head != expectedHead || summary.Active != expectedActive {
			return Detail{}, ErrConflict
		}
		item, err := loadRevision(ctx, tx, tenant, id, expectedHead)
		if err != nil {
			return Detail{}, err
		}
		if issues := validate(item.Graph); len(issues) != 0 {
			return Detail{}, &InvalidGraph{Issues: issues}
		}
		if workflow.HasFormulas(item.Graph) {
			if err := validateDeclarations(ctx, tx, tenant, item.Graph, nil); err != nil {
				return Detail{}, err
			}
		}
		if err := checkVoiceQueueTargets(ctx, tx, tenant, workflow.VoiceQueueTargets(item.Graph)); err != nil {
			return Detail{}, err
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO v2_workflow.publications
			(tenant_id,workflow_id,number,previous,author_id) VALUES ($1,$2,$3,$4,$5)
			RETURNING number,previous,created_at`, tenant, id, expectedHead, expectedActive, actor).
			Scan(&publication.Number, &publication.Previous, &publication.CreatedAt)
		if err != nil {
			return Detail{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE v2_workflow.workflows SET active=$3 WHERE tenant_id=$1 AND id=$2`, tenant, id, expectedHead); err != nil {
			return Detail{}, err
		}
		summary.Active = expectedHead
		response, err := detail(ctx, tx, tenant, summary)
		response.Publication = &publication
		return response, err
	})
}

func checkVoiceQueueTargets(ctx context.Context, tx *sql.Tx, tenant string, targets []workflow.QueueTarget) error {
	if len(targets) == 0 {
		return nil
	}
	queueIDs := make([]string, 0, len(targets))
	for _, target := range targets {
		queueIDs = append(queueIDs, target.QueueID)
	}
	encoded, err := json.Marshal(queueIDs)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT q.id::text FROM v2_routing.queues q
		WHERE q.tenant_id=$1 AND q.id IN (SELECT id::uuid FROM jsonb_array_elements_text($2::jsonb) AS refs(id))`,
		tenant, string(encoded))
	if err != nil {
		return err
	}
	defer rows.Close()
	owned := make(map[string]bool)
	for rows.Next() {
		var queueID string
		if err := rows.Scan(&queueID); err != nil {
			return err
		}
		owned[queueID] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var issues []workflow.Issue
	for _, target := range targets {
		if !owned[target.QueueID] {
			issues = append(issues, workflow.Issue{Code: target.Kind + "_queue_unavailable", NodeID: target.NodeID, Field: "config.queueId",
				Message: "Choose a queue in this tenant."})
			if len(issues) == 64 {
				break
			}
		}
	}
	if len(issues) > 0 {
		return &InvalidGraph{Issues: issues}
	}
	return nil
}
