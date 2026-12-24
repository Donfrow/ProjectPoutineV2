package main

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	scanRole   = "v2_callback_deferral_scan_runtime_qa"
	resumeRole = "v2_callback_deferral_mutate_runtime_qa"

	installedHost       = "postgres.projectpoutine-v2.svc.cluster.local"
	installedDatabase   = "poutine_v2"
	installedScanRole   = "v2_callback_deferral_scan_runtime"
	installedResumeRole = "v2_callback_deferral_mutate_runtime"
)

var workerScratchDatabase = regexp.MustCompile(`^ppv2_offer_qa_[a-z0-9_]+$`)
var workerPassword = regexp.MustCompile(`^[a-f0-9]{64}$`)

var errWorkerConfig = errors.New("callback deferral worker requires separate exact-purpose disposable database inputs")

func workerConfigs(scan, resume string, installed bool) (*pgx.ConnConfig, *pgx.ConnConfig, error) {
	host, port := "127.0.0.1", uint16(5439)
	scanner, mutator := scanRole, resumeRole
	validDatabase := workerScratchDatabase.MatchString
	if installed {
		host, port = installedHost, 5432
		scanner, mutator = installedScanRole, installedResumeRole
		validDatabase = func(value string) bool { return value == installedDatabase }
	}
	scanConfig, scanErr := workerConfig(scan, scanner, host, port, validDatabase)
	resumeConfig, resumeErr := workerConfig(resume, mutator, host, port, validDatabase)
	if scanErr != nil || resumeErr != nil || scanConfig.Database != resumeConfig.Database || scanConfig.Password == resumeConfig.Password {
		return nil, nil, errWorkerConfig
	}
	return scanConfig, resumeConfig, nil
}

func workerConfig(raw, role, host string, port uint16, validDatabase func(string) bool) (*pgx.ConnConfig, error) {
	address, err := url.Parse(raw)
	if err != nil || address.User == nil || address.Hostname() != host || address.Port() != strconv.Itoa(int(port)) || address.Scheme != "postgres" ||
		address.RawQuery != "sslmode=disable" || address.Fragment != "" || address.RawPath != "" || address.String() != raw {
		return nil, errWorkerConfig
	}
	password, present := address.User.Password()
	database := strings.TrimPrefix(address.Path, "/")
	if address.User.Username() != role || !present || !workerPassword.MatchString(password) || password == strings.Repeat("0", 64) ||
		!validDatabase(database) || len(database) > 63 {
		return nil, errWorkerConfig
	}
	config, err := pgx.ParseConfig(raw)
	if err != nil || config.Host != host || config.Port != port || config.User != role || config.Password != password ||
		config.Database != database || config.TLSConfig != nil || len(config.Fallbacks) != 0 || len(config.RuntimeParams) != 0 {
		return nil, errWorkerConfig
	}
	config.ConnectTimeout = time.Second
	return config, nil
}
