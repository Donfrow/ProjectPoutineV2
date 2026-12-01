package chat

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrUnauthenticated = errors.New("a valid visitor session is required")
	ErrNotFound        = errors.New("chat is unavailable")
	ErrConflict        = errors.New("chat request conflicts with current state")
	ErrInput           = errors.New("check the chat request")
	ErrLimit           = errors.New("local chat limit reached")
	uuidPattern        = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	messageIDPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,95}$`)
	secretEncoding     = base64.RawURLEncoding.Strict()
)

const (
	maxInvites  = 512
	maxThreads  = 128
	maxMessages = 200
)

type Invitation struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type Message struct {
	ID        string    `json:"id"`
	Author    string    `json:"author"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
}

type View struct {
	ThreadID      string    `json:"threadId"`
	InteractionID string    `json:"interactionId,omitempty"`
	State         string    `json:"state"`
	Messages      []Message `json:"messages"`
}

type Store struct{ db *sql.DB }

func New(db *sql.DB) *Store { return &Store{db: db} }

func inTenant[T any](ctx context.Context, db *sql.DB, tenant string, locked bool, use func(*sql.Tx) (T, error)) (T, error) {
	var empty T
	if !uuidPattern.MatchString(tenant) {
		return empty, ErrNotFound
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT set_config('app.current_tenant', $1, true)`, tenant); err != nil {
		return empty, err
	}
	if locked {
		// This key must match the Router's transaction lock, including UUID normalization.
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(($1::uuid)::text, 963634))`, tenant); err != nil {
			return empty, err
		}
	}
	value, err := use(tx)
	if err != nil {
		return empty, err
	}
	if err := tx.Commit(); err != nil {
		return empty, err
	}
	return value, nil
}

func secretDigest(secret string) ([]byte, bool) {
	if len(secret) != 43 {
		return nil, false
	}
	decoded, err := secretEncoding.DecodeString(secret)
	if err != nil || len(decoded) != 32 {
		return nil, false
	}
	sum := sha256.Sum256(decoded)
	return sum[:], true
}

func unpackToken(token string) (tenant string, digest []byte, ok bool) {
	tenant, secret, found := strings.Cut(token, ".")
	if !found || !uuidPattern.MatchString(tenant) {
		return "", nil, false
	}
	digest, ok = secretDigest(secret)
	return tenant, digest, ok
}

func validMessage(id, body string) bool {
	return messageIDPattern.MatchString(id) && len(body) <= 8000 && utf8.ValidString(body) &&
		!strings.ContainsRune(body, 0) && strings.TrimSpace(body) != "" && utf8.RuneCountInString(body) <= 2000
}

func (s *Store) Invite(ctx context.Context, tenant, queueID string) (Invitation, error) {
	if !uuidPattern.MatchString(queueID) {
		return Invitation{}, ErrNotFound
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return Invitation{}, err
	}
	digest := sha256.Sum256(secret[:])
	return inTenant(ctx, s.db, tenant, true, func(tx *sql.Tx) (Invitation, error) {
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM v2_chat.invites WHERE tenant_id = $1`, tenant).Scan(&count); err != nil {
			return Invitation{}, err
		}
		if count >= maxInvites {
			return Invitation{}, ErrLimit
		}
		var result Invitation
		err := tx.QueryRowContext(ctx, `INSERT INTO v2_chat.invites (tenant_id,digest,queue_id,expires_at)
			SELECT tenant_id,$3,id,clock_timestamp() + interval '15 minutes' FROM v2_routing.queues WHERE tenant_id = $1 AND id = $2
			RETURNING expires_at`, tenant, queueID, digest[:]).Scan(&result.ExpiresAt)
		if errors.Is(err, sql.ErrNoRows) {
			return Invitation{}, ErrNotFound
		}
		if err != nil {
			return Invitation{}, err
		}
		result.Token = tenant + "." + secretEncoding.EncodeToString(secret[:])
		result.ExpiresAt = result.ExpiresAt.UTC()
		return result, nil
	})
}

const threadQuery = `SELECT t.id, COALESCE(i.id::text,''), CASE
	WHEN t.left_at IS NOT NULL THEN 'abandoned'
	WHEN i.id IS NULL THEN 'pending'
	WHEN i.state IN ('pending','offered') THEN 'queued'
	ELSE i.state END FROM v2_chat.threads AS t
	LEFT JOIN v2_routing.interactions AS i ON i.tenant_id = t.tenant_id AND i.queue_id = t.queue_id
		AND i.external_id = ('chat:' || t.id::text)
	WHERE t.tenant_id = $1`

func transcript(ctx context.Context, tx *sql.Tx, tenant string, view View) (View, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,author,body,created_at FROM v2_chat.messages
		WHERE tenant_id = $1 AND thread_id = $2 ORDER BY ordinal LIMIT 200`, tenant, view.ThreadID)
	if err != nil {
		return View{}, err
	}
	defer rows.Close()
	view.Messages = make([]Message, 0)
	for rows.Next() {
		var message Message
		if err := rows.Scan(&message.ID, &message.Author, &message.Text, &message.CreatedAt); err != nil {
			return View{}, err
		}
		message.CreatedAt = message.CreatedAt.UTC()
		view.Messages = append(view.Messages, message)
	}
	return view, rows.Err()
}

func (s *Store) Start(ctx context.Context, inviteToken, proof, messageID, body string) (View, string, error) {
	tenant, inviteDigest, ok := unpackToken(inviteToken)
	if !ok {
		return View{}, "", ErrUnauthenticated
	}
	proofDigest, validProof := secretDigest(proof)
	if !validProof || subtle.ConstantTimeCompare(inviteDigest, proofDigest) == 1 || !validMessage(messageID, body) {
		return View{}, "", ErrInput
	}
	view, err := inTenant(ctx, s.db, tenant, true, func(tx *sql.Tx) (View, error) {
		var queueID string
		if err := tx.QueryRowContext(ctx, `SELECT queue_id FROM v2_chat.invites
			WHERE tenant_id = $1 AND digest = $2 AND expires_at > clock_timestamp()`, tenant, inviteDigest).Scan(&queueID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return View{}, ErrUnauthenticated
			}
			return View{}, err
		}
		var existingProof []byte
		var threadID string
		err := tx.QueryRowContext(ctx, `SELECT id,proof_digest FROM v2_chat.threads
			WHERE tenant_id = $1 AND invite_digest = $2`, tenant, inviteDigest).Scan(&threadID, &existingProof)
		if err == nil {
			if subtle.ConstantTimeCompare(existingProof, proofDigest) != 1 {
				return View{}, ErrUnauthenticated
			}
			var firstID, firstBody string
			if err := tx.QueryRowContext(ctx, `SELECT id,body FROM v2_chat.messages
				WHERE tenant_id = $1 AND thread_id = $2 AND ordinal = 1 AND author = 'visitor'`, tenant, threadID).Scan(&firstID, &firstBody); err != nil {
				return View{}, err
			}
			if firstID != messageID || firstBody != body {
				return View{}, ErrConflict
			}
			return guestView(ctx, tx, tenant, proofDigest)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return View{}, err
		}
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM v2_chat.threads WHERE tenant_id = $1`, tenant).Scan(&count); err != nil {
			return View{}, err
		}
		if count >= maxThreads {
			return View{}, ErrLimit
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO v2_chat.threads (tenant_id,queue_id,invite_digest,proof_digest,expires_at)
			VALUES ($1,$2,$3,$4,clock_timestamp() + interval '8 hours') ON CONFLICT DO NOTHING RETURNING id`,
			tenant, queueID, inviteDigest, proofDigest).Scan(&threadID)
		if errors.Is(err, sql.ErrNoRows) {
			return View{}, ErrConflict
		}
		if err != nil {
			return View{}, err
		}
		view := View{ThreadID: threadID, State: "pending"}
		return send(ctx, tx, tenant, view, "visitor", "", messageID, body)
	})
	if err != nil {
		return View{}, "", err
	}
	return view, tenant + "." + proof, nil
}

func guestThread(ctx context.Context, tx *sql.Tx, tenant string, proof []byte) (View, error) {
	var view View
	err := tx.QueryRowContext(ctx, threadQuery+` AND t.proof_digest = $2 AND t.expires_at > clock_timestamp()`,
		tenant, proof).Scan(&view.ThreadID, &view.InteractionID, &view.State)
	if errors.Is(err, sql.ErrNoRows) {
		return View{}, ErrUnauthenticated
	}
	return view, err
}

func guestView(ctx context.Context, tx *sql.Tx, tenant string, proof []byte) (View, error) {
	view, err := guestThread(ctx, tx, tenant, proof)
	if err != nil {
		return View{}, err
	}
	return transcript(ctx, tx, tenant, view)
}

func (s *Store) ReadGuest(ctx context.Context, token string) (View, error) {
	tenant, proof, ok := unpackToken(token)
	if !ok {
		return View{}, ErrUnauthenticated
	}
	return inTenant(ctx, s.db, tenant, false, func(tx *sql.Tx) (View, error) {
		return guestView(ctx, tx, tenant, proof)
	})
}

func (s *Store) Leave(ctx context.Context, token, expectedThreadID string) (View, error) {
	tenant, proof, ok := unpackToken(token)
	if !ok {
		return View{}, ErrUnauthenticated
	}
	return inTenant(ctx, s.db, tenant, true, func(tx *sql.Tx) (View, error) {
		var view View
		var queue string
		var left bool
		err := tx.QueryRowContext(ctx, `SELECT id,queue_id,COALESCE(interaction_id::text,''),left_at IS NOT NULL
			FROM v2_chat.threads WHERE tenant_id=$1 AND proof_digest=$2 AND expires_at>clock_timestamp()`, tenant, proof).
			Scan(&view.ThreadID, &queue, &view.InteractionID, &left)
		if errors.Is(err, sql.ErrNoRows) {
			return View{}, ErrUnauthenticated
		}
		if err != nil {
			return View{}, err
		}
		if expectedThreadID != "" && expectedThreadID != view.ThreadID {
			return View{}, ErrConflict
		}
		view.State = "abandoned"
		if left {
			return transcript(ctx, tx, tenant, view)
		}
		var interaction sql.NullString
		err = tx.QueryRowContext(ctx, `SELECT v2_routing.abandon_chat($1,$2,$3)::text`, tenant, view.ThreadID, queue).Scan(&interaction)
		if err != nil {
			var state interface{ SQLState() string }
			if errors.As(err, &state) && state.SQLState() == "P2801" {
				return View{}, ErrConflict
			}
			return View{}, err
		}
		err = tx.QueryRowContext(ctx, `UPDATE v2_chat.threads SET left_at=clock_timestamp(),next_attempt_at='infinity'::timestamptz,
			interaction_id=COALESCE($3::uuid,interaction_id) WHERE tenant_id=$1 AND id=$2 RETURNING COALESCE(interaction_id::text,'')`,
			tenant, view.ThreadID, interaction).Scan(&view.InteractionID)
		if err != nil {
			return View{}, err
		}
		return transcript(ctx, tx, tenant, view)
	})
}

func (s *Store) End(ctx context.Context, token, expectedThreadID string) (View, error) {
	tenant, proof, ok := unpackToken(token)
	if !ok {
		return View{}, ErrUnauthenticated
	}
	if !uuidPattern.MatchString(expectedThreadID) {
		return View{}, ErrInput
	}
	return inTenant(ctx, s.db, tenant, true, func(tx *sql.Tx) (View, error) {
		var view View
		var queue string
		var ended bool
		err := tx.QueryRowContext(ctx, `SELECT id,queue_id,visitor_ended_at IS NOT NULL FROM v2_chat.threads
			WHERE tenant_id=$1 AND proof_digest=$2 AND expires_at>clock_timestamp()`, tenant, proof).
			Scan(&view.ThreadID, &queue, &ended)
		if errors.Is(err, sql.ErrNoRows) {
			return View{}, ErrUnauthenticated
		}
		if err != nil {
			return View{}, err
		}
		if expectedThreadID != view.ThreadID {
			return View{}, ErrConflict
		}
		if ended {
			return guestView(ctx, tx, tenant, proof)
		}
		err = tx.QueryRowContext(ctx, `SELECT v2_routing.end_chat($1,$2,$3)::text`, tenant, view.ThreadID, queue).Scan(&view.InteractionID)
		if err != nil {
			var state interface{ SQLState() string }
			if errors.As(err, &state) && state.SQLState() == "P2901" {
				return View{}, ErrConflict
			}
			return View{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE v2_chat.threads SET visitor_ended_at=clock_timestamp(),interaction_id=$3
			WHERE tenant_id=$1 AND id=$2`, tenant, view.ThreadID, view.InteractionID); err != nil {
			return View{}, err
		}
		view.State = "wrap_up"
		return transcript(ctx, tx, tenant, view)
	})
}

func (s *Store) SendGuest(ctx context.Context, token, messageID, body string) (View, error) {
	tenant, proof, ok := unpackToken(token)
	if !ok {
		return View{}, ErrUnauthenticated
	}
	if !validMessage(messageID, body) {
		return View{}, ErrInput
	}
	return inTenant(ctx, s.db, tenant, true, func(tx *sql.Tx) (View, error) {
		view, err := guestThread(ctx, tx, tenant, proof)
		if err != nil {
			return View{}, err
		}
		return send(ctx, tx, tenant, view, "visitor", "", messageID, body)
	})
}

func agentThread(ctx context.Context, tx *sql.Tx, tenant, agent, interaction string) (View, error) {
	var view View
	err := tx.QueryRowContext(ctx, threadQuery+` AND t.interaction_id = $2 AND i.id = t.interaction_id AND i.assigned_agent_id = $3 AND i.state = 'active'`,
		tenant, interaction, agent).Scan(&view.ThreadID, &view.InteractionID, &view.State)
	if errors.Is(err, sql.ErrNoRows) {
		return View{}, ErrNotFound
	}
	return view, err
}

func (s *Store) ReadAgent(ctx context.Context, tenant, agent, interaction string) (View, error) {
	if !uuidPattern.MatchString(agent) || !uuidPattern.MatchString(interaction) {
		return View{}, ErrNotFound
	}
	return inTenant(ctx, s.db, tenant, true, func(tx *sql.Tx) (View, error) {
		view, err := agentThread(ctx, tx, tenant, agent, interaction)
		if err != nil {
			return View{}, err
		}
		return transcript(ctx, tx, tenant, view)
	})
}

func (s *Store) SendAgent(ctx context.Context, tenant, agent, interaction, messageID, body string) (View, error) {
	if !uuidPattern.MatchString(agent) || !uuidPattern.MatchString(interaction) {
		return View{}, ErrNotFound
	}
	if !validMessage(messageID, body) {
		return View{}, ErrInput
	}
	return inTenant(ctx, s.db, tenant, true, func(tx *sql.Tx) (View, error) {
		view, err := agentThread(ctx, tx, tenant, agent, interaction)
		if err != nil {
			return View{}, err
		}
		return send(ctx, tx, tenant, view, "agent", agent, messageID, body)
	})
}

func send(ctx context.Context, tx *sql.Tx, tenant string, view View, author, agent, messageID, body string) (View, error) {
	var previousAuthor, previousAgent, previousBody string
	err := tx.QueryRowContext(ctx, `SELECT author,COALESCE(agent_id::text,''),body FROM v2_chat.messages
		WHERE tenant_id = $1 AND thread_id = $2 AND id = $3`, tenant, view.ThreadID, messageID).
		Scan(&previousAuthor, &previousAgent, &previousBody)
	if err == nil {
		if previousAuthor != author || previousAgent != agent || previousBody != body {
			return View{}, ErrConflict
		}
		return transcript(ctx, tx, tenant, view)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return View{}, err
	}
	if view.State == "completed" || view.State == "wrap_up" || view.State == "abandoned" {
		return View{}, ErrConflict
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM v2_chat.messages WHERE tenant_id = $1 AND thread_id = $2`,
		tenant, view.ThreadID).Scan(&count); err != nil {
		return View{}, err
	}
	if count >= maxMessages {
		return View{}, ErrLimit
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO v2_chat.messages (tenant_id,thread_id,id,ordinal,author,agent_id,body)
		VALUES ($1,$2,$3,$4,$5,nullif($6,'')::uuid,$7)`, tenant, view.ThreadID, messageID, count+1, author, agent, body); err != nil {
		return View{}, err
	}
	return transcript(ctx, tx, tenant, view)
}
