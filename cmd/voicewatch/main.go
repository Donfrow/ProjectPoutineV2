package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"syscall"
	"time"
)

const observationDirectory = "/voice-observations"

var observerPassword = regexp.MustCompile(`^[a-f0-9]{64}$`)

func main() {
	if err := command(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func command(args []string) error {
	const usage = "voicewatch accepts run, snapshot, health, delivery-status, prepare-journal-rollback, station-execute, station-retire-manual-generation, " +
		"station-relay, station-witness, station-witness-submit, station-relay-park, station-witness-park, station-witness-park-submit, " +
		"station-recipient-eligibility, station-relay-terminal-custody, station-terminal-custody, station-terminal-custody-inspect, " +
		"station-relay-terminal-custody-park, station-terminal-custody-park, station-witness-terminal-custody-submit, " +
		"station-terminal-custody-continue, station-relay-terminal-custody-continue, station-witness-terminal-custody-continue, " +
		"station-relay-terminal-custody-transfer, station-request-physical-custody-transfer, station-terminal-custody-recipient, " +
		"station-relay-terminal-custody-recipient, station-execute-physical-admission, station-execute-physical-admission-no-answer, station-request-physical-recipient-transfer, " +
		"station-recipient-admission-read, station-recipient-admission-broker, station-recipient-admission-inspect, station-recipient-admission-public-key, " +
		"station-recipient-admission-read-park, station-recipient-admission-broker-park, station-recipient-admission-inspect-park, " +
		"station-recipient-admission-read-bridge-media, station-recipient-admission-read-ringing, " +
		"station-recipient-park-proof-submit, station-recipient-park-proof-replay, " +
		"station-physical-bridge-grant, station-physical-end, station-physical-connected-end, station-dispatch-physical-end, " +
		"station-physical-connected, station-physical-connected-confirm-replay, station-enroll-callback, station-enroll-callback-pinned, station-sign-operator-plan, station-project-physical-wrap, " +
		"station-witness-physical-pickup-native, station-project-physical-pickup, " +
		"station-witness-terminal-pair-submit, station-witness-terminal-pair-replay, " +
		"station-witness-no-answer-station, station-witness-no-answer-recipient, station-witness-no-answer-recipient-gated, station-apply-no-answer, " +
		"station-terminal-custody-recipient-proof or station-relay-terminal-custody-recipient-proof"
	action := "run"
	if len(args) > 1 {
		return errors.New(usage)
	}
	if len(args) == 1 {
		action = args[0]
	}
	switch action {
	case "private-executor":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runPrivateExecutor(ctx)
	case "callback-witness":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runCallbackWitness(ctx)
	case "callback-native":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runCallbackNative(ctx)
	case "voicemail-return-pickup", "voicemail-return-no-answer":
		return serveReturnFixture(action == "voicemail-return-pickup")
	case "run":
		password := os.Getenv("ESL_PASSWORD")
		if !observerPassword.MatchString(password) {
			return errors.New("voice observer credential is unavailable")
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		binding := os.Getenv("VOICE_BINDING_GENERATION")
		address := os.Getenv("VOICE_INGRESS_ADDRESS")
		var ingress *http.Client
		if binding != "" || address != "" {
			if binding != "" && !eslUUID(binding) {
				return errors.New("invalid V2 voice binding generation")
			}
			var err error
			ingress, err = clientForVoiceIngress(address, deliveryTLSDir)
			if err != nil {
				return err
			}
			defer ingress.CloseIdleConnections()
		}
		return runObserver(ctx, observationDirectory, password, binding, ingress, os.Getenv("VOICE_MEDIA_ENABLED") == "true")
	case "snapshot":
		state, err := readJournal(observationDirectory)
		if err != nil {
			return errors.New("voice observation journal is unavailable")
		}
		return json.NewEncoder(os.Stdout).Encode(state)
	case "health":
		state, err := readJournal(observationDirectory)
		if err != nil || !state.healthy(time.Now()) || !hasObservationWriter(observationDirectory) {
			return errors.New("voice observer is not ready")
		}
		return nil
	case "delivery-status":
		spool, err := loadDeliverySpool(observationDirectory)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(struct {
			Enabled      bool       `json:"enabled"`
			MediaEnabled bool       `json:"mediaEnabled"`
			Observing    bool       `json:"observing"`
			Pending      int        `json:"pending"`
			LastOutcome  string     `json:"lastOutcome,omitempty"`
			LastPressure *time.Time `json:"lastPressure,omitempty"`
		}{os.Getenv("VOICE_BINDING_GENERATION") != "", os.Getenv("VOICE_MEDIA_ENABLED") == "true", spool.state.Active != nil,
			len(spool.state.Pending), spool.state.LastOutcome, spool.state.LastPressure})
	case "prepare-journal-rollback":
		return prepareJournalRollback(observationDirectory)
	case "station-enroll-callback":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runStationEnrollment(ctx, os.Stdout)
	case "station-enroll-callback-pinned":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runPinnedStationEnrollment(ctx, os.Stdout)
	case "station-sign-operator-plan":
		return runStationOperatorSigner(os.Stdin, os.Stdout)
	case "station-project-physical-wrap":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runStationPhysicalWrap(ctx, os.Stdout)
	case "station-project-physical-pickup":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runStationPhysicalPickupProject(ctx, os.Stdout)
	case "station-execute", "station-retire-manual-generation", "station-relay", "station-witness", "station-witness-submit", "station-relay-park", "station-witness-park",
		"station-witness-park-submit", "station-recipient-eligibility", "station-relay-terminal-custody", "station-terminal-custody", "station-terminal-custody-inspect",
		"station-relay-terminal-custody-park", "station-terminal-custody-park", "station-witness-terminal-custody-submit",
		"station-terminal-custody-continue", "station-relay-terminal-custody-continue", "station-witness-terminal-custody-continue",
		"station-relay-terminal-custody-transfer", "station-request-physical-custody-transfer", "station-terminal-custody-recipient",
		"station-relay-terminal-custody-recipient", "station-execute-physical-admission", "station-execute-physical-admission-no-answer", "station-request-physical-recipient-transfer",
		"station-recipient-admission-read", "station-recipient-admission-broker", "station-recipient-admission-inspect", "station-recipient-admission-public-key",
		"station-recipient-admission-read-park", "station-recipient-admission-broker-park", "station-recipient-admission-inspect-park",
		"station-recipient-admission-read-bridge-media", "station-recipient-admission-read-ringing",
		"station-recipient-park-proof-submit", "station-recipient-park-proof-replay",
		"station-physical-bridge-grant", "station-physical-end", "station-physical-connected-end", "station-dispatch-physical-end",
		"station-physical-connected", "station-physical-connected-confirm-replay",
		"station-witness-physical-pickup-native",
		"station-witness-terminal-pair-submit", "station-witness-terminal-pair-replay",
		"station-witness-no-answer-station", "station-witness-no-answer-recipient", "station-witness-no-answer-recipient-gated", "station-apply-no-answer",
		"station-terminal-custody-recipient-proof", "station-relay-terminal-custody-recipient-proof":
		return commandStationRelay(action)
	default:
		return errors.New(usage)
	}
}

func runObserver(ctx context.Context, dir, password, binding string, ingress *http.Client, mediaEnabled bool) (result error) {
	lock, err := acquireObservationWriter(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	state, err := readJournal(dir)
	if errors.Is(err, os.ErrNotExist) {
		state = newJournal()
	} else if err != nil {
		return errors.New("voice observation journal cannot be read safely")
	}
	if err := os.Remove(filepath.Join(dir, journalStagingName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("voice observation journal staging file is unavailable")
	}
	if err := os.Remove(filepath.Join(dir, deliveryStagingName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("voice delivery spool staging file is unavailable")
	}
	state.disconnect()
	if err := state.persist(dir); err != nil {
		return errors.New("voice observation journal cannot be committed")
	}

	spool, err := loadDeliverySpool(dir)
	if err != nil {
		return err
	}
	if err := spool.retire(time.Now()); err != nil {
		return err
	}
	if err := clearPastCaptures(voicemailCaptureDir); err != nil {
		return errors.New("previous observer voicemail scratch could not be removed")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if ingress != nil {
		drained := make(chan error, 2)
		workers := 1
		go func() {
			drained <- spool.drain(ctx, ingress)
			cancel()
		}()
		if binding != "" {
			if mediaEnabled {
				workers++
				go func() { spool.returnWorker(ctx, ingress, password); drained <- nil }()
			}
			workers++
			go func() {
				drained <- spool.commandWorker(ctx, ingress, password, mediaEnabled)
				cancel()
			}()
		}
		defer func() {
			cancel()
			for range workers {
				if err := <-drained; result == nil {
					result = err
				}
			}
		}()
	}
	for ctx.Err() == nil {
		var persistenceFailure error
		var deliveryFailure error
		var core string
		persist := func() error {
			persistenceFailure = state.persist(dir)
			return persistenceFailure
		}
		// The ESL implementation returns after a closed connection or a
		// callback error. Detailed transport content never reaches logs.
		_ = streamESL(ctx, password, func() error {
			state.listen(time.Now())
			if binding != "" {
				deliveryFailure = spool.open(binding, time.Now())
				if deliveryFailure != nil {
					return deliveryFailure
				}
			}
			return persist()
		}, func(event observationEvent) error {
			now := time.Now()
			if binding != "" && core != "" && core != event.CoreID {
				deliveryFailure = spool.retire(now)
				if deliveryFailure != nil {
					return deliveryFailure
				}
			}
			core = event.CoreID
			if event.Admission {
				if binding == "" {
					return nil
				}
				if !mediaEnabled && event.Kind != "park" && event.Kind != "hangup" && event.Kind != "workflow_effect" &&
					event.Kind != "voicemail_start" && event.Kind != "voicemail_stop" {
					return nil
				}
				deliveryFailure = spool.open(binding, now)
				if deliveryFailure != nil {
					return deliveryFailure
				}
				deliveryFailure = spool.observe(event, now)
				return deliveryFailure
			}
			changed, err := state.observe(event, now)
			if err != nil || !changed {
				return err
			}
			return persist()
		})
		if persistenceFailure != nil || (state.disconnect() && state.persist(dir) != nil) {
			return errors.New("voice observation journal cannot be committed")
		}
		if deliveryFailure != nil {
			return deliveryFailure
		}
		if err := spool.retire(time.Now()); err != nil {
			return err
		}
		if ctx.Err() != nil {
			break
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
		timer.Stop()
	}
	return nil
}
