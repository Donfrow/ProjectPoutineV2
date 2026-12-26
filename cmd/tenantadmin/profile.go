package main

import (
	"context"
	"database/sql"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"projectpoutinev2/internal/wirejson"
)

const historySQL = `
WITH recent AS (
 (SELECT at, actor, section, revision::text AS version FROM v2_tenantadmin.audit
 WHERE tenant_id=$1 ORDER BY revision DESC LIMIT 100)
 UNION ALL
 (SELECT h.at,h.actor,(CASE h.field WHEN 'login' THEN 'Login ID' ELSE 'Display name' END)
 ||' · '||coalesce(staff.email,h.staff_id::text),'Profile '||h.revision::text
 FROM v2_tenantadmin.profile_history h LEFT JOIN v2_identity.users staff
 ON staff.tenant_id=h.tenant_id AND staff.id=h.staff_id
 WHERE h.tenant_id=$1 ORDER BY h.at DESC LIMIT 100)
)
SELECT a.at,CASE WHEN a.section='workspace' AND a.actor::text='00000000-0000-0000-0000-000000000000'
 THEN 'Workspace cleanup' ELSE coalesce(u.display_name,a.actor::text) END,a.section,a.version FROM recent a
LEFT JOIN v2_identity.users u ON u.tenant_id=$1 AND u.id=a.actor ORDER BY a.at DESC LIMIT 100`

// Never infer ownership by sorting UUIDs.
func activeOwner(admins []string, stored string) string {
	if stored != "" && slices.Contains(admins, stored) {
		return stored
	}
	if len(admins) == 1 {
		return admins[0]
	}
	return ""
}

type profileInput struct {
	ID       string `json:"ID"`
	Name     string `json:"Name"`
	Previous string `json:"Previous"`
}

func profileEdit(out *snapshot, in change) (*User, string, int) {
	if !out.CanRename || out.Actor == "" || out.Actor != out.Owner {
		return nil, "", 403
	}
	var p profileInput
	if !wirejson.Decode(in.Value, &p) || p.ID == "" || !utf8.Valid(in.Value) {
		return nil, "", 400
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || len(p.Name) > 120 || strings.IndexFunc(p.Name, unicode.IsControl) >= 0 || strings.ContainsRune(p.Name, utf8.RuneError) {
		return nil, "", 400
	}
	return profileTarget(out, in, p.ID, p.Name, p.Previous)
}

var loginIDPattern = regexp.MustCompile(`^[a-z][a-z0-9._-]{2,63}$`)

func loginEdit(out *snapshot, in change) (*User, string, int) {
	if !out.CanRename || out.Actor == "" || out.Actor != out.Owner {
		return nil, "", 403
	}
	var p struct {
		ID       string  `json:"ID"`
		Previous *string `json:"Previous"`
		LoginID  string  `json:"LoginID"`
	}
	if !wirejson.Decode(in.Value, &p) || p.ID == "" || p.Previous == nil || !utf8.Valid(in.Value) {
		return nil, "", 400
	}
	login := strings.ToLower(strings.TrimSpace(p.LoginID))
	if !loginIDPattern.MatchString(login) {
		return nil, "", 400
	}
	return profileTarget(out, in, p.ID, login, *p.Previous)
}

func profileTarget(out *snapshot, in change, id, value, previous string) (*User, string, int) {
	for i := range out.Catalog.Users {
		u := &out.Catalog.Users[i]
		if u.ID != id {
			continue
		}
		switch u.Role {
		case "agent", "supervisor", "reporting", "quality":
		default:
			return nil, "", 403
		}
		if u.ID == out.Actor {
			return nil, "", 403
		}
		current := u.Name
		if in.Section == "login" {
			current = u.LoginID
		}
		if u.ProfileRevision != in.Revision || current != previous {
			return nil, "", 409
		}
		if value == current {
			return nil, "", 400
		}
		return u, value, 0
	}
	return nil, "", 403
}

func changeLogin(ctx context.Context, tx *sql.Tx, tenant string, out *snapshot, in change, fingerprint [32]byte) (int, string, error) {
	u, login, code := loginEdit(out, in)
	const invalid = "Use a different login ID of 3 to 64 characters. Start with a letter and use only letters a-z, digits, dots, hyphens or underscores."
	const stale = "This profile changed. Refresh before editing it again."
	const denied = "Choose an active staff member in this tenant."
	switch code {
	case 403:
		return code, denied, nil
	case 400:
		return code, invalid, nil
	case 409:
		return code, stale, nil
	}
	rev, err := strconv.ParseInt(in.Revision, 10, 64)
	if err != nil {
		return 409, stale, nil
	}
	var result string
	if err := tx.QueryRowContext(ctx, `SELECT v2_identity.set_staff_login($1,$2,$3,$4,$5,$6)`,
		tenant, u.ID, fingerprint[:], u.LoginID, login, rev).Scan(&result); err != nil {
		return 0, "", err
	}
	switch result {
	case "ok":
		u.LoginID = login
		u.ProfileRevision = strconv.FormatInt(rev+1, 10)
		return 0, "", nil
	case "stale":
		return 409, stale, nil
	case "invalid":
		return 400, invalid, nil
	case "reserved":
		return 409, "This login ID is reserved for another account. Choose a different login ID.", nil
	default:
		return 403, denied, nil
	}
}

// The caller holds the tenant advisory lock, checks the active admin and
// commits the update and append-only audit entry in the same transaction.
func renameStaff(ctx context.Context, tx *sql.Tx, tenant string, out *snapshot, in change) (int, string, error) {
	u, name, code := profileEdit(out, in)
	const stale = "This profile changed. Refresh before editing it again."
	switch code {
	case 403:
		return code, "Choose an active staff member in this tenant.", nil
	case 400:
		return code, "Enter a different display name of up to 120 bytes.", nil
	case 409:
		return code, stale, nil
	}
	if _, err := tx.ExecContext(ctx, "SELECT set_config('app.profile_actor',$1,true)", out.Actor); err != nil {
		return 0, "", err
	}
	var version int64
	err := tx.QueryRowContext(ctx, `
 WITH changed AS (
 UPDATE v2_identity.users u SET display_name=$4
 WHERE u.tenant_id=$1 AND u.id=$2 AND u.display_name=$3 AND u.active
 AND u.role IN ('agent','supervisor','reporting','quality')
 AND EXISTS (SELECT FROM v2_identity.users a JOIN v2_identity.tenants t ON t.id=a.tenant_id
 WHERE a.tenant_id=$1 AND a.id=$5 AND a.active AND a.role='admin' AND t.active)
 AND coalesce((SELECT max(revision) FROM v2_tenantadmin.profile_history h
 WHERE h.tenant_id=$1 AND h.staff_id=$2),0)=$6::bigint
 RETURNING u.tenant_id,u.id)
 INSERT INTO v2_tenantadmin.profile_history(tenant_id,staff_id,actor,revision)
 SELECT tenant_id,id,$5,$6::bigint+1 FROM changed RETURNING revision`,
		tenant, u.ID, u.Name, name, out.Actor, in.Revision).Scan(&version)
	if err == sql.ErrNoRows {
		return 409, stale, nil
	}
	if err != nil {
		return 0, "", err
	}
	u.Name = name
	u.ProfileRevision = strconv.FormatInt(version, 10)
	return 0, "", nil
}
