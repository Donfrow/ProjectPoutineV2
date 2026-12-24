package main

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestGenerateNoAnswer(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	ingress, serverPin := testIngress(t, now, voicewire.ServerName)
	var input ingressIdentity
	if err := json.Unmarshal(ingress, &input); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run([]string{"no-answer"}, bytes.NewReader(ingress), &out, now); err != nil {
		t.Fatal(err)
	}
	var result deliveryIdentities
	decoder := json.NewDecoder(&out)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		t.Fatal("invalid private credential bundle")
	}
	group := result.Groups["no-answer"]
	if result.ServerSHA256 != serverPin || len(result.Groups) != 1 || len(group.Identities) != 3 {
		t.Fatal("unexpected no-answer scope or ingress pin")
	}
	root := testPublicCA(t, group.Issuer)
	if len(root.ExtKeyUsage) != 1 || root.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth || len(root.UnknownExtKeyUsage) != 0 {
		t.Fatal("no-answer issuer must be client-auth only")
	}
	ingressRoot := testPublicCAFromIngress(t, input.CA)
	keys := map[string]bool{string(root.RawSubjectPublicKeyInfo): true, string(ingressRoot.RawSubjectPublicKeyInfo): true}
	pins := make(map[string]bool, 3)
	purposes := map[string]string{
		"station":   voicewire.CallbackNoAnswerStationName,
		"recipient": voicewire.CallbackNoAnswerRecipientName,
		"apply":     voicewire.CallbackNoAnswerApplyName,
	}
	for lane, purpose := range purposes {
		identity := group.Identities[lane]
		leaf := testWorkerLeaf(t, identity, purpose, input.CA)
		key := string(leaf.RawSubjectPublicKeyInfo)
		if leaf.Subject.CommonName != purpose || keys[key] || pins[identity.ClientSHA256] {
			t.Fatalf("no-answer %s identity has wrong subject or reused key or leaf", lane)
		}
		keys[key] = true
		pins[identity.ClientSHA256] = true
		if err := verifyLeaf(leaf, root, now, x509.ExtKeyUsageClientAuth); err != nil {
			t.Fatalf("no-answer %s identity did not verify under its client root: %v", lane, err)
		}
		if verifyLeaf(leaf, root, now, x509.ExtKeyUsageServerAuth) == nil ||
			verifyLeaf(leaf, ingressRoot, now, x509.ExtKeyUsageClientAuth) == nil {
			t.Fatalf("no-answer %s identity escaped its client trust scope", lane)
		}
		for otherLane, otherPurpose := range purposes {
			if otherLane != lane && voicewire.CallbackStationLeafHasPurpose(leaf, otherPurpose) {
				t.Fatalf("no-answer %s certificate matched the %s purpose", lane, otherLane)
			}
		}
	}
}

func testPublicCAFromIngress(t *testing.T, input []byte) *x509.Certificate {
	t.Helper()
	der, err := singleCertificate(input)
	if err != nil {
		t.Fatal("cannot parse test ingress certificate")
	}
	root, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal("cannot parse test ingress CA")
	}
	return root
}

func TestRejectsInvalidNoAnswerInput(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	valid, _ := testIngress(t, now, voicewire.ServerName)
	wrongHost, _ := testIngress(t, now, "wrong.projectpoutine-v2.internal")
	var mismatch, supplied ingressIdentity
	if json.Unmarshal(valid, &mismatch) != nil || json.Unmarshal(wrongHost, &supplied) != nil {
		t.Fatal("cannot parse test ingress inputs")
	}
	mismatch.CA = supplied.CA
	wrongRoot, err := json.Marshal(mismatch)
	if err != nil {
		t.Fatal("cannot construct a mismatched ingress fixture")
	}
	for _, check := range []struct {
		name string
		args []string
		in   []byte
		now  time.Time
	}{
		{"wrong ingress host", []string{"no-answer"}, wrongHost, now},
		{"wrong ingress root", []string{"no-answer"}, wrongRoot, now},
		{"expired ingress", []string{"no-answer"}, valid, now.Add(2 * time.Hour)},
		{"unknown input field", []string{"no-answer"}, []byte(`{"ca":"","leaf":"","extra":true}`), now},
		{"trailing input", []string{"no-answer"}, append(append([]byte(nil), valid...), []byte(` {}`)...), now},
		{"extra argument", []string{"no-answer", "extra"}, valid, now},
	} {
		t.Run(check.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := run(check.args, bytes.NewReader(check.in), &out, check.now); err == nil || out.Len() != 0 {
				t.Fatal("invalid no-answer input did not fail before emitting private identities")
			}
		})
	}
}
