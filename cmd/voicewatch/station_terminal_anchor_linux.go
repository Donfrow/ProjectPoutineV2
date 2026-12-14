package main

import (
	"context"
	"errors"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/stationrelay"
)

func waitStationTerminalAnchor(ctx context.Context) (stationrelay.ParkCheckpoint, error) {
	var checkpoint stationrelay.ParkCheckpoint
	dir, err := openStationWitnessDirectory("/station-terminal-plan")
	if err != nil {
		return checkpoint, err
	}
	defer unix.Close(dir)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		var file unix.Stat_t
		err := unix.Fstatat(dir, "park.json", &file, unix.AT_SYMLINK_NOFOLLOW)
		if err == nil {
			if !readStationWitnessCanonical(dir, "park.json", &checkpoint) {
				return checkpoint, errors.New("invalid station terminal custody Park anchor")
			}
			return checkpoint, ctx.Err()
		}
		if !errors.Is(err, unix.ENOENT) {
			return checkpoint, errors.New("station terminal custody Park anchor is unavailable")
		}
		select {
		case <-ctx.Done():
			return checkpoint, ctx.Err()
		case <-ticker.C:
		}
	}
}
