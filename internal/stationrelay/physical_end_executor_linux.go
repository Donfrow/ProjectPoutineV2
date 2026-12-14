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

const physicalEndMaxWindow = 15 * time.Second

type PhysicalEndCommand struct {
	SwitchCore       string
	Runtime          string
	AdapterBoot      string
	Attempt          string
	CapabilityDigest string
	Station          string
	Recipient        string
	BridgeGrant      string
	BridgeCommitAt   time.Time
	Request          string
	RequestedAt      time.Time
	Deadline         time.Time
}

func (command PhysicalEndCommand) Valid() bool {
	const zeroUUID = "00000000-0000-0000-0000-000000000000"
	for _, value := range []string{command.SwitchCore, command.Runtime, command.AdapterBoot, command.Attempt,
		command.Station, command.Recipient, command.BridgeGrant, command.Request} {
		if !voicewire.IsUUID(value) || value == zeroUUID {
			return false
		}
	}
	return command.Station != command.Recipient && command.Station != command.Attempt && command.Recipient != command.Attempt &&
		validHex(command.CapabilityDigest) && validSocketTime(command.BridgeCommitAt) && validSocketTime(command.RequestedAt) &&
		validSocketTime(command.Deadline) && !command.RequestedAt.Before(command.BridgeCommitAt) &&
		command.Deadline.After(command.RequestedAt) && command.Deadline.Sub(command.RequestedAt) <= physicalEndMaxWindow
}

type PhysicalEndCredentials struct {
	ESLPassword string
	SigningKey  [32]byte
}

type PhysicalConnectedEndCommand struct {
	PhysicalEndCommand
	ConnectedLeaseID     string
	ConnectedScopeDigest string
	SetupUntil           time.Time
	ConnectedUntil       time.Time
}

func (command PhysicalConnectedEndCommand) Valid() bool {
	const zeroUUID = "00000000-0000-0000-0000-000000000000"
	return command.PhysicalEndCommand.Valid() && voicewire.IsUUID(command.ConnectedLeaseID) &&
		command.ConnectedLeaseID != zeroUUID && validHex(command.ConnectedScopeDigest) &&
		validSocketTime(command.SetupUntil) && validSocketTime(command.ConnectedUntil) &&
		command.BridgeCommitAt.Before(command.SetupUntil) && !command.RequestedAt.Before(command.SetupUntil) &&
		!command.Deadline.After(command.ConnectedUntil)
}

// ExecutePhysicalEnd spends one verified local command before opening the
// fixed ESL connection. Its exact first native acknowledgment is diagnostic.
func ExecutePhysicalEnd(ctx context.Context, command PhysicalEndCommand, credentials PhysicalEndCredentials,
	spend func() error) (time.Time, error) {
	return executePhysicalEnd(ctx, command, credentials, spend, dialPhysicalEndNative, time.Now)
}

func ExecutePhysicalConnectedEnd(ctx context.Context, command PhysicalConnectedEndCommand, credentials PhysicalEndCredentials,
	spend func() error) (time.Time, error) {
	return executePhysicalConnectedEnd(ctx, command, credentials, spend, dialPhysicalEndNative, time.Now)
}

func dialPhysicalEndNative(ctx context.Context) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
}

func executePhysicalEnd(ctx context.Context, command PhysicalEndCommand, credentials PhysicalEndCredentials,
	spend func() error, dial nativeDial, now func() time.Time) (time.Time, error) {
	if !command.Valid() {
		return time.Time{}, errors.New("physical End command does not have its exact original scope")
	}
	return executeScopedPhysicalEnd(ctx, command, credentials, spend, dial, now, func() string {
		return signPhysicalEndCommand(credentials.SigningKey, command)
	})
}

func executePhysicalConnectedEnd(ctx context.Context, command PhysicalConnectedEndCommand, credentials PhysicalEndCredentials,
	spend func() error, dial nativeDial, now func() time.Time) (time.Time, error) {
	if !command.Valid() {
		return time.Time{}, errors.New("physical connected End command does not have its exact original scope")
	}
	return executeScopedPhysicalEnd(ctx, command.PhysicalEndCommand, credentials, spend, dial, now, func() string {
		return signPhysicalConnectedEndCommand(credentials.SigningKey, command)
	})
}

func executeScopedPhysicalEnd(ctx context.Context, command PhysicalEndCommand, credentials PhysicalEndCredentials,
	spend func() error, dial nativeDial, now func() time.Time, signedCommand func() string) (time.Time, error) {
	var empty time.Time
	if !validHex(credentials.ESLPassword) || credentials.SigningKey == ([32]byte{}) || spend == nil {
		return empty, errors.New("physical End command does not have its exact original scope")
	}
	sample := now()
	remaining := command.Deadline.Sub(sample)
	if ctx.Err() != nil || sample.Before(command.RequestedAt) || remaining <= 0 || remaining > physicalEndMaxWindow {
		return empty, errors.New("physical End command window is unavailable")
	}
	monotonicCutoff := sample.Add(remaining)
	ctx, cancel := context.WithDeadline(ctx, monotonicCutoff)
	defer cancel()
	within := func() bool {
		at := now()
		return ctx.Err() == nil && !at.Before(sample) && at.Before(command.Deadline) && at.Before(monotonicCutoff)
	}
	if err := spend(); err != nil {
		return empty, errors.New("physical End native spend is unconfirmed")
	}
	if !within() {
		return empty, errors.New("physical End window expired before native submission")
	}
	source := nativeSource{password: credentials.ESLPassword, dial: dial}
	reply, err := source.apiWithin(ctx, signedCommand(), within)
	if err != nil {
		return empty, errors.New("physical End native commitment is unconfirmed")
	}
	fields := strings.Split(reply, " ")
	if len(fields) != 4 || fields[0] != "+OK" || fields[1] != "station-end-committed" || fields[2] != command.Request {
		return empty, errors.New("physical End native commitment is unconfirmed")
	}
	at, valid := nativeTime(fields[3])
	if !valid || strconv.FormatInt(at.UnixMicro(), 10) != fields[3] || at.Before(command.RequestedAt) ||
		!at.Before(command.Deadline) || at.After(now()) || !within() {
		return empty, errors.New("physical End native commitment is unconfirmed")
	}
	return at, nil
}

func signPhysicalEndCommand(key [32]byte, command PhysicalEndCommand) string {
	return signPhysicalEndFields(key, physicalEndFields("end-physical", command))
}

func signPhysicalConnectedEndCommand(key [32]byte, command PhysicalConnectedEndCommand) string {
	fields := physicalEndFields("end-physical-connected", command.PhysicalEndCommand)
	return signPhysicalEndFields(key, append(fields, command.ConnectedLeaseID, command.ConnectedScopeDigest,
		strconv.FormatInt(command.SetupUntil.UnixMicro(), 10), strconv.FormatInt(command.ConnectedUntil.UnixMicro(), 10)))
}

func physicalEndFields(verb string, command PhysicalEndCommand) []string {
	return []string{verb, command.SwitchCore, command.Runtime, command.AdapterBoot, command.Attempt,
		command.CapabilityDigest, command.Station, command.Recipient, command.BridgeGrant, strconv.FormatInt(command.BridgeCommitAt.UnixMicro(), 10),
		command.Request, strconv.FormatInt(command.RequestedAt.UnixMicro(), 10), strconv.FormatInt(command.Deadline.UnixMicro(), 10)}
}

func signPhysicalEndFields(key [32]byte, fields []string) string {
	args := strings.Join(fields, " ")
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write([]byte("station-v2 " + args))
	return "poutine_station_guard " + args + " " + hex.EncodeToString(mac.Sum(nil))
}
