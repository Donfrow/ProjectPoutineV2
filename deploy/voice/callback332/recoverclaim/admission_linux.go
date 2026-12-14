package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"projectpoutinev2/internal/stationrelay"
)

const admissionChecked = "STATION_CLAIM_ORIGINAL_ADMISSION_VERIFIED"

func verifyOriginalAdmission(ctx context.Context, target recoveryTarget) error {
	if os.Geteuid() != 65532 || os.Getegid() != 65532 || !target.admitted {
		return errors.New("admitted recovery requires the exact relay identity")
	}
	const dir = "/station-recipient-admission-plan/input"
	size := 621
	scopeHash := "d318a8624b63ddc1b614faaa6b01f8424b92a4ab7db66eefff2e53ee5a4036ef"
	receiptHash := "2f6cc99cbc417699899734994b1abb6494ccebf42451372a52331eec361b38fa"
	effectiveDeadline := "2026-12-14T00:39:42.75706Z"
	nativeCommit := int64(1797208782751432)
	if target.bridgedFixture {
		size = 622
		scopeHash = "03f34ed14ec79085aca3735aeb48284d4849ba7f79749fc197c9f513e79de8f2"
		receiptHash = "99d94f0360972bd42e1089b45f4fa8c40a0caa32d06f01ee1fcc50fb78f59660"
		effectiveDeadline = "2026-12-14T01:08:45.149138Z"
		nativeCommit = 1797210524827422
	}
	if target.reciprocalFixture {
		size = 622
		scopeHash = "14f979f00433f7c8967b2d777e3e3e7b8702e77ce8550180423913fee6c33ffc"
		receiptHash = "f0459e0727201d767e5e3537c82841ddfaa061ffafba1cd3533280fa049a3b76"
		effectiveDeadline = "2026-12-14T01:56:08.633851Z"
		nativeCommit = 1797213368378647
	}
	body, err := privateFileWithDirectoryMode(dir, "scope.json", 02750, 0440, size)
	if err != nil || !pinnedHash(body, scopeHash) {
		return errors.New("the original admitted scope changed")
	}
	public, err := privateFileWithDirectoryMode(dir, "public-key", 02750, 0440, 64)
	if err != nil || !pinnedHash(public, "472f882f48eab8dfdb0794320801cd690d3e2ebf30b3c613536a3c4eb1e77ab5") {
		return errors.New("the original admission signer changed")
	}
	var scope stationrelay.RecipientAdmissionScope
	pins := target.pins
	if json.Unmarshal(body, &scope) != nil || !scope.Valid() || scope.SwitchCore != pins["core"] ||
		scope.Runtime != pins["runtime"] || scope.AdapterBoot != pins["boot"] || scope.Attempt != pins["attempt"] ||
		scope.CapabilityDigest != pins["tokenDigest"] || scope.Station != target.terminalLeg || scope.Recipient != target.recipientLeg ||
		scope.OriginalDeadline.Format(time.RFC3339Nano) != target.planDeadline ||
		scope.EffectiveDeadline.Format(time.RFC3339Nano) != effectiveDeadline || string(public) != scope.ReceiptPublicKey {
		return errors.New("invalid exact admission and transfer identity")
	}
	canonical, err := json.Marshal(scope)
	if err != nil || !bytes.Equal(canonical, body) {
		return errors.New("noncanonical exact admission scope")
	}
	receipt, err := stationrelay.ReadRecipientParkAdmissionEvidence(ctx, scope)
	if err != nil || receipt.NativeCommitUs != nativeCommit {
		return errors.New("original cryptographic native admission did not verify")
	}
	canonical, err = json.Marshal(receipt)
	if err != nil || !pinnedHash(append(canonical, '\n'), receiptHash) {
		return errors.New("original signed admission receipt changed")
	}
	return nil
}
