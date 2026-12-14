package stationrelay

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPhysicalEndOneNativeCommand(t *testing.T) {
	_, bridge, _, _ := physicalAdmissionTestPlan()
	wall := time.Now().UTC().Truncate(time.Microsecond)
	plan := PhysicalEndCommand{SwitchCore: bridge.SwitchCore, Runtime: bridge.Runtime, AdapterBoot: bridge.AdapterBoot,
		Attempt: bridge.Attempt, CapabilityDigest: strings.Repeat("a", 64), Station: bridge.Station, Recipient: bridge.Recipient,
		BridgeGrant: bridge.Request, BridgeCommitAt: wall.Add(-time.Second), Request: "77580ffc-1b43-4875-9acb-c16aff98e841",
		RequestedAt: wall.Add(-100 * time.Millisecond), Deadline: wall.Add(time.Second)}
	creds := PhysicalEndCredentials{ESLPassword: strings.Repeat("2", 64), SigningKey: sha256.Sum256([]byte("dedicated physical test End key"))}
	decimal := func(at time.Time) string { return strconv.FormatInt(at.UnixMicro(), 10) }
	payload := strings.Join([]string{"end-physical", plan.SwitchCore, plan.Runtime, plan.AdapterBoot, plan.Attempt, plan.CapabilityDigest,
		plan.Station, plan.Recipient, plan.BridgeGrant, decimal(plan.BridgeCommitAt), plan.Request, decimal(plan.RequestedAt), decimal(plan.Deadline)}, " ")
	sum := hmac.New(sha256.New, creds.SigningKey[:])
	_, _ = sum.Write([]byte("station-v2 " + payload))
	expected := "api poutine_station_guard " + payload + " " + hex.EncodeToString(sum.Sum(nil))
	prefix := "+OK station-end-committed " + plan.Request + " "
	for _, test := range []struct {
		name  string
		reply string
		now   time.Time
		fault error
		dials int64
	}{
		{name: "exact first commitment", reply: prefix + decimal(wall), dials: 1},
		{name: "redacted historical reply", reply: "+OK station-end-replayed", dials: 1},
		{name: "lost native reply", dials: 1},
		{name: "different request", reply: "+OK station-end-committed " + plan.BridgeGrant + " " + decimal(wall), dials: 1},
		{name: "late proof", reply: prefix + decimal(plan.Deadline), dials: 1},
		{name: "raw time before request", reply: prefix + decimal(plan.BridgeCommitAt), dials: 1},
		{name: "durable spend failure", fault: errors.New("disk")},
		{name: "deadline elapsed before native write", now: plan.Deadline},
	} {
		t.Run(test.name, func(t *testing.T) {
			at, spends := wall, 0
			if !test.now.IsZero() {
				at = test.now
			}
			wire := newExecutorNativeTest(t, creds.ESLPassword, executorNativeTestStep{
				command: expected, reply: test.reply, after: func() {
					if spends != 1 {
						t.Error("physical End reached native before durable spend")
					}
				}})
			result, err := executePhysicalEnd(context.Background(), plan, creds, func() error {
				spends++
				return test.fault
			}, wire.dial, func() time.Time { return at })
			success := test.reply == prefix+decimal(wall)
			wantSpends := int(test.dials)
			if test.fault != nil {
				wantSpends = 1
			}
			if success != (err == nil && result.Equal(wall)) || (!success && !result.IsZero()) ||
				wire.dials.Load() != test.dials || spends != wantSpends {
				t.Fatalf("native result=%v err=%v dials=%d spends=%d", result, err, wire.dials.Load(), spends)
			}
		})
	}
}

func TestPhysicalConnectedEndOneNativeCommand(t *testing.T) {
	_, bridge, _, _ := physicalAdmissionTestPlan()
	wall := time.Now().UTC().Truncate(time.Microsecond)
	plan := PhysicalConnectedEndCommand{
		PhysicalEndCommand: PhysicalEndCommand{SwitchCore: bridge.SwitchCore, Runtime: bridge.Runtime, AdapterBoot: bridge.AdapterBoot,
			Attempt: bridge.Attempt, CapabilityDigest: strings.Repeat("a", 64), Station: bridge.Station, Recipient: bridge.Recipient,
			BridgeGrant: bridge.Request, BridgeCommitAt: wall.Add(-time.Second), Request: "77580ffc-1b43-4875-9acb-c16aff98e841",
			RequestedAt: wall.Add(-100 * time.Millisecond), Deadline: wall.Add(time.Second)},
		ConnectedLeaseID: "e9fb4ac9-30a2-464a-95e8-58fc08189e31", ConnectedScopeDigest: strings.Repeat("b", 64),
		SetupUntil: wall.Add(-200 * time.Millisecond), ConnectedUntil: wall.Add(2 * time.Second),
	}
	creds := PhysicalEndCredentials{ESLPassword: strings.Repeat("2", 64), SigningKey: sha256.Sum256([]byte("dedicated connected End key"))}
	decimal := func(at time.Time) string { return strconv.FormatInt(at.UnixMicro(), 10) }
	payload := strings.Join([]string{"end-physical-connected", plan.SwitchCore, plan.Runtime, plan.AdapterBoot, plan.Attempt,
		plan.CapabilityDigest, plan.Station, plan.Recipient, plan.BridgeGrant, decimal(plan.BridgeCommitAt), plan.Request,
		decimal(plan.RequestedAt), decimal(plan.Deadline), plan.ConnectedLeaseID, plan.ConnectedScopeDigest,
		decimal(plan.SetupUntil), decimal(plan.ConnectedUntil)}, " ")
	mac := hmac.New(sha256.New, creds.SigningKey[:])
	_, _ = mac.Write([]byte("station-v2 " + payload))
	expected := "api poutine_station_guard " + payload + " " + hex.EncodeToString(mac.Sum(nil))
	accepted := "+OK station-end-committed " + plan.Request + " " + decimal(wall)
	for _, test := range []struct {
		name   string
		reply  string
		mutate func(*PhysicalConnectedEndCommand)
		dials  int64
	}{
		{name: "first committed response", reply: accepted, dials: 1},
		{name: "historical response", reply: "+OK station-end-replayed", dials: 1},
		{name: "lost native response", dials: 1},
		{name: "missing lease binding", mutate: func(p *PhysicalConnectedEndCommand) { p.ConnectedScopeDigest = "" }},
		{name: "pre-setup request", mutate: func(p *PhysicalConnectedEndCommand) { p.SetupUntil = wall }},
		{name: "deadline exceeds connected cutoff", mutate: func(p *PhysicalConnectedEndCommand) { p.ConnectedUntil = wall }},
	} {
		t.Run(test.name, func(t *testing.T) {
			command := plan
			if test.mutate != nil {
				test.mutate(&command)
			}
			spends := 0
			wire := newExecutorNativeTest(t, creds.ESLPassword, executorNativeTestStep{
				command: expected, reply: test.reply, after: func() {
					if spends != 1 {
						t.Error("connected End dialed native before its durable spend")
					}
				},
			})
			at, err := executePhysicalConnectedEnd(context.Background(), command, creds, func() error {
				spends++
				return nil
			}, wire.dial, func() time.Time { return wall })
			success := test.reply == accepted
			if success != (err == nil && at.Equal(wall)) || (!success && !at.IsZero()) ||
				wire.dials.Load() != test.dials || spends != int(test.dials) {
				t.Fatalf("native result=%v err=%v dials=%d spends=%d", at, err, wire.dials.Load(), spends)
			}
		})
	}
}
