package quality

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	ErrNotFound = errors.New("quality item is unavailable")
	ErrConflict = errors.New("quality request conflicts with current state")
	ErrInput    = errors.New("check the quality request")
	ErrLimit    = errors.New("local quality limit reached")
	uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	questionID  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
)

const (
	maxCards     = 100
	maxRevisions = 100
	maxQuestions = 50
)

type Question struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Weight int    `json:"weight"`
}

type Revision struct {
	Number    int64      `json:"number"`
	Questions []Question `json:"questions"`
}

type Card struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Head     int64    `json:"head"`
	Revision Revision `json:"revision"`
}

type Store struct{ db *sql.DB }

func New(db *sql.DB) *Store { return &Store{db: db} }

// Actor is bound by the signed-in HTTP handler, never by request JSON.
type Actor struct {
	TenantID, UserID, Role string
	Fingerprint            [32]byte
}

type limits struct{ note, coaching int }

func tenantTx[T any](ctx context.Context, db *sql.DB, a Actor, run func(*sql.Tx) (T, error)) (T, error) {
	return scopedTx(ctx, db, a, "quality", func(tx *sql.Tx, _ limits) (T, error) { return run(tx) })
}

func scopedTx[T any](ctx context.Context, db *sql.DB, a Actor, role string, run func(*sql.Tx, limits) (T, error)) (T, error) {
	var empty T
	if !uuidPattern.MatchString(a.TenantID) || !uuidPattern.MatchString(a.UserID) || a.Role != role || a.Fingerprint == [32]byte{} {
		return empty, ErrNotFound
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT set_config('app.current_tenant', $1, true),set_config('lock_timeout','2s',true)`, a.TenantID); err != nil {
		return empty, err
	}
	var l limits
	check := func() error {
		err := tx.QueryRowContext(ctx, "SELECT * FROM v2_quality.lock_session($1,$2,$3,$4)", a.TenantID, a.UserID, a.Role, a.Fingerprint[:]).Scan(&l.note, &l.coaching)
		if errors.Is(err, sql.ErrNoRows) || err == nil && (l.note < 1 || l.note > 10000 || l.coaching < 1 || l.coaching > 500) {
			return ErrNotFound
		}
		return err
	}
	if err := check(); err != nil {
		return empty, err
	}
	result, err := run(tx, l)
	if err != nil {
		return empty, err
	}
	// A slow or contended operation may have outlived the session.
	if err := check(); err != nil {
		return empty, err
	}
	if err := tx.Commit(); err != nil {
		return empty, err
	}
	return result, nil
}

func validText(value string, maxCharacters int) bool {
	return len(value) <= maxCharacters*4 && utf8.ValidString(value) && utf8.RuneCountInString(value) <= maxCharacters &&
		strings.TrimSpace(value) != "" && !strings.ContainsRune(value, '\x00')
}

func encodeQuestions(questions []Question) ([]byte, error) {
	if len(questions) == 0 || len(questions) > maxQuestions {
		return nil, ErrInput
	}
	ids := make(map[string]bool, len(questions))
	for _, question := range questions {
		if !questionID.MatchString(question.ID) || ids[question.ID] || !validText(question.Text, 240) || question.Weight < 1 || question.Weight > 100 {
			return nil, ErrInput
		}
		ids[question.ID] = true
	}
	return json.Marshal(questions)
}

func (s *Store) Cards(ctx context.Context, a Actor) ([]Card, error) {
	tenant := a.TenantID
	return tenantTx(ctx, s.db, a, func(tx *sql.Tx) ([]Card, error) {
		rows, err := tx.QueryContext(ctx, `SELECT c.id,c.name,c.head,r.questions FROM v2_quality.cards AS c
			JOIN v2_quality.revisions AS r ON r.tenant_id = c.tenant_id AND r.card_id = c.id AND r.number = c.head
			WHERE c.tenant_id = $1 ORDER BY lower(c.name),c.id LIMIT 100`, tenant)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		cards := make([]Card, 0)
		for rows.Next() {
			var card Card
			var questions []byte
			if err := rows.Scan(&card.ID, &card.Name, &card.Head, &questions); err != nil {
				return nil, err
			}
			if err := json.Unmarshal(questions, &card.Revision.Questions); err != nil {
				return nil, err
			}
			card.Revision.Number = card.Head
			cards = append(cards, card)
		}
		return cards, rows.Err()
	})
}

func insertRevision(ctx context.Context, tx *sql.Tx, tenant, actor, id string, number int64, questions []byte) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO v2_quality.revisions (tenant_id,card_id,number,questions,author_id)
		VALUES ($1,$2,$3,$4::jsonb,$5)`, tenant, id, number, string(questions), actor)
	return err
}

func (s *Store) CreateCard(ctx context.Context, a Actor, name string, questions []Question) (Card, error) {
	tenant, actor := a.TenantID, a.UserID
	name = strings.TrimSpace(name)
	if !validText(name, 120) || strings.ContainsAny(name, "\r\n") || !uuidPattern.MatchString(actor) {
		return Card{}, ErrInput
	}
	encoded, err := encodeQuestions(questions)
	if err != nil {
		return Card{}, err
	}
	return tenantTx(ctx, s.db, a, func(tx *sql.Tx) (Card, error) {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(($1::uuid)::text, 171706))`, tenant); err != nil {
			return Card{}, err
		}
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM v2_quality.cards WHERE tenant_id = $1`, tenant).Scan(&count); err != nil {
			return Card{}, err
		}
		if count >= maxCards {
			return Card{}, ErrLimit
		}
		card := Card{Name: name, Head: 1, Revision: Revision{Number: 1, Questions: questions}}
		err := tx.QueryRowContext(ctx, `INSERT INTO v2_quality.cards (tenant_id,name) VALUES ($1,$2)
			ON CONFLICT DO NOTHING RETURNING id`, tenant, name).Scan(&card.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return Card{}, ErrConflict
		}
		if err != nil {
			return Card{}, err
		}
		return card, insertRevision(ctx, tx, tenant, actor, card.ID, card.Head, encoded)
	})
}

func (s *Store) AddVersion(ctx context.Context, a Actor, id string, expectedHead int64, questions []Question) (Card, error) {
	tenant, actor := a.TenantID, a.UserID
	if !uuidPattern.MatchString(id) || !uuidPattern.MatchString(actor) {
		return Card{}, ErrNotFound
	}
	if expectedHead < 1 {
		return Card{}, ErrInput
	}
	encoded, err := encodeQuestions(questions)
	if err != nil {
		return Card{}, err
	}
	return tenantTx(ctx, s.db, a, func(tx *sql.Tx) (Card, error) {
		card := Card{ID: id}
		err := tx.QueryRowContext(ctx, `SELECT name,head FROM v2_quality.cards WHERE tenant_id = $1 AND id = $2 FOR UPDATE`,
			tenant, id).Scan(&card.Name, &card.Head)
		if errors.Is(err, sql.ErrNoRows) {
			return Card{}, ErrNotFound
		}
		if err != nil {
			return Card{}, err
		}
		if card.Head != expectedHead {
			return Card{}, ErrConflict
		}
		if card.Head >= maxRevisions {
			return Card{}, ErrLimit
		}
		card.Head++
		if err := insertRevision(ctx, tx, tenant, actor, id, card.Head, encoded); err != nil {
			return Card{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE v2_quality.cards SET head = $3 WHERE tenant_id = $1 AND id = $2`, tenant, id, card.Head); err != nil {
			return Card{}, err
		}
		card.Revision = Revision{Number: card.Head, Questions: questions}
		return card, nil
	})
}

func findRevision(ctx context.Context, tx *sql.Tx, tenant, id string, number int64) (Revision, error) {
	var encoded []byte
	err := tx.QueryRowContext(ctx, `SELECT questions FROM v2_quality.revisions
		WHERE tenant_id = $1 AND card_id = $2 AND number = $3`, tenant, id, number).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return Revision{}, ErrNotFound
	}
	if err != nil {
		return Revision{}, err
	}
	item := Revision{Number: number}
	if err := json.Unmarshal(encoded, &item.Questions); err != nil {
		return Revision{}, err
	}
	return item, nil
}

func (s *Store) Version(ctx context.Context, a Actor, id string, number int64) (Revision, error) {
	tenant := a.TenantID
	if !uuidPattern.MatchString(id) || number < 1 {
		return Revision{}, ErrNotFound
	}
	return tenantTx(ctx, s.db, a, func(tx *sql.Tx) (Revision, error) {
		return findRevision(ctx, tx, tenant, id, number)
	})
}
