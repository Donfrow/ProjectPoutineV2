package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const stationParkWitnessDirectory = "/station-park-witness"

func relayStationPark(ctx context.Context, dir int, scope stationrelay.Scope, password string, out io.Writer) error {
	challenge, err := readStationRelayInput(dir, "park-challenge", 36)
	if err != nil || !voicewire.IsUUID(string(challenge)) {
		return errors.New("station Park relay challenge is unavailable")
	}
	return stationrelay.CapturePark(ctx, scope, password, string(challenge), func() {
		fmt.Fprintf(out, "STATION_RELAY_PARK_SUBSCRIBED %s\n", scope.Attempt)
	}, func() {
		fmt.Fprintf(out, "STATION_RELAY_PARK_AVAILABLE %s\n", scope.Attempt)
	})
}

func witnessStationPark(ctx context.Context, out io.Writer) error {
	scope, err := loadStationParkReadScope()
	if err != nil {
		return err
	}
	checkpoint, err := stationrelay.ReadPark(ctx, scope)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(checkpoint)
}

func loadStationParkReadScope() (stationrelay.ParkReadScope, error) {
	var scope stationrelay.ParkReadScope
	if os.Geteuid() != 65533 {
		return scope, errors.New("station Park witness requires its dedicated Unix identity")
	}
	dir, err := openStationWitnessDirectory(stationParkWitnessDirectory)
	if err != nil {
		return scope, err
	}
	defer unix.Close(dir)
	data, err := readStationWitnessInput(dir, "scope.json", 1024)
	if err != nil || !wirejson.Decode(data, &scope) {
		return scope, errors.New("invalid station Park witness scope")
	}
	canonical, err := json.Marshal(scope)
	if err != nil || !bytes.Equal(canonical, data) {
		return scope, errors.New("noncanonical station Park witness scope")
	}
	return scope, nil
}
