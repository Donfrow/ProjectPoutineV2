//go:build callbackstationqa

package main

import (
	"context"
	"database/sql"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

const (
	deliveryProjectionFixtureEnv       = "V2_CALLBACK_DELIVERY_PROJECTION_QA"
	deliveryProjectionFixtureSystemEnv = "V2_CALLBACK_DELIVERY_PROJECTION_SYSTEM_ID"
	deliveryProjectionFixtureOIDEnv    = "V2_CALLBACK_DELIVERY_PROJECTION_DATABASE_OID"
	deliveryProjectionInstalledSystem  = "7714077369538420775"
)

var deliveryProjectionFixturePassword = regexp.MustCompile(`^[a-f0-9]{64}$`)

func deliveryProjectionFixtureRequested() bool {
	return os.Getenv(deliveryProjectionFixtureEnv) != "" || os.Getenv(deliveryProjectionFixtureSystemEnv) != "" ||
		os.Getenv(deliveryProjectionFixtureOIDEnv) != ""
}

func validDeliveryProjectionFixtureTarget(config *pgx.ConnConfig, mode, system, oid string) bool {
	systemNumber, systemErr := strconv.ParseUint(system, 10, 64)
	oidNumber, oidErr := strconv.ParseUint(oid, 10, 32)
	return mode == "1" && config != nil && systemErr == nil && systemNumber != 0 &&
		strconv.FormatUint(systemNumber, 10) == system && system != deliveryProjectionInstalledSystem &&
		oidErr == nil && oidNumber != 0 && strconv.FormatUint(oidNumber, 10) == oid &&
		config.User == "station_qa" && config.Database == "poutine_v2" && config.Host == "127.0.0.1" &&
		config.Port == 5439 && config.TLSConfig == nil && len(config.Fallbacks) == 0 &&
		config.RuntimeParams["role"] == "" && deliveryProjectionFixturePassword.MatchString(config.Password)
}

func deliveryProjectionFixtureDB(t *testing.T, ctx context.Context) (*sql.DB, *pgx.ConnConfig) {
	t.Helper()
	if !deliveryProjectionFixtureRequested() {
		return stationServiceFixtureDB(t, ctx)
	}
	system := os.Getenv(deliveryProjectionFixtureSystemEnv)
	oid := os.Getenv(deliveryProjectionFixtureOIDEnv)
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	if err != nil || !validDeliveryProjectionFixtureTarget(config, os.Getenv(deliveryProjectionFixtureEnv), system, oid) {
		t.Fatal("physical delivery fixture requires the pinned private PostgreSQL clone")
	}
	db := stdlib.OpenDB(*config)
	t.Cleanup(func() { _ = db.Close() })
	var exact bool
	err = db.QueryRowContext(ctx, `SELECT current_database()='poutine_v2'
		AND session_user='station_qa' AND current_user='station_qa'
		AND (SELECT system_identifier::text FROM pg_catalog.pg_control_system())=$1
		AND (SELECT oid::text FROM pg_catalog.pg_database WHERE datname=current_database())=$2
		AND inet_server_addr()='127.0.0.1'::inet AND inet_server_port()=5439
		AND EXISTS (SELECT FROM v2_routing.callback_delivery_compatibility_install WHERE
			(version,wrapper_sha256,checks_sha256,guard_sha256)=(1,
			'4815d534e4388011f762ad39fd0224dfb13ec44656984c937d60b4dde5a5633d',
			'230bf02b74676d8b5a261861c711d67e8cfefac2c4b8bfc9cd49580a1c11acd6',
			'92a57d720a94e72ef1a14ef00ee5cbf3b1d90e2c86c7321a844e2758ccbcb261'))`, system, oid).Scan(&exact)
	if err != nil || !exact {
		t.Fatalf("physical delivery fixture could not verify its isolated identity and receipt: %v", err)
	}
	return db, config
}

func deliveryProjectionFixtureRole(config *pgx.ConnConfig, role string) string {
	if config.Database != "poutine_v2" {
		return role
	}
	switch role {
	case callbackPhysicalParkProofRole:
		return "v2_callback_physical_park_proof_runtime_local"
	case callbackPhysicalBridgeGrantRole:
		return "v2_callback_physical_bridge_grant_runtime_local"
	case callbackPhysicalPickupNativeRole:
		return "v2_callback_pickup_native_witness_local"
	case callbackPhysicalPickupStationRole:
		return "v2_callback_pickup_station_media_local"
	case callbackPhysicalPickupRecipientRole:
		return "v2_callback_pickup_recipient_media_local"
	case callbackPhysicalPickupProjectRole:
		return "v2_callback_pickup_physical_runtime_local"
	case callbackPhysicalConnectedBrokerRole:
		return "v2_callback_connected_broker_local"
	case callbackPhysicalEndWorkerRole:
		return callbackPhysicalEndLocalRole
	case callbackPhysicalTerminalReportRole:
		return localTerminalReport
	case callbackPhysicalTerminalWrapRole:
		return localTerminalWrap
	default:
		return role
	}
}

func deliveryProjectionFixtureLogin(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig, role string) *sql.DB {
	t.Helper()
	if config.Database != "poutine_v2" {
		return stationServiceFixtureLogin(t, ctx, owner, config, role)
	}
	switch role {
	case callbackBrowserLinkControlRole, callbackBrowserLinkRuntimeRole, callbackStationServiceExecutor,
		callbackStationServiceWitness, callbackParkCheckpointRole, callbackRecipientEligibilityRole,
		physicalCustodyWitnessQA, physicalTransferRoleQA, "v2_routing",
		"v2_callback_physical_park_proof_runtime_local", "v2_callback_physical_bridge_grant_runtime_local",
		"v2_callback_pickup_native_witness_local", "v2_callback_pickup_station_media_local",
		"v2_callback_pickup_recipient_media_local", "v2_callback_pickup_physical_runtime_local",
		"v2_callback_connected_broker_local", callbackPhysicalEndLocalRole, localTerminalReport, localTerminalWrap:
	default:
		t.Fatal("unknown physical delivery fixture role")
	}
	var canLogin, clean bool
	if err := owner.QueryRowContext(ctx, `SELECT rolcanlogin,
		rolpassword IS NULL AND NOT (rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)
		FROM pg_catalog.pg_authid WHERE rolname=$1`, role).Scan(&canLogin, &clean); err != nil ||
		!clean || (canLogin && role != "v2_routing") {
		t.Fatalf("unexpected disposable physical delivery role preimage: %s", role)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		state := " NOLOGIN PASSWORD NULL"
		if canLogin {
			state = " LOGIN PASSWORD NULL"
		}
		if _, err := owner.ExecContext(cleanup, "ALTER ROLE "+role+state); err != nil {
			t.Errorf("could not reseal disposable role %s: %v", role, err)
		}
	})
	if _, err := owner.ExecContext(ctx, "ALTER ROLE "+role+" LOGIN"); err != nil {
		t.Fatalf("could not open disposable role %s: %v", role, err)
	}
	return stationServiceFixtureLogin(t, ctx, owner, config, role)
}

func TestDeliveryProjectionFixtureTargetAndRoles(t *testing.T) {
	config, err := pgx.ParseConfig("postgres://station_qa:" + strings.Repeat("a", 64) +
		"@127.0.0.1:5439/poutine_v2?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	const independentSystem = "7714077369538420776"
	if !validDeliveryProjectionFixtureTarget(config, "1", independentSystem, "16384") {
		t.Fatal("the exact explicit fixture target was refused")
	}
	if validDeliveryProjectionFixtureTarget(config, "1", deliveryProjectionInstalledSystem, "16384") ||
		validDeliveryProjectionFixtureTarget(config, "", independentSystem, "16384") ||
		validDeliveryProjectionFixtureTarget(config, "1", independentSystem, "0") {
		t.Fatal("an installed, implicit or invalid PostgreSQL fixture target was accepted")
	}
	remote := config.Copy()
	remote.Host = "10.43.0.7"
	if validDeliveryProjectionFixtureTarget(remote, "1", independentSystem, "16384") {
		t.Fatal("an off-Pod database was accepted")
	}
	legacy := config.Copy()
	legacy.Database = "ppv2_offer_qa_fixture"
	for scratch, local := range map[string]string{
		callbackPhysicalParkProofRole:       "v2_callback_physical_park_proof_runtime_local",
		callbackPhysicalBridgeGrantRole:     "v2_callback_physical_bridge_grant_runtime_local",
		callbackPhysicalPickupNativeRole:    "v2_callback_pickup_native_witness_local",
		callbackPhysicalPickupProjectRole:   "v2_callback_pickup_physical_runtime_local",
		callbackPhysicalPickupStationRole:   "v2_callback_pickup_station_media_local",
		callbackPhysicalPickupRecipientRole: "v2_callback_pickup_recipient_media_local",
		callbackPhysicalConnectedBrokerRole: "v2_callback_connected_broker_local",
		callbackPhysicalEndWorkerRole:       callbackPhysicalEndLocalRole,
		callbackPhysicalTerminalReportRole:  localTerminalReport,
		callbackPhysicalTerminalWrapRole:    localTerminalWrap,
		callbackBrowserLinkControlRole:      callbackBrowserLinkControlRole,
	} {
		if deliveryProjectionFixtureRole(config, scratch) != local || deliveryProjectionFixtureRole(legacy, scratch) != scratch {
			t.Fatalf("fixture role selection changed for %s", scratch)
		}
	}
}
