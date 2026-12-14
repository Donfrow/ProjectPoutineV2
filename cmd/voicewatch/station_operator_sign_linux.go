package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/voicewire"
)

var errStationOperatorSigning = errors.New("callback Station operator plan signing failed")

func runStationOperatorSigner(in io.Reader, out io.Writer) error {
	if os.Geteuid() != stationEnrollmentLauncherUID || os.Getegid() != stationWitnessInputGroup {
		return errStationOperatorSigning
	}
	dir, err := openStationWitnessDirectory(stationEnrollmentTLSPath)
	if err != nil {
		return errStationOperatorSigning
	}
	identity, _, err := stationWitnessTLS(dir, voicewire.CallbackStationEnrollmentName)
	unix.Close(dir)
	if err != nil {
		return errStationOperatorSigning
	}
	// This command signs one caller-pinned canonical plan with the mounted enrollment key.
	// The installed operator independently verifies the offered attempt before accepting it.
	return signStationOperatorPlan(in, out, identity, os.Getenv("V2_CALLBACK_STATION_UNSIGNED_PLAN_SHA256"), time.Now())
}

func signStationOperatorPlan(in io.Reader, out io.Writer, identity tls.Certificate, pin string, now time.Time) error {
	if !observerPassword.MatchString(pin) || len(identity.Certificate) != 1 {
		return errStationOperatorSigning
	}
	body, err := io.ReadAll(io.LimitReader(in, voicewire.CallbackStationOperatorPlanMaxBytes+1))
	if err != nil || len(body) > voicewire.CallbackStationOperatorPlanMaxBytes {
		return errStationOperatorSigning
	}
	bodyDigest := sha256.Sum256(body)
	if hex.EncodeToString(bodyDigest[:]) != pin {
		return errStationOperatorSigning
	}
	plan, err := voicewire.DecodeCallbackStationOperatorPlan(body)
	if err != nil {
		return errStationOperatorSigning
	}
	certDER := identity.Certificate[0]
	leaf, err := x509.ParseCertificate(certDER)
	if err != nil || leaf.IsCA || now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) ||
		!voicewire.CallbackStationLeafHasPurpose(leaf, voicewire.CallbackStationEnrollmentName) ||
		len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth || len(leaf.UnknownExtKeyUsage) != 0 {
		return errStationOperatorSigning
	}
	certDigest := sha256.Sum256(certDER)
	signer, keyOK := identity.PrivateKey.(*rsa.PrivateKey)
	public, certOK := leaf.PublicKey.(*rsa.PublicKey)
	if !keyOK || !certOK || !public.Equal(&signer.PublicKey) || hex.EncodeToString(certDigest[:]) != plan.LauncherLeaf {
		return errStationOperatorSigning
	}
	digest := sha256.Sum256(append([]byte(voicewire.CallbackStationOperatorPlanDomain), body...))
	signature, err := signer.Sign(rand.Reader, digest[:], crypto.SHA256)
	if err != nil {
		return errStationOperatorSigning
	}
	return json.NewEncoder(out).Encode(struct {
		Certificate []byte `json:"certificate"`
		Signature   []byte `json:"signature"`
	}{certDER, signature})
}
