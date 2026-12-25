package main

import (
	"errors"
	"net/http"
	"projectpoutinev2/internal/directory"
	"projectpoutinev2/internal/identity"
)

// INV-3. Verify the same directory grant and forced tenant scope on every
// private connection. Extra access outside the two identity lookups fails
// readiness rather than silently widening the directory's authority.
const directoryCheck = `
 has_schema_privilege('v2_directory','USAGE') AND NOT has_schema_privilege('v2_directory','CREATE')
 AND has_column_privilege('v2_identity.tenants','active','SELECT')
 AND has_column_privilege('v2_identity.tenants','id','SELECT')
 AND NOT EXISTS (SELECT FROM unnest(ARRAY['tenant_id','id','role','active']) field
   WHERE NOT has_column_privilege('v2_identity.users',field,'SELECT'))
 AND (SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
  JOIN pg_policy p ON p.polrelid=c.oid AND p.polname='scoped' AND p.polcmd='*'
  WHERE n.nspname='v2_directory' AND c.relname IN ('access','books','contacts','data_rows')
    AND c.relforcerowsecurity AND row_security_active(c.oid)
    AND p.polpermissive AND 'v2_directory'::regrole=ANY(p.polroles)
    AND has_table_privilege(c.oid,'SELECT') AND has_table_privilege(c.oid,'INSERT')
    AND has_table_privilege(c.oid,'DELETE') AND (c.relname='books' OR has_table_privilege(c.oid,'UPDATE')))=4
 AND EXISTS (SELECT FROM pg_policy WHERE polrelid='v2_identity.users'::regclass
    AND polname='directory_users' AND polcmd='r' AND polpermissive
    AND 'v2_directory'::regrole=ANY(polroles) AND row_security_active(polrelid))
 AND NOT EXISTS (SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
    WHERE left(n.nspname,3)='v2_' AND c.relkind IN ('r','p','v','m','f')
    AND (has_table_privilege(c.oid,'TRUNCATE,TRIGGER')
      OR (n.nspname<>'v2_directory' AND (has_table_privilege(c.oid,'DELETE')
        OR has_any_column_privilege(c.oid,'INSERT,UPDATE,REFERENCES')
        OR EXISTS (SELECT FROM pg_attribute a WHERE a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
          AND has_column_privilege(c.oid,a.attnum,'SELECT')
          AND NOT (c.oid='v2_identity.users'::regclass AND a.attname IN ('tenant_id','id','role','active')
             OR c.oid='v2_identity.tenants'::regclass AND a.attname IN ('id','active')))))))`

func (app *application) directoryRoutes(bind coreBinder) {
	for path, kind := range map[string]string{"rows": "table", "contacts": "directory"} {
		bind("directory", "POST /api/directory/"+path, "", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
			w.Header().Set("Cache-Control", "private, no-store")
			var q directory.Request
			if !decode(w, r, &q) {
				return
			}
			current, err := app.identity.Session(r.Context(), tokenFrom(r))
			if err != nil {
				writeError(w, err)
				return
			}
			if current.TenantID != s.TenantID || current.UserID != s.UserID || current.Role != s.Role {
				writeError(w, identity.ErrSession)
				return
			}
			out, e := app.directory.Apply(r.Context(), current, kind, q)
			switch {
			case e == nil:
				write(w, 200, out)
			case errors.Is(e, directory.Invalid):
				write(w, 422, map[string]string{"error": "Check the directory fields."})
			case errors.Is(e, directory.Conflict):
				write(w, 409, map[string]string{"error": "Check duplicates and references."})
			case errors.Is(e, directory.Missing):
				write(w, 404, map[string]string{"error": "Unavailable or changed. Refresh the directory."})
			default:
				write(w, 503, map[string]string{"error": "Directory unavailable."})
			}
		})
	}
}
