package main

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"time"
)

const (
	callbackPhysicalCustodyWitnessEnabledEnv = "VOICE_CALLBACK_PHYSICAL_CUSTODY_WITNESS_ENABLED"
	callbackPhysicalCustodyWitnessDSNEnv     = "VOICE_CALLBACK_PHYSICAL_CUSTODY_WITNESS_DSN"
	callbackPhysicalCustodyWitnessRole       = "v2_callback_physical_custody_witness"
)

func callbackPhysicalCustodyWitnessConfigured() bool {
	return os.Getenv(callbackPhysicalCustodyWitnessEnabledEnv) != "" || os.Getenv(callbackPhysicalCustodyWitnessDSNEnv) != ""
}

func configuredCallbackPhysicalCustodyWitnessService(ctx context.Context, eligibility *callbackRecipientEligibilityService) (*callbackCustodyTransferService, error) {
	dsn := os.Getenv(callbackPhysicalCustodyWitnessDSNEnv)
	switch os.Getenv(callbackPhysicalCustodyWitnessEnabledEnv) {
	case "", "false":
		if dsn != "" {
			return nil, errors.New("disabled physical callback custody witness received database credentials")
		}
		return nil, nil
	case "true":
		if eligibility == nil || dsn == "" {
			return nil, errors.New("physical callback custody witness requires the private Park service and its own database login")
		}
	default:
		return nil, errors.New("invalid physical callback custody witness configuration")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, errors.New("invalid physical callback custody witness database configuration")
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(15 * time.Minute)
	service, err := newCallbackPhysicalCustodyWitnessService(ctx, db)
	if err != nil {
		_ = db.Close()
	}
	return service, err
}

func newCallbackPhysicalCustodyWitnessService(ctx context.Context, db *sql.DB) (*callbackCustodyTransferService, error) {
	if db == nil {
		return nil, errors.New("physical callback custody witness requires its own database pool")
	}
	if err := requireCallbackStationDatabaseAuthority(ctx, db, callbackPhysicalCustodyWitnessRole, callbackCustodyWitnessProc); err != nil {
		return nil, err
	}
	return &callbackCustodyTransferService{physicalWitness: db}, nil
}
