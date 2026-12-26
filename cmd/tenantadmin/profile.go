package main

import (
	"context"
	"database/sql"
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
 (SELECT h.at,h.actor,'Display name · '||coalesce(staff.email,h.staff_id::text),'Profile '||h.revision::text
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
	for i := range out.Catalog.Users {
		u := &out.Catalog.Users[i]
		if u.ID != p.ID {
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
		if u.ProfileRevision != in.Revision || u.Name != p.Previous {
			return nil, "", 409
		}
		if p.Name == u.Name {
			return nil, "", 400
		}
		return u, p.Name, 0
	}
	return nil, "", 403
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
