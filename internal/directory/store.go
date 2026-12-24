// Package directory provides private, tenant-scoped lookup tables and contact books.
package directory

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"projectpoutinev2/internal/identity"
)

type Store struct{ db *sql.DB }

func New(db *sql.DB) *Store { return &Store{db} }

var (
	Invalid  = errors.New("invalid directory request")
	Missing  = errors.New("directory item unavailable")
	Conflict = errors.New("revision, limit or reference conflict")
	uuid     = regexp.MustCompile("^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$")
	phone    = regexp.MustCompile("^[+]?[0-9]{1,32}$")
)

type Request struct {
	Action   string  `json:"action"`
	Scope    string  `json:"scope"`
	Book     string  `json:"book"`
	Person   string  `json:"person"`
	Edit     bool    `json:"edit"`
	ID       string  `json:"id"`
	Revision int64   `json:"revision"`
	Name     string  `json:"name"`
	Phone    string  `json:"phone"`
	Company  string  `json:"company"`
	Segment  string  `json:"segment"`
	Units    int32   `json:"units"`
	Active   bool    `json:"active"`
	Note     *string `json:"note"`
	Search   string  `json:"search"`
	Limit    int     `json:"limit"`
	Offset   int     `json:"offset"`
}
type Entry struct {
	ID       string  `json:"id"`
	Revision int64   `json:"revision,omitempty"`
	Name     string  `json:"name,omitempty"`
	Phone    string  `json:"phone,omitempty"`
	Company  string  `json:"company,omitempty"`
	Segment  string  `json:"segment,omitempty"`
	Units    int32   `json:"units"`
	Active   bool    `json:"active"`
	Note     *string `json:"note,omitempty"`
}
type Result struct {
	ID       string  `json:"id,omitempty"`
	Revision int64   `json:"revision,omitempty"`
	Entries  []Entry `json:"entries"`
	Total    int     `json:"total"`
}

func valid(v string, n int) bool {
	return utf8.ValidString(v) && utf8.RuneCountInString(v) <= n && !strings.ContainsRune(v, 0)
}
func normalize(v string) string {
	v = strings.NewReplacer(" ", "", "-", "", ".", "", "(", "", ")", "").Replace(v)
	if !phone.MatchString(v) {
		return ""
	}
	return strings.TrimPrefix(v, "+")
}

func (s *Store) run(ctx context.Context, tenant string, fn func(*sql.Tx) error) error {
	if !uuid.MatchString(tenant) {
		return Missing
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	// Serialize with lifecycle removal and suspension as well as quota checks.
	if _, e = tx.ExecContext(ctx, "SELECT set_config('app.current_tenant',$1,true),pg_advisory_xact_lock(hashtextextended($1,963634))", tenant); e != nil {
		return e
	}
	var active bool
	if e = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM v2_identity.tenants WHERE id=$1 AND active)", tenant).Scan(&active); e != nil {
		return e
	}
	if !active {
		return Missing
	}
	if e = fn(tx); e != nil {
		var pg *pgconn.PgError
		switch {
		case errors.Is(e, sql.ErrNoRows):
			return Missing
		case errors.As(e, &pg) && pg.Code == "23505":
			return Conflict
		case errors.As(e, &pg) && pg.Code == "23503":
			return Missing
		}
		return e
	}
	return tx.Commit()
}

// Lookup is a trusted workflow operation, deliberately absent from the HTTP API.
// Only non-sensitive workflow columns are returned.
func (s *Store) Lookup(ctx context.Context, tenant, table, key string) (Entry, error) {
	var v Entry
	p := normalize(key)
	if !uuid.MatchString(table) || p == "" {
		return v, Invalid
	}
	e := s.run(ctx, tenant, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT id,revision,phone,segment,units,active FROM v2_directory.data_rows WHERE tenant_id=$1 AND book=$2 AND phone=$3", tenant, table, p).Scan(&v.ID, &v.Revision, &v.Phone, &v.Segment, &v.Units, &v.Active)
	})
	return v, e
}

func (s *Store) Apply(ctx context.Context, a identity.Session, kind string, q Request) (Result, error) {
	var out Result
	if !uuid.MatchString(a.UserID) || (a.Role != "admin" && a.Role != "agent" && a.Role != "supervisor") {
		return out, Missing
	}
	if kind != "table" && kind != "directory" {
		return out, Invalid
	}
	if q.Limit == 0 {
		q.Limit = 50
	}
	if q.Limit < 1 || q.Limit > 200 || q.Offset < 0 || !valid(q.Name, 80) || !valid(q.Company, 80) || !valid(q.Search, 80) || !valid(q.Phone, 80) || !valid(q.Segment, 80) || q.Note != nil && !valid(*q.Note, 300) {
		return out, Invalid
	}
	for _, id := range []string{q.ID, q.Book, q.Person} {
		if id != "" && !uuid.MatchString(id) {
			return out, Missing
		}
	}
	admin := a.Role == "admin"
	t := a.TenantID
	err := s.run(ctx, t, func(tx *sql.Tx) error {
		var allowed bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM v2_identity.users WHERE tenant_id=$1 AND id=$2 AND role=$3 AND active)", t, a.UserID, a.Role).Scan(&allowed); err != nil {
			return err
		}
		if !allowed {
			return Missing
		}
		switch q.Action {
		case "createBook":
			if !admin {
				return Missing
			}
			if strings.TrimSpace(q.Name) == "" {
				return Invalid
			}
			return tx.QueryRowContext(ctx, "INSERT INTO v2_directory.books(tenant_id,kind,name,creator) SELECT $1,$2,$3,$4 WHERE (SELECT count(*) FROM v2_directory.books WHERE tenant_id=$1 AND kind=$2)<25 RETURNING id", t, kind, strings.TrimSpace(q.Name), a.UserID).Scan(&out.ID)
		case "books":
			rows, e := tx.QueryContext(ctx, `SELECT id,name FROM v2_directory.books b WHERE tenant_id=$1 AND kind=$2 AND ($3 OR EXISTS(SELECT FROM v2_directory.access g WHERE g.tenant_id=b.tenant_id AND g.book=b.id AND g.person=$4 AND NOT g.revoked)) ORDER BY lower(name),id`, t, kind, admin, a.UserID)
			if e != nil {
				return e
			}
			defer rows.Close()
			for rows.Next() {
				var v Entry
				if e = rows.Scan(&v.ID, &v.Name); e != nil {
					return e
				}
				out.Entries = append(out.Entries, v)
			}
			out.Total = len(out.Entries)
			return rows.Err()
		}
		if kind == "directory" && (q.Scope == "personal" || q.Scope == "shared") {
			if q.Book != "" || q.Scope == "personal" && admin {
				return Missing
			}
			return contacts(ctx, tx, a, q, &out)
		}
		if !uuid.MatchString(q.Book) {
			return Missing
		}
		var id string
		if err := tx.QueryRowContext(ctx, "SELECT id FROM v2_directory.books WHERE tenant_id=$1 AND id=$2 AND kind=$3", t, q.Book, kind).Scan(&id); err != nil {
			return err
		}
		switch q.Action {
		case "deleteBook":
			if !admin {
				return Missing
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM v2_directory.access WHERE tenant_id=$1 AND book=$2 AND revoked", t, q.Book); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "DELETE FROM v2_directory.books WHERE tenant_id=$1 AND id=$2", t, q.Book)
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "23503" {
				return Conflict
			}
			return err
		case "grant", "revoke":
			if !admin || !uuid.MatchString(q.Person) || q.Person == a.UserID {
				return Missing
			}
			if q.Action == "revoke" {
				return tx.QueryRowContext(ctx, "UPDATE v2_directory.access SET revoked=true,revision=revision+1 WHERE tenant_id=$1 AND book=$2 AND person=$3 AND revision=$4 AND NOT revoked RETURNING revision", t, q.Book, q.Person, q.Revision).Scan(&out.Revision)
			}
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM v2_identity.users WHERE tenant_id=$1 AND id=$2 AND role IN ('agent','supervisor') AND active)", t, q.Person).Scan(&allowed); err != nil {
				return err
			}
			if !allowed {
				return Missing
			}
			if kind == "directory" && (q.Edit || q.Segment != "") || kind == "table" && q.Segment == "" {
				return Invalid
			}
			if q.Revision == 0 {
				return tx.QueryRowContext(ctx, `INSERT INTO v2_directory.access(tenant_id,book,person,segment,editable) VALUES($1,$2,$3,$4,$5) RETURNING revision`, t, q.Book, q.Person, q.Segment, q.Edit).Scan(&out.Revision)
			}
			return tx.QueryRowContext(ctx, `UPDATE v2_directory.access SET segment=$4,editable=$5,revoked=false,revision=revision+1 WHERE tenant_id=$1 AND book=$2 AND person=$3 AND revision=$6 RETURNING revision`, t, q.Book, q.Person, q.Segment, q.Edit, q.Revision).Scan(&out.Revision)
		}
		var segment string
		edit := admin
		if !admin {
			if err := tx.QueryRowContext(ctx, "SELECT segment,editable FROM v2_directory.access WHERE tenant_id=$1 AND book=$2 AND person=$3 AND NOT revoked", t, q.Book, a.UserID).Scan(&segment, &edit); err != nil {
				return err
			}
		}
		if kind == "table" {
			return data(ctx, tx, a, q, segment, edit, &out)
		}
		if q.Scope != "directory" {
			return Invalid
		}
		return contacts(ctx, tx, a, q, &out)
	})
	if err != nil {
		return Result{}, err
	}
	return out, nil
}

func pattern(search string) string {
	return "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_", "*", "%").Replace(search) + "%"
}

func data(ctx context.Context, tx *sql.Tx, a identity.Session, q Request, segment string, edit bool, out *Result) error {
	admin := a.Role == "admin"
	t := a.TenantID
	const where = "tenant_id=$1 AND book=$2 AND ($3 OR segment=$4)"
	if q.Action == "list" {
		const filter = where + ` AND (phone ILIKE $5 ESCAPE '!' OR segment ILIKE $5 ESCAPE '!' OR ($3 AND note ILIKE $5 ESCAPE '!'))`
		args := []any{t, q.Book, admin, segment, pattern(q.Search)}
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM v2_directory.data_rows WHERE "+filter, args...).Scan(&out.Total); err != nil {
			return err
		}
		rows, e := tx.QueryContext(ctx, "SELECT id,revision,phone,segment,units,active,CASE WHEN $3 THEN note END FROM v2_directory.data_rows WHERE "+filter+" ORDER BY phone,id LIMIT $6 OFFSET $7", append(args, q.Limit, q.Offset)...)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var v Entry
			if e = rows.Scan(&v.ID, &v.Revision, &v.Phone, &v.Segment, &v.Units, &v.Active, &v.Note); e != nil {
				return e
			}
			out.Entries = append(out.Entries, v)
		}
		return rows.Err()
	}
	if !edit || !admin && q.Note != nil {
		return Missing
	}
	if q.Action == "delete" {
		if !admin || q.ID == "" {
			return Missing
		}
		return tx.QueryRowContext(ctx, "DELETE FROM v2_directory.data_rows WHERE "+where+" AND id=$5 AND revision=$6 RETURNING id", t, q.Book, admin, segment, q.ID, q.Revision).Scan(&out.ID)
	}
	if q.Action != "save" || normalize(q.Phone) == "" || strings.TrimSpace(q.Segment) == "" {
		return Invalid
	}
	if !admin && segment != q.Segment {
		return Missing
	}
	if q.ID == "" && q.Revision == 0 {
		// Prevent unique-key probing outside a limited editor's row scope.
		if !admin {
			return Missing
		}
		return tx.QueryRowContext(ctx, `INSERT INTO v2_directory.data_rows(tenant_id,book,phone,segment,units,active,note)
 SELECT $1,$2,$3,$4,$5,$6,coalesce($7,'') WHERE (SELECT count(*) FROM v2_directory.data_rows WHERE tenant_id=$1 AND book=$2)<1000 RETURNING id,revision`, t, q.Book, normalize(q.Phone), q.Segment, q.Units, q.Active, q.Note).Scan(&out.ID, &out.Revision)
	}
	if q.ID == "" || q.Revision < 1 {
		return Invalid
	}
	return tx.QueryRowContext(ctx, `UPDATE v2_directory.data_rows SET revision=revision+1,phone=$7,segment=$8,units=$9,active=$10,note=coalesce($11,note)
 WHERE `+where+` AND id=$5 AND revision=$6 AND ($3 OR phone=$7) RETURNING id,revision`, t, q.Book, admin, segment, q.ID, q.Revision, normalize(q.Phone), q.Segment, q.Units, q.Active, q.Note).Scan(&out.ID, &out.Revision)
}

func contacts(ctx context.Context, tx *sql.Tx, a identity.Session, q Request, out *Result) error {
	var person, book any
	limit := 500
	if q.Scope == "personal" {
		person = a.UserID
		limit = 200
	}
	if q.Scope == "directory" {
		book = q.Book
	}
	args := []any{a.TenantID, q.Scope, person, book}
	const where = "tenant_id=$1 AND scope=$2 AND person IS NOT DISTINCT FROM $3 AND book IS NOT DISTINCT FROM $4"
	if q.Action == "list" {
		const filter = where + ` AND (name ILIKE $5 ESCAPE '!' OR company ILIKE $5 ESCAPE '!' OR phone ILIKE $5 ESCAPE '!')`
		args = append(args, pattern(q.Search))
		if e := tx.QueryRowContext(ctx, "SELECT count(*) FROM v2_directory.contacts WHERE "+filter, args...).Scan(&out.Total); e != nil {
			return e
		}
		rows, e := tx.QueryContext(ctx, "SELECT id,revision,name,phone,company,note FROM v2_directory.contacts WHERE "+filter+" ORDER BY lower(name),id LIMIT $6 OFFSET $7", append(args, q.Limit, q.Offset)...)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var v Entry
			if e = rows.Scan(&v.ID, &v.Revision, &v.Name, &v.Phone, &v.Company, &v.Note); e != nil {
				return e
			}
			out.Entries = append(out.Entries, v)
		}
		return rows.Err()
	}
	if a.Role != "admin" && q.Scope != "personal" {
		return Missing
	}
	if q.Action == "delete" && q.ID != "" {
		return tx.QueryRowContext(ctx, "DELETE FROM v2_directory.contacts WHERE "+where+" AND id=$5 AND revision=$6 RETURNING id", append(args, q.ID, q.Revision)...).Scan(&out.ID)
	}
	if q.Action != "save" || strings.TrimSpace(q.Name) == "" || !phone.MatchString(q.Phone) {
		return Invalid
	}
	args = append(args, strings.TrimSpace(q.Name), q.Phone, q.Company, q.Note)
	if q.ID == "" && q.Revision == 0 {
		return tx.QueryRowContext(ctx, `INSERT INTO v2_directory.contacts(tenant_id,scope,person,book,name,phone,company,note)
 SELECT $1,$2,$3,$4,$5,$6,$7,coalesce($8,'') WHERE (SELECT count(*) FROM v2_directory.contacts WHERE `+where+`)<$9 RETURNING id,revision`, append(args, limit)...).Scan(&out.ID, &out.Revision)
	}
	if q.ID == "" || q.Revision < 1 {
		return Invalid
	}
	return tx.QueryRowContext(ctx, "UPDATE v2_directory.contacts SET name=$5,phone=$6,company=$7,note=coalesce($8,note),revision=revision+1 WHERE "+where+" AND id=$9 AND revision=$10 RETURNING id,revision", append(args, q.ID, q.Revision)...).Scan(&out.ID, &out.Revision)
}
