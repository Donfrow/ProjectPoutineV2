package stationrelay

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"projectpoutinev2/internal/voicewire"
)

// RetireExpiredUncommitted authenticates and tombstones the exact expired
// native generation. A live or committed leg is outside this recovery path.
func RetireExpiredUncommitted(ctx context.Context, scope Scope, password string, key [32]byte) error {
	source := nativeSource{scope: scope, password: password, dial: func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
	}}
	now := time.Now().UTC()
	if !scope.Valid() || !validHex(password) || key == ([32]byte{}) || now.Before(scope.Deadline) {
		return errors.New("invalid expired station retirement scope")
	}
	return retireExpiredUncommitted(ctx, source, key)
}

// RetireExpiredTerminal tombstones a generation without losing the native
// terminal identity and original commitment. Terminal state takes precedence
// over retired state, so both the retire acknowledgement and unchanged signed
// status must be observed on every invocation.
func RetireExpiredTerminal(ctx context.Context, scope Scope, password string, key [32]byte, leg string, commit time.Time) error {
	return verifyExpiredTerminal(ctx, scope, password, key, leg, "", commit, false, "")
}

// CheckExpiredTerminal verifies the exact native terminal on an idle original
// core without changing the generation.
func CheckExpiredTerminal(ctx context.Context, scope Scope, password string, leg string, commit time.Time) error {
	return verifyExpiredTerminal(ctx, scope, password, [32]byte{}, leg, "", commit, true, "")
}

// CheckExpiredTransferredTerminal verifies both bound channels via authenticated
// native ESL and verifies the original signed Station permit on that core.
func CheckExpiredTransferredTerminal(ctx context.Context, scope Scope, password string, leg, recipient string, commit time.Time) error {
	if !voicewire.IsUUID(recipient) || recipient == leg || recipient == scope.Attempt {
		return errors.New("invalid exact recipient retirement identity")
	}
	return verifyExpiredTerminal(ctx, scope, password, [32]byte{}, leg, recipient, commit, true, "")
}

// RetireExpiredTransferredTerminal positively retires the signed Station
// generation, which also fences any bound native recipient permit. Both exact
// channels must be absent before and after retirement on the original core.
func RetireExpiredTransferredTerminal(ctx context.Context, scope Scope, password string, key [32]byte, leg, recipient string, commit time.Time) error {
	if !voicewire.IsUUID(recipient) || recipient == leg || recipient == scope.Attempt {
		return errors.New("invalid exact recipient retirement identity")
	}
	return verifyExpiredTerminal(ctx, scope, password, key, leg, recipient, commit, false, "")
}

const absentRecipientPermit = "-ERR unknown-permit"

// CheckExpiredPreparedCustodyTerminal verifies the signed Station terminal and
// that the two absent channels have no bound native recipient permit.
func CheckExpiredPreparedCustodyTerminal(ctx context.Context, scope Scope, password, leg, recipient string, commit time.Time) error {
	return verifyExpiredTerminal(ctx, scope, password, [32]byte{}, leg, recipient, commit, true, absentRecipientPermit)
}

// RetireExpiredPreparedCustodyTerminal retires a parked Station whose proposed
// recipient never obtained a native permit.
func RetireExpiredPreparedCustodyTerminal(ctx context.Context, scope Scope, password string, key [32]byte, leg, recipient string, commit time.Time) error {
	return verifyExpiredTerminal(ctx, scope, password, key, leg, recipient, commit, false, absentRecipientPermit)
}

// CheckExpiredAdmittedTerminal requires positive prior native recipient
// admission with the exact original terminal Station and both channels absent.
func CheckExpiredAdmittedTerminal(ctx context.Context, scope Scope, password, leg, recipient string, commit time.Time) error {
	return verifyExpiredTerminal(ctx, scope, password, [32]byte{}, leg, recipient, commit, true, "+OK denied-expired")
}

// RetireExpiredAdmittedTerminal positively retires the original generation
// after the admitted, unbridged attempt ended. Callers must verify the durable
// Ed25519 admission receipt and the absence of any Bridge authorization.
func RetireExpiredAdmittedTerminal(ctx context.Context, scope Scope, password string, key [32]byte, leg, recipient string, commit time.Time) error {
	return verifyExpiredTerminal(ctx, scope, password, key, leg, recipient, commit, false, "+OK denied-expired")
}

// CheckExpiredBridgedFixtureTerminal reads the original committed Bridge and
// terminal Station on an idle switch without retiring the generation.
func CheckExpiredBridgedFixtureTerminal(ctx context.Context, scope Scope, password, leg, recipient string, commit time.Time) error {
	return verifyExpiredTerminal(ctx, scope, password, [32]byte{}, leg, recipient, commit, true, "+OK bridge-committed")
}

// RetireExpiredBridgedFixtureTerminal retires the exact expired diagnostic
// generation while retaining the native committed Bridge status.
func RetireExpiredBridgedFixtureTerminal(ctx context.Context, scope Scope, password string, key [32]byte, leg, recipient string, commit time.Time) error {
	return verifyExpiredTerminal(ctx, scope, password, key, leg, recipient, commit, false, "+OK bridge-committed")
}

func verifyExpiredTerminal(ctx context.Context, scope Scope, password string, key [32]byte, leg, recipient string, commit time.Time, checkOnly bool, admittedStatus string) error {
	if !scope.Valid() || !validHex(password) || (!checkOnly && key == ([32]byte{})) ||
		!voicewire.IsUUID(leg) || !validTimestamp(commit) || commit.Before(scope.IssuedAt) ||
		!commit.Before(scope.Deadline) || time.Now().Before(scope.Deadline) {
		return errors.New("invalid exact terminal station retirement scope")
	}
	if admittedStatus != "" && (!voicewire.IsUUID(recipient) || recipient == leg || recipient == scope.Attempt) {
		return errors.New("invalid exact admitted recipient retirement identity")
	}
	source := nativeSource{scope: scope, password: password, dial: func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
	}}
	return retireStation(ctx, source, key, "+OK station-status terminal "+leg+" "+strconv.FormatInt(commit.UnixMicro(), 10),
		leg, checkOnly, admittedStatus, recipient)
}

func retireExpiredUncommitted(ctx context.Context, source nativeSource, key [32]byte) error {
	return retireFixedStation(ctx, source, key, "", "", false)
}

func retireFixedStation(ctx context.Context, source nativeSource, key [32]byte, terminal, terminalLeg string, checkOnly bool, recipientLeg ...string) error {
	return retireStation(ctx, source, key, terminal, terminalLeg, checkOnly, "", recipientLeg...)
}

func retireStation(ctx context.Context, source nativeSource, key [32]byte, terminal, terminalLeg string, checkOnly bool, admittedStatus string, recipientLeg ...string) error {
	return retireStationWithProof(ctx, source, key, terminal, terminalLeg, checkOnly, admittedStatus, nil, recipientLeg...)
}

func retireStationWithProof(ctx context.Context, source nativeSource, key [32]byte, terminal, terminalLeg string,
	checkOnly bool, admittedStatus string, verify func(context.Context) bool, recipientLeg ...string) error {
	scope := source.scope
	checkIdle := func() bool {
		boot, bootErr := source.api(ctx, "global_getvar core_uuid")
		channels, countErr := source.api(ctx, "show channels count")
		if bootErr != nil || boot != scope.Core || countErr != nil || strings.TrimSpace(channels) != "0 total." {
			return false
		}
		if terminalLeg == "" {
			return true
		}
		for _, leg := range append([]string{terminalLeg}, recipientLeg...) {
			if leg == "" {
				continue
			}
			exists, err := source.api(ctx, "uuid_exists "+leg)
			if err != nil || exists != "false" {
				return false
			}
		}
		if admittedStatus != "" {
			recipientStatus, bridgeStatus := "+OK recipient-admitted", "-ERR bridge-denied"
			if admittedStatus == absentRecipientPermit {
				recipientStatus, bridgeStatus = absentRecipientPermit, absentRecipientPermit
			}
			for _, state := range []struct{ verb, want string }{
				{"recipient-status", recipientStatus},
				{"status", admittedStatus},
				{"check-bridge", bridgeStatus},
			} {
				got, err := source.api(ctx, "poutine_callback_guard "+state.verb+" "+scope.Attempt)
				if err != nil || got != state.want {
					return false
				}
			}
		}
		return verify == nil || verify(ctx)
	}
	if !checkIdle() {
		return errors.New("station retirement could not confirm the original idle switch")
	}
	status, err := source.api(ctx, "poutine_station_guard status "+
		strings.Join([]string{scope.Core, scope.Runtime, scope.Generation, scope.Attempt, scope.Digest, "0", "-", scope.StatusMAC}, " "))
	expected := "+OK station-status retired - 0"
	if terminal != "" {
		expected = terminal
	}
	if err != nil || (status != expected && (terminal != "" || status != "+OK station-status armed - 0")) {
		return errors.New("station retirement requires the exact native state")
	}
	if checkOnly {
		return nil
	}
	if terminal != "" || status == "+OK station-status armed - 0" {
		control := strings.Join([]string{"retire", scope.Core, scope.Runtime, scope.Generation, "-", "-", "0", "-"}, " ")
		mac := hmac.New(sha256.New, key[:])
		_, _ = mac.Write([]byte("station-v2 " + control))
		ack, err := source.api(ctx, "poutine_station_guard "+control+" "+hex.EncodeToString(mac.Sum(nil)))
		if err != nil || ack != "+OK station-ok" {
			return errors.New("station retirement did not receive a native acknowledgement")
		}
	}
	status, err = source.api(ctx, "poutine_station_guard status "+
		strings.Join([]string{scope.Core, scope.Runtime, scope.Generation, scope.Attempt, scope.Digest, "0", "-", scope.StatusMAC}, " "))
	if err != nil || status != expected || !checkIdle() {
		return errors.New("station retirement did not verify the original native tombstone")
	}
	return nil
}
