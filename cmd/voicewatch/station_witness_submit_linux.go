package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	stationWitnessInputDirectory = "/station-pair-witness"
	stationWitnessInputOwner     = 65532
	stationWitnessInputGroup     = 65532
)

func openStationWitnessDirectory(path string) (int, error) {
	dir, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, errors.New("private station witness inputs are unavailable")
	}
	var info unix.Stat_t
	var filesystem unix.Statfs_t
	if err := unix.Fstat(dir, &info); err != nil || info.Uid != stationWitnessInputOwner || info.Gid != stationWitnessInputGroup ||
		info.Mode&07777 != 02750 || unix.Fstatfs(dir, &filesystem) != nil || filesystem.Flags&unix.ST_RDONLY == 0 {
		unix.Close(dir)
		return -1, errors.New("station witness inputs require a private read-only directory")
	}
	return dir, nil
}

func submitStationWitnessPair(ctx context.Context, pair stationrelay.Pair, out io.Writer) error {
	dir, err := openStationWitnessDirectory(stationWitnessInputDirectory)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	var scope voicewire.CallbackStationPairScope
	body, err := readStationWitnessInput(dir, "scope.json", 1024)
	if err != nil || !wirejson.Decode(body, &scope) || !scope.Valid() {
		return errors.New("invalid station witness observation scope")
	}
	canonical, err := json.Marshal(scope)
	if err != nil || !bytes.Equal(body, canonical) || scope.Tenant != pair.Tenant || scope.Attempt != pair.Attempt ||
		scope.Runtime != pair.Runtime || scope.SwitchCore != pair.Core || scope.AdapterBoot != pair.Generation || pair.Park.Leg != pair.Terminal.Leg {
		return errors.New("station witness observation scope did not match the sealed native pair")
	}
	identity, roots, err := stationWitnessTLS(dir, voicewire.CallbackStationWitnessDNS)
	if err != nil {
		return err
	}
	client, err := voicewire.ConfiguredCallbackWorkerClient(identity, roots, voicewire.CallbackStationWitnessDNS)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	ack, err := voicewire.SubmitCallbackStationPair(ctx, client, voicewire.CallbackStationPair{
		Tenant: pair.Tenant, Attempt: pair.Attempt, Runtime: pair.Runtime, SwitchCore: pair.Core, AdapterBoot: pair.Generation,
		ObservationID: scope.ObservationID, Leg: pair.Park.Leg, CommitAt: pair.CommitAt,
		Park:     voicewire.CallbackStationPairFact{Sequence: pair.Park.Sequence, RawAt: pair.Park.RawAt},
		Terminal: voicewire.CallbackStationPairFact{Sequence: pair.Terminal.Sequence, RawAt: pair.Terminal.RawAt},
	})
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(ack)
}

func stationWitnessTLS(dir int, purpose string) (tls.Certificate, *x509.CertPool, error) {
	ca, err := readStationWitnessInput(dir, "ca.crt", 16<<10)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	cert, err := readStationWitnessInput(dir, "tls.crt", 16<<10)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	key, err := readStationWitnessInput(dir, "tls.key", 16<<10)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	identity, err := tls.X509KeyPair(cert, key)
	if err != nil || len(identity.Certificate) == 0 {
		return tls.Certificate{}, nil, errors.New("station witness TLS identity is unavailable")
	}
	leaf, err := x509.ParseCertificate(identity.Certificate[0])
	if err != nil || !voicewire.CallbackStationLeafHasPurpose(leaf, purpose) {
		return tls.Certificate{}, nil, errors.New("station witness TLS identity has the wrong purpose")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return tls.Certificate{}, nil, errors.New("station witness TLS trust root is unavailable")
	}
	return identity, roots, nil
}

func readStationWitnessInput(dir int, name string, limit int64) ([]byte, error) {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New("station witness input is unavailable")
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil || info.Mode&unix.S_IFMT != unix.S_IFREG ||
		info.Uid != stationWitnessInputOwner || info.Gid != stationWitnessInputGroup || info.Mode&07777 != 0440 ||
		info.Nlink != 1 || info.Size < 1 || info.Size > limit {
		return nil, errors.New("station witness input is not a bounded private file")
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) != info.Size {
		return nil, errors.New("could not safely read station witness input")
	}
	return data, nil
}
