package stationrelay

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPhysicalConnectedPromotionRequiresOneExactAcknowledgment(t *testing.T) {
	scope, proof, grant, now := physicalBridgeTestProof(t)
	admission := proof.Envelope.Proof.AdmissionScope
	command := PhysicalConnectedCommand{SwitchCore: admission.SwitchCore, Runtime: admission.Runtime,
		AdapterBoot: admission.AdapterBoot, Attempt: admission.Attempt, CapabilityDigest: admission.CapabilityDigest,
		Station: admission.Station, Recipient: admission.Recipient, BridgeGrant: grant.GrantID, LeaseID: scope.Request,
		ScopeDigest: strings.Repeat("f", 64), BridgeCommit: now.Add(-50 * time.Millisecond),
		SetupUntil: now.Add(250 * time.Millisecond), ConnectedUntil: scope.Proof.OriginalDeadline}
	password := strings.Repeat("d", 64)
	key := sha256.Sum256([]byte("connected promotion qualification"))
	for _, trial := range []struct {
		name, reply    string
		spendErr       error
		late           bool
		spends, writes int
		confirmed      bool
	}{
		{name: "exact fresh reply", reply: "+OK station-connected " + command.LeaseID, spends: 1, writes: 1, confirmed: true},
		{name: "missing reply", spends: 1, writes: 1},
		{name: "wrong lease", reply: "+OK station-connected " + grant.GrantID, spends: 1, writes: 1},
		{name: "failed durable spend", spendErr: errors.New("disk"), spends: 1},
		{name: "exact expired setup", late: true},
	} {
		t.Run(trial.name, func(t *testing.T) {
			spends := 0
			wire := newExecutorNativeTest(t, password, executorNativeTestStep{
				command: "api " + signPhysicalConnected(command, key), reply: trial.reply,
				after: func() {
					if spends != 1 {
						t.Error("native promotion preceded its durable spend")
					}
				},
			})
			at := now
			if trial.late {
				at = command.SetupUntil
			}
			err := executePhysicalConnected(context.Background(), command, password, key, func() error {
				spends++
				return trial.spendErr
			}, wire.dial, func() time.Time { return at })
			if (err == nil) != trial.confirmed || spends != trial.spends || wire.dials.Load() != int64(trial.writes) {
				t.Fatalf("promotion result err=%v, spends=%d, writes=%d", err, spends, wire.dials.Load())
			}
		})
	}
}
