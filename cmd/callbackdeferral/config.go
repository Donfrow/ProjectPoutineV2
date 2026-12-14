package main

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	scanRole   = "v2_callback_deferral_scan_runtime_qa"
	resumeRole = "v2_callback_deferral_mutate_runtime_qa"
)

var workerScratchDatabase = regexp.MustCompile(`^ppv2_offer_qa_[a-z0-9_]+$`)
var workerPassword = regexp.MustCompile(`^[a-f0-9]{64}$`)

var errWorkerConfig = errors.New("callback deferral worker requires separate exact-purpose disposable database inputs")

func workerConfigs(scan, resume string) (*pgx.ConnConfig, *pgx.ConnConfig, error) {
	scanConfig, scanErr := workerConfig(scan, scanRole)
	resumeConfig, resumeErr := workerConfig(resume, resumeRole)
	if scanErr != nil || resumeErr != nil || scanConfig.Database != resumeConfig.Database || scanConfig.Password == resumeConfig.Password {
		return nil, nil, errWorkerConfig
	}
	return scanConfig, resumeConfig, nil
}

func workerConfig(raw, role string) (*pgx.ConnConfig, error) {
	address, err := url.Parse(raw)
	if err != nil || address.User == nil || address.Host != "127.0.0.1:5439" || address.Scheme != "postgres" ||
		address.RawQuery != "sslmode=disable" || address.Fragment != "" || address.RawPath != "" || address.String() != raw {
		return nil, errWorkerConfig
	}
	password, present := address.User.Password()
	database := strings.TrimPrefix(address.Path, "/")
	if address.User.Username() != role || !present || !workerPassword.MatchString(password) || password == strings.Repeat("0", 64) ||
		!workerScratchDatabase.MatchString(database) || len(database) > 63 {
		return nil, errWorkerConfig
	}
	config, err := pgx.ParseConfig(raw)
	if err != nil || config.Host != "127.0.0.1" || config.Port != 5439 || config.User != role || config.Password != password ||
		config.Database != database || config.TLSConfig != nil || len(config.Fallbacks) != 0 || len(config.RuntimeParams) != 0 {
		return nil, errWorkerConfig
	}
	config.ConnectTimeout = time.Second
	return config, nil
}
