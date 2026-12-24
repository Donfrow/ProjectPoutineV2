package main

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"regexp"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/routing"
)

const (
	callbackBrowserBindingProfileEnv = "V2_CALLBACK_BROWSER_BINDING_PROFILE"
	callbackBrowserBindingDBEnv      = "V2_CALLBACK_BROWSER_BINDING_DB"
)

var callbackBrowserBindingDSN = regexp.MustCompile(
	`^postgres://v2_callback_browser_link_control:[a-f0-9]{64}@postgres\.projectpoutine-v2\.svc\.cluster\.local:5432/poutine_v2\?sslmode=disable$`)

type callbackBrowserBinding struct {
	link       *callbackBrowserLinkService
	store      *routing.Store
	station    *callbackStationService
	recipient  *callbackRecipientActivation
	generation string
	mu         sync.Mutex
	bound      callbackBrowserBoundReceipt
}

type callbackBrowserBoundReceipt struct {
	tenant, agent, attempt, interaction, request string
	revision, epoch                              int64
	deadline                                     time.Time
	session, digest                              [32]byte
}

func (binding *callbackBrowserBinding) proof(tenant, agent string, session [32]byte, receipt routing.CallbackBrowserIntent) callbackBrowserBoundReceipt {
	return callbackBrowserBoundReceipt{tenant: tenant, agent: agent, session: session, attempt: receipt.AttemptID,
		interaction: receipt.InteractionID, request: receipt.RequestID, revision: receipt.Revision,
		deadline: receipt.Deadline.UTC(), epoch: binding.link.epoch}
}

func (binding *callbackBrowserBinding) hasProof(tenant, agent string, session [32]byte, receipt routing.CallbackBrowserIntent) bool {
	binding.mu.Lock()
	defer binding.mu.Unlock()
	expected := binding.proof(tenant, agent, session, receipt)
	expected.digest = binding.bound.digest
	return binding.matchesProof(expected) && (binding.link.activation == nil || binding.link.hasBoundSlot(expected))
}

func (binding *callbackBrowserBinding) matchesProof(expected callbackBrowserBoundReceipt) bool {
	return binding.bound == expected && binding.bound.digest != ([32]byte{}) && time.Now().Before(expected.deadline)
}

// start serializes the owner intent and control bind. A committed intent is
// never treated as a confirmed bind if PostgreSQL did not acknowledge the link.
func (binding *callbackBrowserBinding) start(ctx context.Context, tenant, agent string, session [32]byte,
	request routing.CallbackBrowserRequest, digest [32]byte, sdp string) (routing.CallbackBrowserIntent, error) {
	binding.mu.Lock()
	defer binding.mu.Unlock()
	receipt, err := binding.store.StartCallbackBrowser(ctx, tenant, agent, request, digest, session)
	if err != nil {
		return routing.CallbackBrowserIntent{}, err
	}
	if receipt.Fresh && binding.link.epoch == 0 {
		if !time.Now().Before(receipt.Deadline) || binding.generation == "" {
			return routing.CallbackBrowserIntent{}, errCallbackBindUnconfirmed
		}
		claimCtx, cancel := context.WithDeadline(ctx, receipt.Deadline)
		var epoch int64
		if binding.link.privateClaim != ([32]byte{}) {
			err = binding.link.control.QueryRowContext(claimCtx, "SELECT v2_voice.private_station_epoch($1,$2,$3)", tenant, binding.link.activation.runtime, receipt.AttemptID).Scan(&epoch)
			if epoch <= 0 {
				err = errCallbackBindUnconfirmed
			}
		} else {
			epoch, err = claimCallbackBrowserBindingEpoch(claimCtx, binding.link.control, tenant, binding.generation)
		}
		cancel()
		if err != nil || !time.Now().Before(receipt.Deadline) {
			return routing.CallbackBrowserIntent{}, errCallbackBindUnconfirmed
		}
		// Publish the epoch before bind can publish a slot to a private reader.
		binding.link.epoch = epoch
	}
	expected := binding.proof(tenant, agent, session, receipt)
	expected.digest = digest
	if receipt.Fresh {
		ctx, cancel := context.WithDeadline(ctx, receipt.Deadline)
		defer cancel()
		if !binding.recordConfirmedBind(expected, func() (*callbackBrowserLinkSlot, error) {
			slot, err := binding.link.bind(ctx, tenant, agent, session, receipt, digest)
			if err == nil && slot != nil && binding.link.activation != nil {
				err = binding.link.publishCommitted(ctx, slot, sdp)
			}
			return slot, err
		}) {
			return routing.CallbackBrowserIntent{}, errCallbackBindUnconfirmed
		}
	}
	if !binding.matchesProof(expected) || (binding.link.activation != nil && !binding.link.hasBoundSlot(expected)) {
		return routing.CallbackBrowserIntent{}, errCallbackBindUnconfirmed
	}
	return receipt, nil
}

var errCallbackBindUnconfirmed = errors.New("callback Browser binding was not confirmed")

func (binding *callbackBrowserBinding) recordConfirmedBind(expected callbackBrowserBoundReceipt,
	commit func() (*callbackBrowserLinkSlot, error)) bool {
	slot, err := commit()
	if err != nil || slot == nil {
		return false
	}
	binding.bound = expected
	return true
}

func callbackBrowserBindingConfigured() bool {
	return os.Getenv(privateStationEnv) != "" || os.Getenv(callbackBrowserBindingProfileEnv) != "" || os.Getenv(callbackBrowserBindingDBEnv) != "" ||
		callbackBrowserActivationConfigured() || callbackStationActivationConfigured() || callbackRecipientActivationConfigured()
}

func callbackBrowserBindingExclusive() bool {
	return !callbackStationServiceConfigured() && os.Getenv(callbackBrowserLinkEnabledEnv) == "" &&
		os.Getenv(callbackBrowserActiveEnabledEnv) == "" && os.Getenv(callbackBrowserLinkControlDSNEnv) == "" &&
		os.Getenv(callbackBrowserLinkRuntimeDSNEnv) == "" && os.Getenv(callbackBrowserLinkTenantEnv) == ""
}

func configuredCallbackBrowserBinding(ctx context.Context, app *application) (*callbackBrowserBinding, error) {
	if !callbackBrowserBindingConfigured() {
		return nil, nil
	}
	if os.Getenv(privateStationEnv) != "" {
		return privateStationBinding(ctx, app)
	}
	enrollment, dsn := app.callbackStationEnrollment, os.Getenv(callbackBrowserBindingDBEnv)
	if os.Getenv(callbackBrowserBindingProfileEnv) != "installed-local" || !app.callbackBrowserPendingAvailable() ||
		enrollment == nil || !enrollment.allowPromotion || !callbackBrowserBindingExclusive() || !callbackBrowserBindingDSN.MatchString(dsn) {
		return nil, errors.New("callback Browser binding requires the exclusive local enrollment profile")
	}
	var routingReady bool
	err := app.routingDB.QueryRowContext(ctx, `SELECT session_user='v2_routing' AND current_user='v2_routing'
		AND current_database()='poutine_v2'
		AND has_function_privilege(current_user,'v2_voice.pilot_callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)','EXECUTE')
		AND NOT has_function_privilege(current_user,'v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea)','EXECUTE')`).
		Scan(&routingReady)
	if err != nil || !routingReady {
		return nil, errors.New("callback Browser binding owner API is unavailable")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.User != callbackBrowserLinkControlRole || config.Database != "poutine_v2" {
		return nil, errors.New("callback Browser binding database profile is invalid")
	}
	control := stdlib.OpenDB(*config)
	control.SetMaxOpenConns(2)
	control.SetMaxIdleConns(1)
	control.SetConnMaxLifetime(15 * time.Minute)
	activation, runtime, err := configuredCallbackBrowserActivation(ctx, control, config)
	if err != nil {
		_ = control.Close()
		return nil, err
	}
	link := &callbackBrowserLinkService{control: control, runtime: runtime, tenant: enrollment.tenant,
		activation: activation, active: activation != nil}
	station, err := configuredCallbackStationActivation(ctx, link)
	if err != nil {
		_ = link.Close()
		return nil, err
	}
	closeStation := func() {
		if station != nil {
			_ = station.claimDB.Close()
			_ = station.evidenceDB.Close()
		}
	}

	recipient, err := configuredCallbackRecipientActivation(ctx, link, station)
	if err != nil {
		closeStation()
		_ = link.Close()
		return nil, err
	}
	if recipient != nil {
		if _, err := app.voiceClientRoots(recipient); err != nil {
			recipient.close()
			closeStation()
			_ = link.Close()
			return nil, err
		}
	}
	if err := verifyCallbackBrowserBindingControl(ctx, control); err != nil {
		closeStation()
		if recipient != nil {
			recipient.close()
		}
		_ = link.Close()
		return nil, err
	}
	store := app.router.WithPromotedCallbackBrowserIntents()

	return &callbackBrowserBinding{link: link, station: station, recipient: recipient, generation: enrollment.generation,
		store: store}, nil
}

func (app *application) stopCallbackBrowserLink(session [32]byte, attempt string) {
	link := app.callbackBrowserLink
	if link == nil {
		return
	}
	if binding := app.callbackBrowserBinding; binding != nil && link == binding.link {
		binding.mu.Lock()
		defer binding.mu.Unlock()
	}
	link.stop(session, attempt)
}

func verifyCallbackBrowserBindingControl(ctx context.Context, control *sql.DB) error {
	tx, err := beginCallbackStationServiceTransaction(ctx, control, callbackBrowserLinkControlRole)
	if err != nil {
		return errors.New("callback Browser binding database role did not authenticate")
	}
	defer tx.Rollback()
	var permitted bool
	err = tx.QueryRowContext(ctx, `SELECT current_database()='poutine_v2'
		AND has_function_privilege(current_user,'v2_voice.claim_callback_browser_binding_epoch(uuid,uuid)','EXECUTE')
		AND has_function_privilege(current_user,'v2_voice.bind_callback_browser_station_link(uuid,uuid,uuid,uuid,uuid,bigint,bytea,bigint)','EXECUTE')
		AND NOT has_function_privilege(current_user,'v2_voice.advance_callback_browser_link_epoch(uuid)','EXECUTE')
		AND NOT has_function_privilege(current_user,'v2_voice.callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea)','EXECUTE')`).
		Scan(&permitted)
	if err != nil || !permitted {
		return errors.New("callback Browser binding database has unexpected authority")
	}
	return nil
}

func claimCallbackBrowserBindingEpoch(ctx context.Context, control *sql.DB, tenant, generation string) (int64, error) {
	tx, err := beginCallbackStationServiceTransaction(ctx, control, callbackBrowserLinkControlRole)
	if err != nil {
		return 0, errors.New("callback Browser binding database role did not authenticate")
	}
	defer tx.Rollback()
	var epoch int64
	err = tx.QueryRowContext(ctx, `SELECT v2_voice.claim_callback_browser_binding_epoch($1,$2)`, tenant, generation).Scan(&epoch)
	if err != nil || epoch != 1 || tx.Commit() != nil {
		return 0, errors.New("callback Browser binding could not claim the fresh epoch")
	}
	return epoch, nil
}

func (app *application) callbackBrowserRouter(tenant string) *routing.Store {
	if app.callbackBrowserBinding == nil {
		return app.router
	}
	if app.callbackBrowserBinding.link.tenant == tenant {
		return app.callbackBrowserBinding.store
	}
	return nil
}
