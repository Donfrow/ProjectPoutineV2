package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	physicalTerminalCustodyV6Env       = "V2_CALLBACK_PHYSICAL_TERMINAL_CUSTODY_V6"
	physicalTerminalCustodyV6AuditDir  = "/station-physical-terminal-pair-audit/input"
	physicalTerminalCustodyV6AuditName = "pickup.json"
	physicalTerminalCustodyV6Source    = "/station-physical-terminal-pair-source"
)

type physicalTerminalV6BindAck struct {
	BridgeDigest string `json:"bridgeDigest"`
	AnchorDigest string `json:"anchorDigest"`
}

func openPhysicalTerminalV6Publisher() (*os.File, error) {
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	parent, err := unix.Open(physicalTerminalCustodyV6Source, flags, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(parent)
	var info unix.Stat_t
	var fs unix.Statfs_t
	if unix.Fstat(parent, &info) != nil || info.Uid != 0 || info.Gid != stationWitnessInputGroup || info.Mode&unix.S_ISGID == 0 ||
		unix.Fstatfs(parent, &fs) != nil || fs.Flags&unix.ST_RDONLY != 0 {
		return nil, errors.New("physical V6 publication parent is outside its private boundary")
	}
	if err := unix.Mkdirat(parent, "input", 0750); err != nil {
		return nil, errors.New("physical V6 publication directory was not fresh")
	}
	dir, err := unix.Openat(parent, "input", flags, 0)
	if err != nil {
		return nil, err
	}
	if unix.Fchmod(dir, 02750) != nil || unix.Fstat(dir, &info) != nil || info.Uid != terminalCustodyUID ||
		info.Gid != stationWitnessInputGroup || info.Mode&07777 != 02750 || unix.Fsync(parent) != nil {
		unix.Close(dir)
		return nil, errors.New("physical V6 publication directory did not become durable")
	}
	return os.NewFile(uintptr(dir), "physical V6 publication directory"), nil
}

func physicalTerminalV6Audit(ctx context.Context, dir int) (stationrelay.PhysicalTerminalCustodyV6Audit, error) {
	var audit stationrelay.PhysicalTerminalCustodyV6Audit
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for terminalCustodyNameAbsent(dir, physicalTerminalCustodyV6AuditName) {
		select {
		case <-ctx.Done():
			return audit, errors.New("physical V6 custody did not receive a committed pickup audit")
		case <-tick.C:
		}
	}
	body, err := readStationWitnessInput(dir, physicalTerminalCustodyV6AuditName, 4096)
	if err != nil || !wirejson.Decode(body, &audit) || ctx.Err() != nil {
		return audit, errors.New("physical V6 pickup audit is unavailable")
	}
	canonical, err := json.Marshal(audit)
	if err != nil || !bytes.Equal(body, canonical) {
		return audit, errors.New("physical V6 pickup audit is noncanonical")
	}
	return audit, nil
}

func publishPhysicalTerminalV6State(dir *os.File, state stationrelay.PhysicalTerminalCustodyV6State, pin string) (string, error) {
	if !state.Complete(pin) {
		return "", errors.New("physical V6 source does not have a complete undisputed pair")
	}
	body, err := json.Marshal(state)
	if err != nil || len(body) > physicalTerminalPairMaxBody {
		return "", errors.New("physical V6 source pair exceeds its publication bound")
	}
	const stage = ".pair-source.next"
	fd := int(dir.Fd())
	if err := saveRecipientAdmissionEvidenceFile(fd, stage, 0440, append(bytes.Clone(body), '\n')); err != nil {
		return "", err
	}
	if err := unix.Renameat2(fd, stage, fd, physicalTerminalPairSourceName, unix.RENAME_NOREPLACE); err != nil {
		return "", errors.New("physical V6 source pair publication was unconfirmed")
	}
	if err := dir.Sync(); err != nil {
		return "", errors.New("physical V6 source pair directory was not durable")
	}
	return terminalCustodyDigest(body), nil
}

func receivePhysicalTerminalCustodyV6(ctx context.Context, socket *stationrelay.TerminalCustodySocket, legacy *terminalCustodyJournal,
	auditDir int, publisher *os.File, pins terminalCustodyRecipientPins, out io.Writer,
	preACK func(context.Context, int, stationrelay.PhysicalTerminalCustodyV6Receipt, string) error) error {
	original := legacy.state
	bridgeBody, err := socket.Read(original.Scope.Deadline)
	var bridgeFact stationrelay.PhysicalTerminalCustodyV6BridgeFact
	if err != nil || !wirejson.Decode(bridgeBody, &bridgeFact) || ctx.Err() != nil {
		return errors.New("physical V6 writer did not receive the original native bridge")
	}
	canonical, err := json.Marshal(bridgeFact)
	if err != nil || !bytes.Equal(canonical, bridgeBody) {
		return errors.New("physical V6 original bridge fact is noncanonical")
	}
	bindUntil := bridgeFact.CommitAt.Add(2 * time.Second)
	if original.Scope.Deadline.Before(bindUntil) {
		bindUntil = original.Scope.Deadline
	}
	bind, stopBind := context.WithDeadline(ctx, bindUntil)
	defer stopBind()
	audit, err := physicalTerminalV6Audit(bind, auditDir)
	if err != nil {
		return err
	}
	if !bridgeFact.Matches(audit.Bridge) || !audit.CaptureUntil.Equal(original.Scope.CaptureUntil) ||
		original.Version != 5 || original.RecipientPark == nil || original.Anchor == nil || !original.matchesRecipientPins(pins) ||
		audit.Bridge.Tenant != original.Scope.Tenant || audit.Bridge.Attempt != original.Scope.Attempt ||
		audit.Bridge.Runtime != original.Scope.Runtime || audit.Bridge.SwitchCore != original.Scope.Core ||
		audit.Bridge.AdapterBoot != original.Scope.Generation || audit.Bridge.Recipient != original.Scope.Recipient {
		return errors.New("physical V6 committed pickup did not match the original V5 and native bridge")
	}
	v5, err := stationrelay.NewPhysicalRecipientParkProofEnvelope(original.RecipientPark.Proof, original.Anchor.Digest, original.GrantDigest)
	if err != nil || v5.ProofDigest != original.RecipientPark.Digest {
		return errors.New("physical V6 writer could not reconstruct the exact acknowledged V5 proof")
	}
	anchor, err := stationrelay.NewPhysicalTerminalCustodyV6Anchor(v5, audit.Grant, audit.Bridge, audit.Pickup, audit.CaptureUntil, pins.ReceiptPublicKey)
	if err != nil || bind.Err() != nil {
		return errors.New("physical V6 writer could not bind the original committed pickup")
	}
	journal, err := stationrelay.ContinuePhysicalTerminalCustodyV6(legacy.dir, legacy.lock, anchor, pins.ReceiptPublicKey)
	if err != nil {
		return err
	}
	defer journal.Close()
	state, err := journal.Snapshot()
	if err != nil {
		return err
	}
	ack, err := json.Marshal(physicalTerminalV6BindAck{BridgeDigest: terminalCustodyDigest(bridgeBody), AnchorDigest: state.AnchorDigest})
	if err != nil || bind.Err() != nil || !bindUntil.After(time.Now()) || socket.Write(bind, ack) != nil {
		return errors.New("physical V6 writer could not acknowledge its durable bridge anchor")
	}
	fmt.Fprintf(out, "STATION_PHYSICAL_TERMINAL_V6_ANCHORED %s %s\n", original.Scope.Attempt, state.AnchorDigest)
	for ordinal := 1; ordinal <= 2; ordinal++ {
		body, err := socket.Read(original.Scope.CaptureUntil)
		var receipt stationrelay.PhysicalTerminalCustodyV6Receipt
		if err != nil || ctx.Err() != nil || !wirejson.Decode(body, &receipt) {
			return errors.New("physical V6 writer did not receive the exact terminal slot")
		}
		legacyReceipt := stationrelay.TerminalCustodyReceipt{Park: original.RecipientPark.Proof.StationPark, Recipient: original.Scope.Recipient,
			Kind: receipt.Kind, Terminal: stationrelay.Fact{Leg: receipt.Terminal.Leg, Sequence: receipt.Terminal.Sequence, RawAt: receipt.Terminal.RawAt}}
		if !original.Scope.accepts(legacyReceipt) || !original.Anchor.matchesTerminal(legacyReceipt) {
			return errors.New("physical V6 terminal did not match the original legacy anchor")
		}
		legacyBody, err := json.Marshal(legacyReceipt)
		if err != nil {
			return err
		}
		digest, err := journal.Append(ctx, body)
		if err != nil {
			return err
		}
		if preACK != nil {
			if err := preACK(ctx, ordinal, receipt, digest); err != nil {
				return err
			}
		}
		oldDigest, err := legacy.append(legacyReceipt, legacyBody)
		if err != nil {
			return err
		}
		if err := socket.Write(ctx, terminalCustodyMessage("physical-v6-terminal-stored", digest)); err != nil {
			return err
		}
		fmt.Fprintf(out, "STATION_TERMINAL_SAVED %s %s %d %s\n", original.Scope.Attempt, receipt.Kind, receipt.Terminal.Sequence, oldDigest)
		fmt.Fprintf(out, "STATION_PHYSICAL_TERMINAL_V6_SAVED %s %s %d %s\n", original.Scope.Attempt, receipt.Kind, receipt.Terminal.Sequence, digest)
	}
	state, err = journal.Snapshot()
	if err != nil || ctx.Err() != nil || !original.Scope.CaptureUntil.After(time.Now()) {
		return errors.New("physical V6 custody pair missed its publication window")
	}
	digest, err := publishPhysicalTerminalV6State(publisher, state, pins.ReceiptPublicKey)
	if err == nil {
		fmt.Fprintf(out, "STATION_PHYSICAL_TERMINAL_V6_SEALED %s %s\n", original.Scope.Attempt, digest)
	}
	return err
}

func sendPhysicalTerminalCustodyV6Bridge(ctx context.Context, socket *stationrelay.TerminalCustodySocket,
	acks <-chan []byte, fact stationrelay.PhysicalTerminalCustodyV6BridgeFact, originalDeadline time.Time) (string, error) {
	cutoff := fact.CommitAt.Add(2 * time.Second)
	if originalDeadline.Before(cutoff) {
		cutoff = originalDeadline
	}
	ctx, cancel := context.WithDeadline(ctx, cutoff)
	defer cancel()
	body, err := json.Marshal(fact)
	if err != nil || socket.Write(ctx, body) != nil {
		return "", errors.New("physical V6 bridge offer could not reach the original writer")
	}
	select {
	case response := <-acks:
		var ack physicalTerminalV6BindAck
		if ctx.Err() == nil && wirejson.Decode(response, &ack) && validTerminalCustodyDigest(ack.AnchorDigest) &&
			ack.BridgeDigest == terminalCustodyDigest(body) {
			canonical, err := json.Marshal(ack)
			if err == nil && bytes.Equal(canonical, response) {
				return ack.AnchorDigest, nil
			}
		}
	case <-ctx.Done():
	}
	return "", errors.New("physical V6 bridge anchor was not acknowledged by its original writer")
}

func sendPhysicalTerminalCustodyV6Terminal(ctx context.Context, socket *stationrelay.TerminalCustodySocket, acks <-chan []byte,
	legacy stationrelay.TerminalCustodyReceipt, observed time.Time, anchorDigest string) error {
	receipt := stationrelay.PhysicalTerminalCustodyV6Receipt{AnchorDigest: anchorDigest, SwitchCore: legacy.Park.Core,
		Kind: legacy.Kind, Terminal: voicewire.CallbackPhysicalParkProofFact{Leg: legacy.Terminal.Leg, Sequence: legacy.Terminal.Sequence,
			RawAt: legacy.Terminal.RawAt}, ObservedAt: observed}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	body, err := json.Marshal(receipt)
	if err != nil || !validTerminalCustodyDigest(anchorDigest) || socket.Write(ctx, body) != nil {
		return errors.New("physical V6 terminal could not reach the original writer")
	}
	select {
	case ack := <-acks:
		if ctx.Err() == nil && bytes.Equal(ack, terminalCustodyMessage("physical-v6-terminal-stored", terminalCustodyDigest(body))) {
			return nil
		}
	case <-ctx.Done():
	}
	return errors.New("physical V6 terminal was not durably acknowledged by its original writer")
}
