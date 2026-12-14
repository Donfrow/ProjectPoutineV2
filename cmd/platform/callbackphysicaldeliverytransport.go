package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/voicewire"
)

const (
	deliveryProfileEnv = "V2_CALLBACK_PHYSICAL_DELIVERY_PROFILE"
	deliveryCAEnv      = "V2_CALLBACK_PHYSICAL_DELIVERY_CA"
	deliveryTenantEnv  = "V2_CALLBACK_PHYSICAL_DELIVERY_TENANT"
	deliveryRuntimeEnv = "V2_CALLBACK_PHYSICAL_DELIVERY_RUNTIME"
)

var deliveryLocalDSN = regexp.MustCompile("^postgres://(v2_callback_[a-z_]+_local):[a-f0-9]{64}@postgres\\.projectpoutine-v2\\.svc\\.cluster\\.local:5432/poutine_v2\\?sslmode=disable$")

var callbackPhysicalDeliveryLanes = [...]struct {
	actor, role, purpose, path string
}{
	{"BRIDGE", "v2_callback_physical_bridge_grant_runtime_local", voicewire.CallbackPhysicalBridgeGrantName, voicewire.CallbackPhysicalBridgeGrantPath},
	{"NATIVE", "v2_callback_pickup_native_witness_local", voicewire.CallbackPhysicalPickupNativeName, voicewire.CallbackPhysicalPickupEvidencePath},
	{"STATION", "v2_callback_pickup_station_media_local", voicewire.CallbackPhysicalPickupStationName, voicewire.CallbackPhysicalPickupEvidencePath},
	{"RECIPIENT", "v2_callback_pickup_recipient_media_local", voicewire.CallbackPhysicalPickupRecipientName, voicewire.CallbackPhysicalPickupEvidencePath},
	{"PROJECT", "v2_callback_pickup_physical_runtime_local", voicewire.CallbackPhysicalPickupProjectName, voicewire.CallbackPhysicalPickupProjectPath},
}

type callbackPhysicalDeliveryTransport struct {
	clientCA *x509.Certificate
	scope    callbackPhysicalEndScope
	pins     [len(callbackPhysicalDeliveryLanes)][sha256.Size]byte
	dbs      [len(callbackPhysicalDeliveryLanes)]*sql.DB
}

func deliveryActorEnv(actor, suffix string) string {
	return "V2_CALLBACK_PHYSICAL_DELIVERY_" + actor + "_" + suffix
}

func callbackPhysicalDeliveryTransportConfigured() bool {
	for _, name := range []string{deliveryProfileEnv, deliveryCAEnv, deliveryTenantEnv, deliveryRuntimeEnv} {
		if os.Getenv(name) != "" {
			return true
		}
	}
	for _, lane := range callbackPhysicalDeliveryLanes {
		if os.Getenv(deliveryActorEnv(lane.actor, "DB")) != "" || os.Getenv(deliveryActorEnv(lane.actor, "LEAF_SHA256")) != "" {
			return true
		}
	}
	return false
}

func configuredCallbackPhysicalDeliveryTransport(ctx context.Context, voiceEnabled bool) (*callbackPhysicalDeliveryTransport, error) {
	if !callbackPhysicalDeliveryTransportConfigured() {
		return nil, nil
	}
	transport := &callbackPhysicalDeliveryTransport{
		scope: callbackPhysicalEndScope{tenant: os.Getenv(deliveryTenantEnv), runtime: os.Getenv(deliveryRuntimeEnv)},
	}
	caPath := os.Getenv(deliveryCAEnv)
	if !voiceEnabled || os.Getenv(deliveryProfileEnv) != "installed-local" || !filepath.IsAbs(caPath) ||
		!validCallbackPhysicalEndScope(transport.scope) {
		return nil, errors.New("physical callback delivery requires its complete local profile")
	}
	seenPins := make(map[[sha256.Size]byte]bool, len(transport.pins))
	seenPasswords := make(map[string]bool, len(transport.dbs))
	var configs [len(callbackPhysicalDeliveryLanes)]*pgx.ConnConfig
	for index, lane := range callbackPhysicalDeliveryLanes {
		pin, valid := callbackTerminalPin(os.Getenv(deliveryActorEnv(lane.actor, "LEAF_SHA256")))
		if !valid || seenPins[pin] {
			return nil, errors.New("physical callback delivery requires a distinct pinned leaf for each purpose")
		}
		seenPins[pin] = true
		transport.pins[index] = pin
		dsn := os.Getenv(deliveryActorEnv(lane.actor, "DB"))
		if matched := deliveryLocalDSN.FindStringSubmatch(dsn); len(matched) == 0 || matched[1] != lane.role {
			return nil, errors.New("physical callback delivery database does not match its exact purpose role")
		}
		config, err := pgx.ParseConfig(dsn)
		if err != nil || config.User != lane.role || config.Database != "poutine_v2" || seenPasswords[config.Password] {
			return nil, errors.New("physical callback delivery requires a distinct database credential for each purpose")
		}
		seenPasswords[config.Password] = true
		configs[index] = config
	}
	pem, err := os.ReadFile(caPath)
	if err != nil {
		return nil, errors.New("physical callback delivery client CA is unavailable")
	}
	transport.clientCA, err = parseCallbackPhysicalEndClientCA(pem, time.Now())
	if err != nil {
		return nil, errors.New("physical callback delivery client CA is invalid")
	}
	for index, lane := range callbackPhysicalDeliveryLanes {
		db := stdlib.OpenDB(*configs[index])
		db.SetMaxOpenConns(2)
		db.SetMaxIdleConns(1)
		db.SetConnMaxLifetime(15 * time.Minute)
		if !callbackPhysicalDeliveryRoleReady(ctx, db, lane.role) {
			_ = db.Close()
			for _, opened := range transport.dbs[:index] {
				_ = opened.Close()
			}
			return nil, errors.New("physical callback delivery database did not verify its release and purpose")
		}
		transport.dbs[index] = db
	}
	return transport, nil
}

func callbackPhysicalDeliveryRoleReady(ctx context.Context, db *sql.DB, role string) bool {
	tx, err := beginCallbackStationServiceTransaction(ctx, db, role)
	if err != nil {
		return false
	}
	defer tx.Rollback()
	var ready bool
	err = tx.QueryRowContext(ctx, "SELECT v2_voice.callback_local_physical_delivery_receiver_ready()").Scan(&ready)
	return err == nil && ready
}

func (transport *callbackPhysicalDeliveryTransport) addClientCA(roots *x509.CertPool, legacyPEM []byte, dedicated ...*x509.Certificate) error {
	if callbackClientCAUsesLegacyKey(transport.clientCA, legacyPEM) {
		return errors.New("physical callback delivery client CA overlaps the legacy voice trust roots")
	}
	for _, root := range dedicated {
		if bytes.Equal(transport.clientCA.RawSubjectPublicKeyInfo, root.RawSubjectPublicKeyInfo) {
			return errors.New("physical callback delivery client CA overlaps another dedicated voice trust root")
		}
	}
	roots.AddCert(transport.clientCA)
	return nil
}

func (transport *callbackPhysicalDeliveryTransport) clientLane(state *tls.ConnectionState) (index int, belongs bool) {
	dedicated, other := callbackPrivateClientChains(state, transport.clientCA)
	for index, lane := range callbackPhysicalDeliveryLanes {
		leaf := callbackStationVerifiedLeaf(state, lane.purpose)
		if leaf == nil {
			continue
		}
		if dedicated && !other && !leaf.IsCA && len(leaf.ExtKeyUsage) == 1 &&
			leaf.ExtKeyUsage[0] == x509.ExtKeyUsageClientAuth && len(leaf.UnknownExtKeyUsage) == 0 &&
			sha256.Sum256(leaf.Raw) == transport.pins[index] {
			return index, true
		}
		return -1, true
	}
	return -1, dedicated
}

func (transport *callbackPhysicalDeliveryTransport) privateHandler(next http.Handler) http.Handler {
	bridge := scopedCallbackPhysicalBridgeGrantHandler(transport.dbs[0], callbackPhysicalDeliveryLanes[0].role, transport.scope)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.EscapedPath()
		index, belongs := transport.clientLane(r.TLS)
		if index >= 0 && callbackPhysicalDeliveryLanes[index].path == path {
			if index == 0 {
				bridge.ServeHTTP(w, r)
				return
			}
			lane := callbackPhysicalDeliveryLanes[index]
			w.Header().Set("Cache-Control", "no-store")
			serveCallbackPhysicalPickup(w, r, transport.dbs[index], lane.role, lane.purpose, transport.scope, transport.pins[index])
			return
		}
		switch path {
		case voicewire.CallbackPhysicalBridgeGrantPath, voicewire.CallbackPhysicalPickupEvidencePath, voicewire.CallbackPhysicalPickupProjectPath:
			belongs = true
		}
		if belongs {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
