package workflowauthor

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"time"

	"projectpoutinev2/internal/workflow"
)

const maxWorkflowRuns = 100

var runUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type RunRecord struct {
	RequestID      string           `json:"requestId"`
	Revision       int64            `json:"revision"`
	Digest         string           `json:"digest"`
	Status         string           `json:"status"`
	Trace          []workflow.Visit `json:"trace"`
	CreatedAt      time.Time        `json:"createdAt"`
	EnqueueQueueID string           `json:"enqueueQueueId,omitempty"`
}

type runInput struct {
	Tenant         string         `json:"tenant"`
	Actor          string         `json:"actor"`
	Workflow       string         `json:"workflow"`
	Request        string         `json:"request"`
	ExpectedActive int64          `json:"expectedActive"`
	Variables      map[string]any `json:"variables"`
}

func canonicalRunVariables(raw map[string]json.RawMessage) (map[string]any, error) {
	if len(raw) > 128 {
		return nil, ErrInput
	}
	canonical := make(map[string]any, len(raw))
	totalBytes := 0
	for name, value := range raw {
		totalBytes += len(name) + len(value)
		if totalBytes > maxSnapshot || name == "" || len(name) > 64 {
			return nil, ErrInput
		}
		value := bytes.TrimSpace(value)
		if len(value) == 0 || len(value) > 4096*6+2 || !json.Valid(value) {
			return nil, ErrInput
		}
		switch value[0] {
		case '"':
			var text string
			if err := json.Unmarshal(value, &text); err != nil || len(text) > 4096 {
				return nil, ErrInput
			}
			canonical[name] = text
		case 't':
			canonical[name] = true
		case 'f':
			canonical[name] = false
		default:
			number, err := strconv.ParseInt(string(value), 10, 64)
			if err != nil {
				return nil, ErrInput
			}
			canonical[name] = number
		}
	}
	return canonical, nil
}

func runFingerprint(key, encoded []byte, digest string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("projectpoutine-v2/workflow/synthetic-run/v1\x00"))
	mac.Write([]byte(digest))
	mac.Write(encoded)
	return mac.Sum(nil)
}

const runColumns = `request_id::text,revision,digest,status,trace,created_at,coalesce(enqueue_queue_id::text,'')`

func decodeRunTrace(record *RunRecord, data []byte) error {
	record.CreatedAt = record.CreatedAt.UTC()
	return json.Unmarshal(data, &record.Trace)
}

func (s *Store) Runs(ctx context.Context, tenant, workflowID string) ([]RunRecord, error) {
	if !runUUID.MatchString(tenant) || !runUUID.MatchString(workflowID) {
		return nil, ErrNotFound
	}
	return tenantTx(ctx, s.db, tenant, true, func(tx *sql.Tx) ([]RunRecord, error) {
		if _, err := findSummary(ctx, tx, tenant, workflowID, false); err != nil {
			return nil, err
		}
		rows, err := tx.QueryContext(ctx, `SELECT `+runColumns+` FROM v2_workflow.runs
			WHERE tenant_id=$1 AND workflow_id=$2 ORDER BY created_at DESC, request_id DESC LIMIT 50`, tenant, workflowID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		records := make([]RunRecord, 0)
		for rows.Next() {
			var record RunRecord
			var data []byte
			if err := rows.Scan(&record.RequestID, &record.Revision, &record.Digest, &record.Status, &data, &record.CreatedAt, &record.EnqueueQueueID); err != nil {
				return nil, err
			}
			if err := decodeRunTrace(&record, data); err != nil {
				return nil, err
			}
			records = append(records, record)
		}
		return records, rows.Err()
	})
}

func existingRun(ctx context.Context, tx *sql.Tx, tenant, request string) (RunRecord, []byte, error) {
	var record RunRecord
	var trace, fingerprint []byte
	err := tx.QueryRowContext(ctx, `SELECT `+runColumns+`,fingerprint FROM v2_workflow.runs
		WHERE tenant_id=$1 AND request_id=$2`, tenant, request).
		Scan(&record.RequestID, &record.Revision, &record.Digest, &record.Status, &trace, &record.CreatedAt, &record.EnqueueQueueID, &fingerprint)
	if err != nil {
		return RunRecord{}, nil, err
	}
	if err := decodeRunTrace(&record, trace); err != nil {
		return RunRecord{}, nil, err
	}
	return record, fingerprint, nil
}

func (s *Store) Run(ctx context.Context, tenant, actor, workflowID, requestID string, expectedActive int64,
	variables map[string]json.RawMessage, fingerprintKey []byte) (RunRecord, error) {
	if !runUUID.MatchString(tenant) || !runUUID.MatchString(workflowID) {
		return RunRecord{}, ErrNotFound
	}
	if !runUUID.MatchString(actor) || !runUUID.MatchString(requestID) || expectedActive < 1 {
		return RunRecord{}, ErrInput
	}
	if len(fingerprintKey) < sha256.Size {
		return RunRecord{}, errors.New("missing run fingerprint key")
	}
	canonical, err := canonicalRunVariables(variables)
	if err != nil {
		return RunRecord{}, err
	}
	encoded, err := json.Marshal(runInput{Tenant: tenant, Actor: actor, Workflow: workflowID, Request: requestID,
		ExpectedActive: expectedActive, Variables: canonical})
	if err != nil {
		return RunRecord{}, err
	}
	return tenantTx(ctx, s.db, tenant, false, func(tx *sql.Tx) (RunRecord, error) {
		summary, err := findSummary(ctx, tx, tenant, workflowID, true)
		if err != nil {
			return RunRecord{}, err
		}
		// A request key is shared across workflows. The workflow row separately
		// serializes interpretation of its active revision against publishing.
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(($1::uuid)::text || ':' || ($2::uuid)::text, 240920))`,
			tenant, requestID); err != nil {
			return RunRecord{}, err
		}
		prior, fingerprint, err := existingRun(ctx, tx, tenant, requestID)
		if err == nil {
			if prior.Revision != expectedActive || !hmac.Equal(fingerprint, runFingerprint(fingerprintKey, encoded, prior.Digest)) {
				return RunRecord{}, ErrConflict
			}
			return prior, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return RunRecord{}, err
		}
		if summary.Active != expectedActive {
			return RunRecord{}, ErrConflict
		}
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM v2_workflow.runs WHERE tenant_id=$1 AND workflow_id=$2`, tenant, workflowID).Scan(&count); err != nil {
			return RunRecord{}, err
		}
		if count >= maxWorkflowRuns {
			return RunRecord{}, ErrLimit
		}
		revision, err := loadRevision(ctx, tx, tenant, workflowID, expectedActive)
		if err != nil {
			return RunRecord{}, err
		}
		if issues := workflow.ValidateSynthetic(revision.Graph); len(issues) != 0 {
			return RunRecord{}, &InvalidGraph{Issues: issues}
		}
		// VKD-1. Only a new decision reads current declarations. A duplicate
		// request above must return the original trace after a type change.
		if workflow.HasFormulas(revision.Graph) {
			if err := validateDeclarations(ctx, tx, tenant, revision.Graph, variables); err != nil {
				return RunRecord{}, err
			}
		}
		result := workflow.Preview(ctx, workflow.PreviewInput{Graph: revision.Graph, Variables: variables, ExpectedDigest: revision.Digest})
		if ctx.Err() != nil {
			return RunRecord{}, ctx.Err()
		}
		if result.Status == "invalid_input" {
			return RunRecord{}, ErrInput
		}
		if (result.Status != "completed" && result.Status != "evaluation_error" && result.Status != workflow.EnqueuePlanned) ||
			result.Digest != revision.Digest || len(result.Trace) == 0 {
			return RunRecord{}, ErrConflict
		}
		trace, err := json.Marshal(result.Trace)
		if err != nil {
			return RunRecord{}, err
		}
		record := RunRecord{RequestID: requestID, Revision: expectedActive, Digest: revision.Digest, Status: result.Status,
			Trace: result.Trace, EnqueueQueueID: result.EnqueueQueueID}
		err = tx.QueryRowContext(ctx, `INSERT INTO v2_workflow.runs
			(tenant_id,workflow_id,request_id,actor_id,revision,digest,fingerprint,status,trace,enqueue_queue_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,nullif($10,'')::uuid) RETURNING created_at`,
			tenant, workflowID, requestID, actor, record.Revision, record.Digest, runFingerprint(fingerprintKey, encoded, record.Digest),
			record.Status, string(trace), record.EnqueueQueueID).Scan(&record.CreatedAt)
		if err != nil {
			return RunRecord{}, err
		}
		record.CreatedAt = record.CreatedAt.UTC()
		return record, nil
	})
}
