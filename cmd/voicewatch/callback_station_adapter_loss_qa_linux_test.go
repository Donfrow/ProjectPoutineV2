//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const (
	stationAdapterLossEnv   = "V2_CALLBACK_PHYSICAL_ADAPTER_LOSS_QA"
	stationAdapterLossGate  = "adapter-loss"
	stationAdapterLossReady = "adapter-loss-ready"
	stationAdapterProgram   = "/station-relay-tools/browsermedia"
)

func TestStationPhysicalAdapterLossSupervisor(t *testing.T) {
	if os.Getenv(stationAdapterLossEnv) != "1" {
		t.Skip("requires the disposable physical adapter process-loss fixture")
	}
	nonce := os.Getenv("V2_CALLBACK_PHYSICAL_ADAPTER_LOSS_NONCE")
	if os.Geteuid() != stationSIPActorUID || os.Getegid() != stationSIPActorUID || !eslUUID(nonce) {
		t.Fatal("requires the exact disposable adapter identity and nonce")
	}
	adapter, err := os.ReadFile(stationAdapterProgram)
	if err != nil {
		t.Fatal("read the pinned untagged adapter:", err)
	}
	digest := sha256.Sum256(adapter)
	if hex.EncodeToString(digest[:]) != os.Getenv("V2_CALLBACK_PHYSICAL_ADAPTER_LOSS_SHA") {
		t.Fatal("untagged adapter digest did not match its pin")
	}
	dir, err := openStationExecutorFixtureDir(stationSIPControlDirectory, 0o2750)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	pidfd := -1
	child := exec.Command(stationAdapterProgram, "callback-station")
	child.SysProcAttr = &syscall.SysProcAttr{PidFD: &pidfd}
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		t.Fatal("start the original untagged adapter:", err)
	}
	if pidfd < 0 {
		_ = child.Process.Kill()
		_ = child.Wait()
		t.Fatal("could not pin the original untagged adapter")
	}
	defer unix.Close(pidfd)
	waited := false
	defer func() {
		if !waited {
			_ = unix.PidfdSendSignal(pidfd, unix.SIGKILL, nil, 0)
			_ = child.Wait()
		}
	}()
	fmt.Printf("STATION_PHYSICAL_ADAPTER_LOSS_ARMED %s\n", nonce)
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	cutoff, err := awaitStationAdapterLossReady(ctx, dir, nonce)
	if err != nil {
		t.Fatal(err)
	}
	killAt := time.Now()
	if !killAt.Before(cutoff) {
		t.Fatal("the original native cutoff elapsed before the signal")
	}
	if err := unix.PidfdSendSignal(pidfd, unix.SIGKILL, nil, 0); err != nil {
		t.Fatal("signal the original untagged adapter:", err)
	}
	err = child.Wait()
	waited = true
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("the original untagged adapter did not exit from SIGKILL: %v", err)
	}
	status := exit.Sys().(syscall.WaitStatus)
	if !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatalf("the original untagged adapter did not exit from SIGKILL: %v", err)
	}
	fmt.Printf("STATION_PHYSICAL_ADAPTER_LOSS_SIGKILL %s %d\n", nonce, killAt.UnixMicro())
}

func awaitStationAdapterLossReady(ctx context.Context, dir int, nonce string) (time.Time, error) {
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for ctx.Err() == nil {
		fd, err := unix.Openat(dir, stationAdapterLossReady, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err == nil {
			file := os.NewFile(uintptr(fd), stationAdapterLossReady)
			defer file.Close()
			var info unix.Stat_t
			if err := unix.Fstat(fd, &info); err != nil || info.Uid != stationRelayFixtureUID || info.Gid != stationRelayFixtureUID ||
				info.Mode&(unix.S_IFMT|0o7777) != unix.S_IFREG|0o444 || info.Nlink != 1 {
				return time.Time{}, errors.New("adapter loss readiness has an unexpected identity or mode")
			}
			body, err := io.ReadAll(io.LimitReader(file, 80))
			if err != nil {
				return time.Time{}, err
			}
			parts := strings.Split(string(body), "\n")
			if len(parts) != 3 || parts[0] != nonce || parts[2] != "" {
				return time.Time{}, errors.New("adapter loss readiness has an unexpected nonce or format")
			}
			micros, err := strconv.ParseInt(parts[1], 10, 64)
			cutoff := time.UnixMicro(micros)
			now := time.Now()
			if err != nil || strconv.FormatInt(micros, 10) != parts[1] || !now.Before(cutoff) || cutoff.After(now.Add(30*time.Second)) {
				return time.Time{}, errors.New("adapter loss readiness has an invalid original cutoff")
			}
			return cutoff, nil
		}
		if !errors.Is(err, unix.ENOENT) {
			return time.Time{}, err
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
	return time.Time{}, ctx.Err()
}

type stationAdapterLossObservation struct {
	liveAt time.Time
}

func (loss *stationAdapterLossObservation) authorize(t *testing.T, station *stationQualification, permit stationPermitWitness, nonce, agent, recipient string) {
	t.Helper()
	waitStationRelayFixtureBarrier(t, station.ctx, stationSIPControlDirectory+"/"+stationAdapterLossGate, nonce, time.Until(permit.cutoff))
	requireStationRelayLegVisibility(t, station, agent, true, recipient)
	loss.liveAt = time.Now()
	if !loss.liveAt.Before(permit.cutoff) {
		t.Fatal("the original native cutoff elapsed before adapter loss could be authorized")
	}
	dir, err := openStationExecutorFixtureDir(stationSIPControlDirectory, 0o2750)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	ready := fmt.Appendf(nil, "%s\n%d\n", nonce, permit.cutoff.UnixMicro())
	if err := stageStationExecutorFixtureFile(dir, stationSIPControlDirectory, stationAdapterLossReady, ready, 0o444); err != nil {
		t.Fatal("publish live original pair evidence:", err)
	}
	fmt.Printf("STATION_PHYSICAL_ADAPTER_LOSS_LIVE %s %s %s %d\n", nonce, agent, recipient, permit.cutoff.UnixMicro())
}

func (loss *stationAdapterLossObservation) verifyTerminals(t *testing.T, nonce string, agent, recipient qaCallbackNative) {
	t.Helper()
	if loss.liveAt.IsZero() || !agent.at.After(loss.liveAt) || !recipient.at.After(loss.liveAt) ||
		agent.cause == "" || recipient.cause == "" || agent.leg == recipient.leg {
		t.Fatal("the independent native terminal observations did not follow the exact live pair")
	}
	fmt.Printf("STATION_PHYSICAL_ADAPTER_LOSS_TERMINAL %s %s %s %d %d\n", nonce, agent.leg, recipient.leg, agent.at.UnixMicro(), recipient.at.UnixMicro())
	fmt.Printf("STATION_PHYSICAL_ADAPTER_LOSS_CAUSES %s %s %s\n", nonce, agent.cause, recipient.cause)
}
