package main

import (
	"crypto/sha256"
	"errors"
	"net/http"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
)

// INV-3. Campaign access must fail closed if the restricted identity
// resolver, version ledger, tenant policies or receipt privileges drift.
const campaignCheck = `has_function_privilege('v2_identity.campaign_access(uuid,bytea)','EXECUTE')
 AND EXISTS (SELECT FROM pg_proc p WHERE p.oid='v2_identity.campaign_access(uuid,bytea)'::regprocedure
  AND p.proowner='v2_schema_owner'::regrole AND p.prosecdef)
 AND (SELECT count(*)=5 FROM (VALUES ('v2_identity.campaign_limits'),('v2_identity.campaign_tag_grants'),
 ('v2_routing.campaigns'),('v2_routing.campaign_versions'),('v2_routing.campaign_receipts')) q(rel)
 JOIN pg_class c ON c.oid=q.rel::regclass JOIN pg_policy p ON p.polrelid=c.oid
 WHERE c.relowner='v2_schema_owner'::regrole AND c.relrowsecurity AND c.relforcerowsecurity
 AND p.polname='tenant_scope' AND p.polpermissive AND p.polcmd='*' AND 0=ANY(p.polroles))
 AND NOT has_any_column_privilege('v2_identity.campaign_limits','SELECT,INSERT,UPDATE')
 AND NOT has_any_column_privilege('v2_identity.campaign_tag_grants','SELECT,INSERT,UPDATE')
 AND has_table_privilege('v2_routing.campaigns','SELECT')
 AND has_table_privilege('v2_routing.campaigns','INSERT')
 AND has_table_privilege('v2_routing.campaigns','DELETE')
 AND NOT EXISTS (SELECT FROM unnest(ARRAY['name','tag','queue_id','revision']) f
   WHERE NOT has_column_privilege('v2_routing.campaigns',f,'UPDATE'))
 AND NOT EXISTS (SELECT FROM unnest(ARRAY['v2_routing.campaign_versions','v2_routing.campaign_receipts']) tab
   WHERE NOT has_table_privilege(tab,'SELECT') OR NOT has_table_privilege(tab,'INSERT')
    OR has_any_column_privilege(tab,'UPDATE') OR has_table_privilege(tab,'DELETE,TRUNCATE'))
 AND NOT has_function_privilege('v2_routing.purge_campaigns(uuid)','EXECUTE')`

func campaignResult(w http.ResponseWriter, result any, err error) {
	switch {
	case err == nil:
		write(w, http.StatusOK, result)
	case errors.Is(err, routing.ErrCampaignAccess):
		writeError(w, errAccess)
	case errors.Is(err, routing.ErrCampaignInput):
		writeError(w, errInput)
	case errors.Is(err, routing.ErrCampaignLimit):
		write(w, http.StatusConflict, map[string]string{"error": "The tenant campaign limit has been reached."})
	case errors.Is(err, routing.ErrConflict):
		write(w, http.StatusConflict, map[string]string{"error": "Check the name and external ID, then refresh the campaign version before retrying."})
	default:
		writeError(w, err)
	}
}

func (app *application) campaignRoutes(bind coreBinder) {
	actor := func(r *http.Request, s identity.Session) routing.CampaignActor {
		return routing.CampaignActor{Tenant: s.TenantID, User: s.UserID, Session: sha256.Sum256([]byte(tokenFrom(r)))}
	}
	bind("task-initiator", "GET /api/admin/campaigns", "admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		list, err := app.router.Campaigns(r.Context(), actor(r, s))
		campaignResult(w, list, err)
	})
	bind("task-initiator", "POST /api/admin/campaigns/save", "admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var input routing.Campaign
		if !decode(w, r, &input) {
			return
		}
		result, err := app.router.ChangeCampaign(r.Context(), actor(r, s), input, false)
		campaignResult(w, result, err)
	})
	bind("task-initiator", "POST /api/admin/campaigns/remove", "admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var input struct {
			ID       string `json:"id"`
			Revision int64  `json:"revision"`
		}
		if !decode(w, r, &input) {
			return
		}
		result, err := app.router.ChangeCampaign(r.Context(), actor(r, s), routing.Campaign{ID: input.ID, Revision: input.Revision}, true)
		campaignResult(w, result, err)
	})
	bind("task-initiator", "POST /api/admin/campaigns/intake", "admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var input routing.CampaignSubmission
		if !decode(w, r, &input) {
			return
		}
		result, err := app.router.SubmitCampaign(r.Context(), actor(r, s), input)
		campaignResult(w, result, err)
	})
}
