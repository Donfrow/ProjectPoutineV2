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

type PhysicalConnectedCommand struct {
	SwitchCore, Runtime, AdapterBoot, Attempt string
	CapabilityDigest, Station, Recipient      string
	BridgeGrant, LeaseID, ScopeDigest         string
	BridgeCommit, SetupUntil, ConnectedUntil  time.Time
}

func (command PhysicalConnectedCommand) valid() bool {
	const zeroUUID = "00000000-0000-0000-0000-000000000000"
	for _, id := range []string{command.SwitchCore, command.Runtime, command.AdapterBoot, command.Attempt,
		command.Station, command.Recipient, command.BridgeGrant, command.LeaseID} {
		if !voicewire.IsUUID(id) || id == zeroUUID {
			return false
		}
	}
	return command.Station != command.Recipient && command.Station != command.Attempt && command.Recipient != command.Attempt &&
		validHex(command.CapabilityDigest) && validHex(command.ScopeDigest) && command.ScopeDigest != strings.Repeat("0", 64) &&
		validSocketTime(command.BridgeCommit) && validSocketTime(command.SetupUntil) && validSocketTime(command.ConnectedUntil) &&
		command.BridgeCommit.Before(command.SetupUntil) && command.SetupUntil.Before(command.ConnectedUntil)
}

// ExecutePhysicalConnected spends native promotion before opening the fixed
// loopback connection. A missing acknowledgment leaves authority unknown.
func ExecutePhysicalConnected(ctx context.Context, command PhysicalConnectedCommand, eslPassword string,
	key [32]byte, spend func() error) error {
	return executePhysicalConnected(ctx, command, eslPassword, key, spend, func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
	}, time.Now)
}

func executePhysicalConnected(ctx context.Context, command PhysicalConnectedCommand, eslPassword string,
	key [32]byte, spend func() error, dial nativeDial, now func() time.Time) error {
	if !command.valid() || !validHex(eslPassword) || key == ([32]byte{}) || spend == nil {
		return errors.New("connected media promotion is missing exact original scope")
	}
	sampledAt := now()
	if ctx.Err() != nil || sampledAt.Before(command.BridgeCommit) || !sampledAt.Before(command.SetupUntil) {
		return errors.New("connected media setup window has expired")
	}
	monotonicCutoff := sampledAt.Add(command.SetupUntil.Sub(sampledAt))
	ctx, cancel := context.WithDeadline(ctx, monotonicCutoff)
	defer cancel()
	within := func() bool {
		at := now()
		return ctx.Err() == nil && !at.Before(sampledAt) && at.Before(command.SetupUntil) && at.Before(monotonicCutoff)
	}
	if err := spend(); err != nil {
		return errors.New("connected media native promotion spend was not durable")
	}
	if !within() {
		return errors.New("connected media setup expired before native promotion")
	}
	source := nativeSource{password: eslPassword, dial: dial}
	reply, err := source.apiWithin(ctx, signPhysicalConnected(command, key), within)
	if err != nil || !within() || reply != "+OK station-connected "+command.LeaseID {
		return errors.New("connected media native promotion is unconfirmed")
	}
	return nil
}

func signPhysicalConnected(command PhysicalConnectedCommand, key [32]byte) string {
	args := strings.Join([]string{"connected-media-physical", command.SwitchCore, command.Runtime, command.AdapterBoot,
		command.Attempt, command.CapabilityDigest, command.Station, command.Recipient, command.BridgeGrant,
		strconv.FormatInt(command.BridgeCommit.UnixMicro(), 10), command.LeaseID, command.ScopeDigest,
		strconv.FormatInt(command.SetupUntil.UnixMicro(), 10), strconv.FormatInt(command.ConnectedUntil.UnixMicro(), 10)}, " ")
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write([]byte("station-v2 " + args))
	return "poutine_station_guard " + args + " " + hex.EncodeToString(mac.Sum(nil))
}
