// Tenant setup is independent of the voice and callback workers.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/servicehealth"
	"projectpoutinev2/internal/wirejson"
)

type service struct{ db *sql.DB }
type change struct {
	Section  string          `json:"Section"`
	Revision string          `json:"Revision"`
	Value    json.RawMessage `json:"Value"`
}
type entry struct {
	At                       time.Time
	Actor, Section, Revision string
}
type snapshot struct {
	ActivationRevision      string
	CanRename               bool
	Catalog                 Catalog
	Config                  Config
	Revision, Actor, Owner  string
	Permissions             []string
	Audit                   []entry
	BusinessZone            string
	VariableKinds           []variableKind
	VariableUses            map[string][]VariableUse
	VariableUsesUnavailable bool
	SettingCatalog          []settingDefinition
}

const catalogSQL = `
SELECT json_build_object(
 'Users',coalesce((SELECT json_agg(json_build_object('ID',u.id,'Name',display_name,'Email',email,'Role',role,
 'LoginID',coalesce((SELECT l.login_id FROM v2_identity.login_aliases l
 WHERE l.tenant_id=u.tenant_id AND l.user_id=u.id AND l.is_current),''),
 'ProfileRevision',coalesce((SELECT max(h.revision) FROM v2_tenantadmin.profile_history h
 WHERE h.tenant_id=u.tenant_id AND h.staff_id=u.id),0)::text) ORDER BY u.id)
 FROM v2_identity.users u JOIN v2_identity.tenants t ON t.id=u.tenant_id WHERE u.tenant_id=$1 AND u.active AND t.active),'[]'),
 'Queues',coalesce((SELECT json_agg(json_build_object('ID',q.id,'Name',q.name,'Members',
 ARRAY(SELECT m.agent_id FROM v2_routing.queue_members m WHERE m.tenant_id=q.tenant_id AND m.queue_id=q.id ORDER BY m.agent_id)) ORDER BY q.name)
 FROM v2_routing.queues q WHERE q.tenant_id=$1),'[]'),
 'Resources',coalesce((SELECT json_agg(json_build_object('ID',id,'Kind',kind,'Name',name,'Number',number,'Domain',domain,'Revision',revision::text) ORDER BY kind,number)
 FROM v2_tenantadmin.resources),'[]'),
 'Workflows',coalesce((SELECT json_agg(json_build_object('ID',id,'Name',name,'Channel',channel,'Role',role,'Revision',active::text) ORDER BY name)
 FROM v2_workflow.workflows WHERE tenant_id=$1 AND active>0),'[]'))`

func (s service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if r.URL.Path == "/healthz" && r.Method == "GET" {
		if s.db.PingContext(ctx) != nil {
			w.WriteHeader(503)
		} else {
			w.WriteHeader(204)
		}
		return
	}
	fail := func(status int, msg string) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]string{"error": msg})
	}
	unavailable := func(err error) {
		log.Printf("setup unavailable (%T)", err)
		fail(503, "Tenant settings unavailable. Refresh and retry.")
	}
	simulate := r.URL.Path == "/api/admin/setup/preview"
	post := r.Method == "POST"
	if r.Host != "localhost:28446" || r.URL.RawQuery != "" || (!simulate && r.URL.Path != "/api/admin/setup") || (!post && (simulate || r.Method != "GET")) ||
		(post && (len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != "https://localhost:28446" || r.Header.Get("Content-Type") != "application/json")) {
		fail(403, "Invalid setup request.")
		return
	}
	cookies := r.CookiesNamed("__Host-poutinev2")
	if len(cookies) != 1 {
		fail(401, "Sign in again.")
		return
	}
	actor, err := identity.New(s.db).Session(ctx, cookies[0].Value)
	if errors.Is(err, identity.ErrSession) {
		fail(401, "Sign in again.")
		return
	}
	if err != nil {
		unavailable(err)
		return
	}
	if actor.Role != "admin" {
		fail(403, "Tenant administrator required.")
		return
	}
	var in change
	if post {
		raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
		if e != nil || !wirejson.Decode(raw, &in) || !bytes.HasPrefix(bytes.TrimSpace(in.Value), []byte("{")) || simulate != (in.Section == "") {
			fail(400, "Invalid settings.")
			return
		}
	}
	tenant := actor.TenantID
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		unavailable(err)
		return
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true),pg_advisory_xact_lock(hashtextextended($1,963634))`, tenant); err != nil {
		unavailable(err)
		return
	}
	out := snapshot{Actor: actor.UserID, Audit: []entry{}}
	// A sign-out or expiry may win while a read or edit waits for the
	// tenant lock or the workflow owner. Check with fresh read-committed
	// snapshots under the tenant fence, including before returning data.
	fingerprint := sha256.Sum256([]byte(cookies[0].Value))
	authorized := func() bool {
		var current bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM v2_identity.sessions s
 JOIN v2_identity.users u ON u.tenant_id=s.tenant_id AND u.id=s.user_id
 JOIN v2_identity.tenants t ON t.id=s.tenant_id
 WHERE s.tenant_id=$1 AND s.user_id=$2 AND s.token_hash=$3 AND s.expires_at>clock_timestamp()
 AND t.active AND u.active AND u.role='admin')`,
			tenant, actor.UserID, fingerprint[:]).Scan(&current); err != nil {
			unavailable(err)
			return false
		}
		if !current {
			fail(401, "Sign in again.")
		}
		return current
	}
	if !authorized() {
		return
	}
	var b []byte
	if err = tx.QueryRowContext(ctx, catalogSQL, tenant).Scan(&b); err != nil {
		unavailable(err)
		return
	}
	if err = json.Unmarshal(b, &out.Catalog); err != nil {
		unavailable(err)
		return
	}
	// Voice bindings pin revision. Group edits advance only the edit fence,
	// stored alongside the config so pruning audit rows cannot rewind it.
	var rev, activation int64
	err = tx.QueryRowContext(ctx, `SELECT owner_id,revision,
 greatest(revision,(config->>'EditRevision')::bigint),config
 FROM v2_tenantadmin.setup WHERE tenant_id=$1`, tenant).Scan(&out.Owner, &activation, &rev, &b)
	if err == nil {
		err = json.Unmarshal(b, &out.Config)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		unavailable(err)
		return
	}
	admins := []string{}
	for _, u := range out.Catalog.Users {
		if u.Role == "admin" {
			admins = append(admins, u.ID)
		}
	}
	if !slices.Contains(admins, out.Actor) {
		fail(403, "Inactive administrator.")
		return
	}
	out.Owner = activeOwner(admins, out.Owner)
	out.Config.pruneDialing(out.Catalog)
	legacy := out.Config.Accounts == nil
	out.Config.Accounts = out.Config.accountGrants(out.Catalog, out.Owner)
	out.CanRename = out.Actor == out.Owner
	// Only the settings owner may inspect declarations and model
	// overrides. Existing group grants never confer these capabilities.
	registry := in.Section == "variables" || in.Section == "defaults"
	model := in.Section == "variablePreview" || in.Section == "settingPreview" || in.Section == "expressionPreview"
	if (registry || model) && out.Actor != out.Owner {
		fail(403, "Only the settings owner may manage variables and system defaults.")
		return
	}
	// A single expression uses only the current declaration types. Avoid
	// scanning all saved workflows for each sample the editor tries.
	if out.Actor == out.Owner && in.Section != "expressionPreview" {
		if err = out.loadVariableUses(ctx, tx); err != nil {
			unavailable(err)
			return
		}
	}
	if post && (in.Section == "profile" || in.Section == "login") {
		if !out.CanRename {
			fail(403, "Only the settings owner may change staff profiles.")
			return
		}
		var status int
		var msg string
		var e error
		if in.Section == "login" {
			status, msg, e = changeLogin(ctx, tx, tenant, &out, in, fingerprint)
		} else {
			status, msg, e = renameStaff(ctx, tx, tenant, &out, in)
		}
		if e != nil {
			unavailable(e)
			return
		}
		if status != 0 {
			fail(status, msg)
			return
		}
	} else if post {
		if in.Revision != strconv.FormatInt(rev, 10) {
			fail(409, "Settings changed. Refresh before trying again.")
			return
		}
		if simulate {
			result, e := preview(out.Catalog, out.Config, in.Value)
			if !authorized() {
				return
			}
			if e != nil {
				fail(400, e.Error())
				return
			}
			json.NewEncoder(w).Encode(result)
			return
		}
		if out.Owner == "" {
			fail(409, "Resolve the tenant settings owner before saving.")
			return
		}
		if (in.Section == "variables" || in.Section == "variablePreview") && out.VariableUsesUnavailable {
			fail(409, "Workflow dependencies are unavailable. Restore access to saved revisions before editing variables.")
			return
		}
		if model {
			var result any
			// No setup row is normal for a new tenant at revision zero.
			// Never propagate a previous database lookup into a trial.
			var err error
			switch in.Section {
			case "expressionPreview":
				result = out.Config.previewExpression(in.Value)
			case "variablePreview":
				result, err = previewVariables(ctx, tx, out.Config, in.Value)
			default:
				result, err = out.Config.previewSetting(in.Value)
			}
			if !authorized() {
				return
			}
			if err != nil {
				fail(400, err.Error())
				return
			}
			json.NewEncoder(w).Encode(result)
			return
		}
		if !registry && !slices.Contains(permissions(out.Config, out.Actor, out.Owner), in.Section) {
			fail(403, "You cannot change this section.")
			return
		}
		switch in.Section {
		case "variables":
			err = out.Config.changeVariable(in.Value, out.VariableUses)
			// A newly typed operand can constrain other inputs. Return fresh
			// choices and recheck the resulting state before committing.
			if err == nil {
				out.VariableUses, err = variableUses(ctx, tx, out.Config.declarations())
				if err != nil && !errors.Is(err, errVariableUsage) {
					unavailable(err)
					return
				}
			}
		case "defaults":
			err = out.Config.changeDefault(in.Value)
		default:
			err = applyChange(out.Catalog, &out.Config, out.Owner, in)
		}
		if err != nil {
			if errors.Is(err, errAssignedPlan) || errors.Is(err, errVariableUsage) {
				fail(409, err.Error())
				return
			}
			fail(400, err.Error())
			return
		}
		rev++
		accessChange := in.Section == "groups" || in.Section == "accounts"
		stored := out.Config
		if legacy && !accessChange {
			// Unrelated edits must not change how future admins are provisioned.
			stored.Accounts = nil
		}
		b, err = json.Marshal(stored)
		if err != nil {
			unavailable(err)
			return
		}
		if registry && activation > 0 {
			key := "Variables"
			if in.Section == "defaults" {
				key = "Defaults"
			}
			err = tx.QueryRowContext(ctx, `UPDATE v2_tenantadmin.setup SET owner_id=$2,
 config=config || jsonb_build_object($5::text,$3::jsonb->$5::text,'EditRevision',$4::bigint)
 WHERE tenant_id=$1 RETURNING revision`, tenant, out.Owner, b, rev, key).Scan(&activation)
		} else if (accessChange || in.Section == "dialing") && activation > 0 {
			// Keep every other field (including unknown routing fields) intact
			// while the active generation still references this row.
			err = tx.QueryRowContext(ctx, `UPDATE v2_tenantadmin.setup SET owner_id=$2,
 config=(CASE WHEN $5 THEN jsonb_set(config,'{People}',
   coalesce(nullif(config->'People','null'::jsonb),'{}'::jsonb)
   || jsonb_build_object('Groups',$3::jsonb#>'{People,Groups}'))
   ELSE config END) || jsonb_build_object('Accounts',$3::jsonb->'Accounts','Dialing',$3::jsonb->'Dialing','EditRevision',$4::bigint)
 WHERE tenant_id=$1 RETURNING revision`, tenant, out.Owner, b, rev, in.Section == "groups").Scan(&activation)
		} else {
			activation = rev
			_, err = tx.ExecContext(ctx, `INSERT INTO v2_tenantadmin.setup(tenant_id,owner_id,revision,config) VALUES($1,$2,$3,$4)
 ON CONFLICT(tenant_id) DO UPDATE SET owner_id=excluded.owner_id,revision=excluded.revision,config=excluded.config`, tenant, out.Owner, rev, b)
		}
		if err != nil {
			unavailable(err)
			return
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO v2_tenantadmin.audit(tenant_id,revision,actor,section) VALUES($1,$2,$3,$4)`, tenant, rev, out.Actor, in.Section)
		if err != nil {
			unavailable(err)
			return
		}
	}
	out.Revision = strconv.FormatInt(rev, 10)
	out.ActivationRevision = strconv.FormatInt(activation, 10)
	out.Permissions = permissions(out.Config, out.Actor, out.Owner)
	out.BusinessZone = out.Config.businessZone()
	if out.Actor == out.Owner {
		out.VariableKinds, out.SettingCatalog = variableKinds, settingCatalog
		out.Permissions = append(out.Permissions, "variables", "defaults")
	} else {
		out.Config.Variables, out.Config.Defaults = nil, nil
	}
	rows, err := tx.QueryContext(ctx, historySQL, tenant)
	if err != nil {
		unavailable(err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var e entry
		if err = rows.Scan(&e.At, &e.Actor, &e.Section, &e.Revision); err != nil {
			unavailable(err)
			return
		}
		out.Audit = append(out.Audit, e)
	}
	if err = rows.Err(); err != nil {
		unavailable(err)
		return
	}
	if !authorized() {
		return
	}
	if err = tx.Commit(); err != nil {
		unavailable(err)
		return
	}
	json.NewEncoder(w).Encode(out)
}

func applyChange(c Catalog, cfg *Config, owner string, in change) error {
	invalid := errors.New("Unrecognized settings.")
	if in.Section == "dialing" {
		return cfg.changeDialing(c, in.Value)
	}
	if in.Section == "accounts" {
		var v accountChange
		if !wirejson.Decode(in.Value, &v) || v.Permissions == nil || !editablePermissions(v.Permissions) {
			return errors.New("Supply a list of supported account permissions without duplicates.")
		}
		if v.UserID == "" || v.UserID == owner || !slices.ContainsFunc(c.Users, func(u User) bool {
			return u.ID == v.UserID && u.Role == "admin"
		}) {
			return errors.New("Choose an active tenant admin other than the settings owner.")
		}
		cfg.Accounts = cfg.accountGrants(c, owner)
		if len(v.Permissions) == 0 {
			delete(cfg.Accounts, v.UserID)
		} else {
			cfg.Accounts[v.UserID] = v.Permissions
		}
		return nil
	}
	if in.Section == "groups" {
		var v struct {
			Groups []PermissionGroup `json:"Groups"`
		}
		if !wirejson.Decode(in.Value, &v) {
			return invalid
		}
		if err := validateGroups(c, cfg.People.Groups, v.Groups); err != nil {
			return err
		}
		cfg.Accounts = cfg.accountGrants(c, owner)
		cfg.People.Groups = v.Groups
		cfg.pruneDialing(c)
		return nil
	}
	if in.Section == "routing" {
		var v Routing
		if !wirejson.Decode(in.Value, &v) {
			return invalid
		}
		cfg.Routing = v
		return validateRouting(c, *cfg)
	}
	var p People
	if !wirejson.Decode(in.Value, &p) {
		return invalid
	}
	merged, e := mergePeople(cfg.People, p, in.Section)
	if e != nil {
		return e
	}
	if err := validatePeople(c, merged); err != nil {
		return err
	}
	cfg.People = merged
	return nil
}

func main() {
	db, err := sql.Open("pgx", os.Getenv("SETUP_DB"))
	if err != nil {
		log.Fatal("Invalid setup database")
	}
	db.SetMaxOpenConns(8)
	srv := http.Server{Handler: service{db}, Addr: ":8443", ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 45 * time.Second}
	if err := servicehealth.Serve("tenantadmin", func(ctx context.Context) bool {
		return db.PingContext(ctx) == nil
	}, &srv, func() error {
		return srv.ListenAndServeTLS("/tls/tls.crt", "/tls/tls.key")
	}); err != nil {
		log.Fatal(err)
	}
}
