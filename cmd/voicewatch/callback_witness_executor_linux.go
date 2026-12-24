package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

// The station executor receives no destination. It can arm only the claim
// acknowledged by the platform for this exact browser and native generation.
func runPrivateExecutor(ctx context.Context) error {
	if os.Geteuid() != 65532 {
		return errWitness
	}
	const dir = "/callback-private-executor/"
	read := func(name string) string {
		b, e := os.ReadFile(dir + name)
		if e != nil || len(b) > 16384 {
			return ""
		}
		return strings.TrimSuffix(string(b), "\n")
	}
	request := voicewire.PrivatePlanRequest{Tenant: read("tenant"), Runtime: read("runtime")}
	key, password := read("guard.key"), read("esl.password")
	if !voicewire.IsUUID(request.Tenant) || !voicewire.IsUUID(request.Runtime) || !eslValidPassword(password) || !eslValidPassword(key) || key == password || key == strings.Repeat("0", 64) || password == strings.Repeat("0", 64) {
		return errWitness
	}
	raw, _ := hex.DecodeString(key)
	id, e := tls.LoadX509KeyPair(dir+"tls.crt", dir+"tls.key")
	roots := x509.NewCertPool()
	if e != nil || !roots.AppendCertsFromPEM([]byte(read("ca.crt"))) {
		return errWitness
	}
	client, e := voicewire.PrivatePlanClient(id, roots, voicewire.CallbackStationExecutorDNS)
	if e != nil {
		return errWitness
	}
	defer client.CloseIdleConnections()
	creds := stationrelay.ExecutorCredentials{Identity: id, Roots: roots, ESLPassword: password, SigningKey: [32]byte(raw)}
	failures := 0
	tick := time.NewTicker(voicewire.PlanPollDelay(0))
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		p, found, e := pollPrivateExecutor(ctx, client, request)
		if errors.Is(e, voicewire.ErrPlanUnavailable) {
			failures = min(failures+1, 5)
			tick.Reset(voicewire.PlanPollDelay(failures))
			continue
		}
		if e != nil {
			return e
		}
		if failures > 0 {
			failures = 0
			tick.Reset(voicewire.PlanPollDelay(0))
		}
		if !found {
			continue
		}
		if executePrivateStation(ctx, p, creds) != nil {
			return errWitness
		}
	}
}
func pollPrivateExecutor(ctx context.Context, client *http.Client, scope voicewire.PrivatePlanRequest) (voicewire.PrivateStationPlan, bool, error) {
	var p voicewire.PrivateStationPlan
	body, _ := json.Marshal(scope)
	sub, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(sub, "POST", "https://"+voicewire.ServerName+voicewire.PrivateStationPlanPath, bytes.NewReader(body))
	if e != nil {
		return p, false, errWitness
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	res, e := client.Do(req)
	if e != nil {
		return p, false, voicewire.ErrPlanUnavailable
	}
	defer res.Body.Close()
	if voicewire.PlanUnavailable(res.StatusCode) {
		return p, false, voicewire.ErrPlanUnavailable
	}
	if res.StatusCode == 204 {
		return p, false, nil
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, 2049))
	if e != nil || len(b) > 2048 || res.StatusCode != 200 || res.Header.Get("Content-Type") != "application/json" || !wirejson.Decode(b, &p) || !p.Browser.Valid() || !p.Station.Valid() ||
		p.Browser.Tenant != scope.Tenant || p.Station.Tenant != scope.Tenant || p.Browser.Runtime != scope.Runtime || p.Station.Runtime != scope.Runtime ||
		p.Browser.Attempt != p.Station.Attempt || !eslValidPassword(p.Capability) || !p.Deadline.After(time.Now()) || time.Until(p.Deadline) > 30*time.Second {
		return voicewire.PrivateStationPlan{}, false, errWitness
	}
	return p, true, nil
}
func executePrivateStation(ctx context.Context, p voicewire.PrivateStationPlan, creds stationrelay.ExecutorCredentials) error {
	digest := sha256.Sum256([]byte(p.Capability))
	scope := stationrelay.ExecutorScope{Tenant: p.Station.Tenant, Attempt: p.Station.Attempt, Runtime: p.Station.Runtime, Request: p.Station.Request,
		Binding: p.Binding, Queue: p.Queue, SwitchCore: p.Core, AdapterBoot: p.Browser.AdapterBoot, ObservationID: p.Observation, TokenDigest: hex.EncodeToString(digest[:]), Deadline: p.Deadline, BrowserLinked: true}
	creds.Capability = p.Capability
	var cutoff time.Time
	err := stationrelay.Execute(ctx, scope, creds, func(ctx context.Context, claim voicewire.CallbackStationClaimV2Response) error {
		if claim.BrowserReadyUntil == nil || ctx.Err() != nil {
			return errWitness
		}
		cutoff = *claim.BrowserReadyUntil
		return nil
	})
	if err != nil || !cutoff.After(time.Now()) {
		return errWitness
	}
	return stationrelay.ServeHandoff(ctx, stationrelay.HandoffScope{Nonce: p.Browser.Grant, Attempt: scope.Attempt, Generation: scope.AdapterBoot, TokenDigest: scope.TokenDigest, Deadline: p.Deadline}, p.Capability, cutoff)
}
