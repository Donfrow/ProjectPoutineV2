//go:build linux && amd64 && callbackstationqa

package callbackstationqa

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const joinedEndWindow = 15 * time.Second

// RuntimeID returns the startup UUID provisioned with the native station
// signer. The disposable coordinator binds the database worker to this UUID.
func (n *Native) RuntimeID() string { return n.runtime }

// CommittedEnd accepts an exact, already claimed End intent for this pair.
// An ambiguous command result holds the attempt. Only independently observed
// native terminals can prove teardown and enable settlement.
func (n *Native) CommittedEnd(ctx context.Context, scope BridgeScope, request string, requested, deadline time.Time) error {
	committed := n.joined.committed
	now := time.Now()
	requestedMicros, deadlineMicros := requested.UnixMicro(), deadline.UnixMicro()
	if !scope.valid() || !n.liveScope(scope) || committed.Sequence <= 0 || committed.At.IsZero() ||
		!voicewire.IsUUID(n.boot) || !voicewire.IsUUID(n.runtime) || len(n.key) != sha256.Size ||
		!voicewire.IsUUID(request) || requestedMicros <= 0 || deadlineMicros <= 0 ||
		!time.UnixMicro(requestedMicros).Equal(requested) || !time.UnixMicro(deadlineMicros).Equal(deadline) ||
		deadline.Sub(requested) != joinedEndWindow || requested.Before(committed.At) || requested.After(now) || !now.Before(deadline) {
		return errors.New("native End lacks an exact committed scope and stop window")
	}

	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	boot, err := n.api(ctx, "global_getvar core_uuid")
	if err != nil || boot != n.boot {
		return errors.New("native End could not verify the original switch boot")
	}
	if err := n.expectReply(ctx, "poutine_callback_guard status "+scope.Attempt, "+OK bridge-committed", nativeAPITimeout); err != nil {
		return errors.New("native End could not verify the exact bridge commitment")
	}

	args := strings.Join([]string{"end", n.boot, n.runtime, scope.Generation, scope.Attempt, hex.EncodeToString(scope.Digest[:]),
		scope.Station, scope.Recipient, request, strconv.FormatInt(requestedMicros, 10), strconv.FormatInt(deadlineMicros, 10)}, " ")
	mac := hmac.New(sha256.New, n.key)
	_, _ = io.WriteString(mac, "station-v2 "+args)
	reply, err := n.api(ctx, "poutine_station_guard "+args+" "+hex.EncodeToString(mac.Sum(nil)))
	if err != nil {
		return errors.New("native End did not return an exact first commitment")
	}
	fields := strings.Split(reply, " ")
	if len(fields) != 4 || fields[0] != "+OK" || fields[1] != "station-end-committed" || fields[2] != request {
		return errors.New("native End did not return an exact first commitment")
	}
	commitMicros, err := parsePositive(fields[3])
	if err != nil || commitMicros < requestedMicros || commitMicros >= deadlineMicros {
		return errors.New("native End did not return an exact first commitment")
	}
	return nil
}
