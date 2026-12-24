package main

import (
	"context"
	"errors"
	"os"
)

const callbackPhysicalOwnerProfileEnv = "V2_CALLBACK_PHYSICAL_OWNER_PROFILE"

func callbackPhysicalOwnerConfigured() bool {
	return os.Getenv(callbackPhysicalOwnerProfileEnv) != ""
}

func (app *application) configureCallbackPhysicalOwner(ctx context.Context) error {
	if !callbackPhysicalOwnerConfigured() {
		return nil
	}
	link, end, terminal, delivery := app.callbackBrowserLink, app.callbackPhysicalEndTransport,
		app.callbackPhysicalTerminalTransport, app.callbackPhysicalDeliveryTransport
	if os.Getenv(callbackPhysicalOwnerProfileEnv) != "installed-local" || app.system || app.routingDB == nil ||
		link == nil || !link.physicalPickup || !link.connectedMedia || link.activation == nil ||
		end == nil || end.role != callbackPhysicalEndLocalRole || terminal == nil || delivery == nil ||
		!validCallbackPhysicalEndScope(delivery.scope) || link.tenant != delivery.scope.tenant ||
		end.scope != delivery.scope || terminal.scope != delivery.scope {
		return errors.New("physical callback owner requires matching installed media, End and terminal profiles")
	}
	tx, err := beginCallbackStationServiceTransaction(ctx, app.routingDB, "v2_routing")
	if err != nil {
		return errors.New("physical callback owner routing role is unavailable")
	}
	defer tx.Rollback()
	var ready bool
	err = tx.QueryRowContext(ctx, `SELECT count(*) = 3 FROM (VALUES
		('v2_voice.installed_dispatch_callback_physical_end(uuid,uuid,uuid,uuid,uuid,bigint,uuid,bytea)', 'v2_callback_physical_end_definer'),
		('v2_voice.installed_read_callback_physical_wrap_up(uuid,uuid,uuid,bytea)', 'v2_callback_physical_completion_definer'),
		('v2_voice.installed_complete_callback_physical_wrap_up(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid,text)', 'v2_callback_physical_completion_definer')
		) AS expected(signature,definer)
		JOIN pg_catalog.pg_proc p ON p.oid=pg_catalog.to_regprocedure(expected.signature)
		WHERE p.prosecdef AND p.proowner=pg_catalog.to_regrole(expected.definer)
		AND p.proconfig @> ARRAY['search_path=pg_catalog, pg_temp', 'lock_timeout=250ms', 'app.current_tenant=']
		AND cardinality(p.proconfig)=3 AND pg_catalog.has_function_privilege(current_user,p.oid,'EXECUTE')
		AND NOT EXISTS (SELECT FROM pg_catalog.aclexplode(p.proacl) acl
			WHERE acl.grantee<>p.proowner AND (acl.grantee<>pg_catalog.to_regrole('v2_routing') OR acl.is_grantable))`).Scan(&ready)
	if err != nil || !ready {
		return errors.New("physical callback owner SQL release is unavailable")
	}
	scope := delivery.scope
	app.callbackPhysicalOwner = &scope
	app.callbackPhysicalConnectedEndEnabled = true
	app.callbackPhysicalCompletionEnabled = true
	return nil
}

func (app *application) privateCallbackFor(tenant string) bool {
	link := app.callbackBrowserLink
	return link != nil && link.privateClaim != ([32]byte{}) && tenant != "" && link.tenant == tenant
}

func (app *application) callbackPhysicalCompletionAvailable(tenant string) bool {
	if link := app.callbackBrowserLink; link != nil && link.privateClaim != ([32]byte{}) && !app.privateCallbackFor(tenant) {
		return false
	}
	return !app.system && app.callbackPhysicalCompletionEnabled && app.routingDB != nil &&
		(app.callbackPhysicalOwner == nil || app.callbackPhysicalOwner.tenant == tenant)
}
