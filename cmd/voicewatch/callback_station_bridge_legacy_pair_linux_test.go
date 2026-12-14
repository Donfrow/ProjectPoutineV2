//go:build linux && amd64 && callbackstationqa

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

// The original relay correctly refuses a bridged station. This negative
// control uses the independently captured native clocks to exercise the
// original witness identity against the old receiver without a relay socket.
func TestStationPhysicalBridgeRejectsLegacyPair(t *testing.T) {
	raw := os.Getenv("V2_CALLBACK_LEGACY_PAIR_NATIVE")
	if raw == "" {
		t.Skip("requires the independent physical bridge station audit")
	}
	attempt := os.Getenv("V2_CALLBACK_LEGACY_PAIR_ATTEMPT")
	if os.Geteuid() != 65533 || os.Getegid() != 65533 || !voicewire.IsUUID(attempt) {
		t.Fatal("legacy pair negative control requires the original isolated station witness")
	}
	dir, err := openStationWitnessDirectory(stationWitnessInputDirectory)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	body, err := readStationWitnessInput(dir, "scope.json", 1024)
	var scope voicewire.CallbackStationPairScope
	if err != nil || !wirejson.Decode(body, &scope) || !scope.Valid() || scope.Attempt != attempt {
		t.Fatal("legacy pair negative control lacks its original witness scope")
	}
	expected, err := json.Marshal(scope)
	if err != nil || !bytes.Equal(body, expected) {
		t.Fatal("legacy pair negative control scope is noncanonical")
	}
	fields := strings.Split(raw, " ")
	if len(fields) != 7 || fields[0] != scope.SwitchCore || !voicewire.IsUUID(fields[1]) ||
		fields[1] == attempt || fields[1] == scope.SwitchCore {
		t.Fatal("independent marker does not identify the original switch and station")
	}
	native := [5]int64{}
	now := time.Now().UTC()
	for i, field := range fields[2:] {
		value, err := strconv.ParseInt(field, 10, 64)
		if err != nil || value <= 0 || strconv.FormatInt(value, 10) != field {
			t.Fatal("independent marker includes a noncanonical native sequence or clock")
		}
		native[i] = value
	}
	parkAt, commitAt, terminalAt := time.UnixMicro(native[1]).UTC(), time.UnixMicro(native[2]).UTC(), time.UnixMicro(native[4]).UTC()
	if native[3] <= native[0] || parkAt.After(now) || commitAt.After(now) || terminalAt.After(now) {
		t.Fatal("independent native clocks or sequence order are outside the observed call")
	}
	pair := stationrelay.Pair{Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: scope.Runtime, Core: scope.SwitchCore,
		Generation: scope.AdapterBoot, CommitAt: commitAt,
		Park:     stationrelay.Fact{Leg: fields[1], Sequence: native[0], RawAt: parkAt},
		Terminal: stationrelay.Fact{Leg: fields[1], Sequence: native[3], RawAt: terminalAt}}
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	var output bytes.Buffer
	err = submitStationWitnessPair(ctx, pair, &output)
	if err == nil || err.Error() != "station pair did not receive an exact durable acknowledgment" || output.Len() != 0 {
		t.Fatalf("old receiver did not withhold the legacy station-only receipt: %v", err)
	}
	fmt.Printf("STATION_LEGACY_BRIDGED_PAIR_DENIED %s %s %d %d\n", attempt, pair.Terminal.Leg, pair.Terminal.Sequence, native[4])
}
