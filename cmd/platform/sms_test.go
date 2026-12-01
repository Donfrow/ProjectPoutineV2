package main

import (
	"bytes"
	"encoding/hex"
	"testing"
	"time"
)

func TestSMSFixtureSignature(t *testing.T) {
	const binding = "12345678-1234-4321-8765-123456789abc"
	const timestamp = "1760000000"
	const signature = "6e09008afba01c6dd50cef4a2086af8a98a18a480bf4edb6fc2588361b67b809"
	const expectedKey = "7e89ff66fa321ff6e19698da2d733f4d14e9fe6b75bb06b09d83f4b560770554"
	key := smsSigningKey(bytes.Repeat([]byte{0xab}, 32), binding)
	if hex.EncodeToString(key) != expectedKey {
		t.Fatal("per-binding fixture signing key changed")
	}
	path := smsHookPrefix + binding
	body := []byte(`{"text":"local sms"}`)
	now := time.Unix(1760000000, 0)
	if !verifySMSDelivery(key, path, timestamp, signature, body, now) {
		t.Fatal("the reference signature did not verify")
	}
	if verifySMSDelivery(key, path, timestamp, signature, append(bytes.Clone(body), '\n'), now) ||
		verifySMSDelivery(key, path+"/elsewhere", timestamp, signature, body, now) ||
		verifySMSDelivery(key, path, timestamp, signature, body, now.Add(smsClockSkew+time.Second)) ||
		verifySMSDelivery(key, path, timestamp, signature, body, now.Add(-smsClockSkew-time.Second)) {
		t.Fatal("signature accepted a changed target, body or invalid timestamp")
	}
}
