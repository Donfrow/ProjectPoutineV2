package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	voicemailCaptureDir      = "/voice-capture"
	voicemailRecordingBudget = 3250 * time.Millisecond
	voicemailDeliveryGrace   = 1200 * time.Millisecond
)

func capturePath(operation string) string { return voicemailCaptureDir + "/" + operation + ".PCMU" }

func createCapture(root *os.Root, operation string) (os.FileInfo, error) {
	if !eslUUID(operation) {
		return nil, errors.New("invalid voicemail capture identity")
	}
	name := operation + ".PCMU"
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o660)
	if err != nil {
		return nil, err
	}
	err = file.Chmod(0o660)
	info, statErr := file.Stat()
	closeErr := file.Close()
	if err = errors.Join(err, statErr, closeErr); err != nil {
		_ = root.Remove(name)
		return nil, err
	}
	return info, nil
}

func loadCapture(root *os.Root, operation string, expected os.FileInfo) ([]byte, error) {
	if !eslUUID(operation) || expected == nil {
		return nil, errors.New("missing exact voicemail capture identity")
	}
	name := operation + ".PCMU"
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(expected, info) || info.Mode().Perm() != 0o660 ||
		info.Size() < voicewire.MinVoicemailPCMU || info.Size() > voicewire.MaxVoicemailPCMU {
		return nil, errors.New("invalid bounded voicemail capture")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("voicemail file identity changed")
	}
	raw, err := io.ReadAll(io.LimitReader(file, voicewire.MaxVoicemailPCMU+1))
	if err != nil || int64(len(raw)) != info.Size() {
		clear(raw)
		return nil, errors.New("voicemail capture size changed")
	}
	return raw, nil
}

func removeCapture(root *os.Root, operation string, expected os.FileInfo) error {
	if !eslUUID(operation) || expected == nil {
		return nil
	}
	name := operation + ".PCMU"
	info, err := root.Lstat(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && info.Mode().IsRegular() && os.SameFile(expected, info) {
		return root.Remove(name)
	}
	return nil
}

func clearPastCaptures(dir string) error {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	folder, err := root.Open(".")
	if err != nil {
		return err
	}
	defer folder.Close()
	for {
		entries, err := folder.ReadDir(128)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			operation, ok := strings.CutSuffix(entry.Name(), ".PCMU")
			if !ok || !eslUUID(operation) || !entry.Type().IsRegular() {
				continue
			}
			info, err := entry.Info()
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			if err := removeCapture(root, operation, info); err != nil {
				return err
			}
		}
	}
}

func (s *deliverySpool) discardCaptureFiles() error {
	if len(s.captureFiles) == 0 {
		return nil
	}
	root, err := os.OpenRoot(voicemailCaptureDir)
	if err != nil {
		return err
	}
	defer root.Close()
	for operation, identity := range s.captureFiles {
		if err := removeCapture(root, operation, identity); err != nil {
			return err
		}
		delete(s.captureFiles, operation)
	}
	return nil
}

func (s *deliverySpool) recordVoicemail(ctx context.Context, conn net.Conn, reader *bufio.Reader, command voicewire.WorkflowCommand) error {
	message := "uuid_broadcast " + command.Caller + " 'record::" + capturePath(command.Operation) + " 2' aleg"
	return writeSwitchEffect(ctx, conn, reader, message, func(write func() error) error {
		return s.dispatchWorkflow(command, time.Now(), func() error {
			root, err := os.OpenRoot(voicemailCaptureDir)
			if err != nil {
				return err
			}
			defer root.Close()
			info, err := createCapture(root, command.Operation)
			if err != nil {
				return err
			}
			if err := markWorkflowOperation(ctx, conn, reader, command, false); err != nil ||
				time.Until(command.Deadline) < voicemailRecordingBudget {
				_ = removeCapture(root, command.Operation, info)
				return errors.New("voicemail capture is no longer authorized")
			}
			if s.captureFiles == nil {
				s.captureFiles = make(map[string]os.FileInfo)
			}
			s.captureFiles[command.Operation] = info
			return write()
		})
	})
}

func (s *deliverySpool) observeVoicemail(event observationEvent, now time.Time) error {
	for i, dispatch := range s.state.WorkflowDispatches {
		c := dispatch.Command
		if c.Kind != "voicemail" || dispatch.Proven || c.Observation != s.state.Active.Observation ||
			c.Core != event.CoreID || c.Caller != event.LegID || s.captureFiles[c.Operation] == nil {
			continue
		}
		at := event.At.UTC()
		switch {
		case event.Kind == "hangup" && dispatch.CallerEnded == nil:
			dispatch.CallerEnded = &at
		case event.Kind == "voicemail_start" && c.Operation == event.WorkflowMarker && dispatch.CaptureStart == nil &&
			s.parkedWorkflowCaller(c, now) && !at.After(c.Deadline):
			dispatch.CaptureStart = &at
		case event.Kind == "voicemail_stop" && c.Operation == event.WorkflowMarker && dispatch.CaptureStart != nil &&
			dispatch.CaptureStop == nil && !at.Before(*dispatch.CaptureStart) && !at.After(c.Deadline) &&
			at.Sub(*dispatch.CaptureStart) <= 3*time.Second &&
			(dispatch.CallerEnded != nil && !at.After(*dispatch.CallerEnded) || s.parkedWorkflowCaller(c, now)):
			dispatch.CaptureStop = &at
		default:
			continue
		}
		next := s.state
		next.WorkflowDispatches = slices.Clone(next.WorkflowDispatches)
		next.WorkflowDispatches[i] = dispatch
		return s.persist(next)
	}
	return nil
}

func (s *deliverySpool) nextVoicemail(now time.Time) (workflowDispatch, string, os.FileInfo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Active != nil {
		for _, d := range s.state.WorkflowDispatches {
			c := d.Command
			if c.Kind == "voicemail" && c.Observation == s.state.Active.Observation && !d.Proven && s.captureFiles[c.Operation] != nil &&
				(d.CaptureStop != nil || !now.Before(c.Deadline.Add(voicemailDeliveryGrace))) {
				return d, s.state.Active.Binding, s.captureFiles[c.Operation], true
			}
		}
	}
	return workflowDispatch{}, "", nil, false
}

func (s *deliverySpool) settleVoicemail(operation string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, d := range s.state.WorkflowDispatches {
		if d.Command.Operation != operation || d.Proven {
			continue
		}
		next := s.state
		next.WorkflowDispatches = slices.Clone(next.WorkflowDispatches)
		next.WorkflowDispatches[i].Proven = true
		if err := s.persist(next); err != nil {
			return err
		}
		delete(s.captureFiles, operation)
		return nil
	}
	return nil
}

func (s *deliverySpool) sendVoicemail(ctx context.Context, client *http.Client, now time.Time) error {
	d, binding, info, ready := s.nextVoicemail(now)
	if !ready {
		return nil
	}
	root, err := os.OpenRoot(voicemailCaptureDir)
	if err != nil {
		return nil
	}
	defer root.Close()
	c := d.Command
	if d.CaptureStop != nil && (d.CallerEnded == nil || !d.CaptureStop.After(*d.CallerEnded)) &&
		now.Before(c.Deadline.Add(voicemailDeliveryGrace)) {
		raw, err := loadCapture(root, c.Operation, info)
		if err == nil {
			defer clear(raw)
			upload := voicewire.VoicemailUpload{Binding: binding, Observation: c.Observation, Core: c.Core,
				Caller: c.Caller, Operation: c.Operation, At: *d.CaptureStop, PCMU: raw}
			if !deliverVoicemail(ctx, client, upload) {
				return nil
			}
		}
	}
	if err := s.settleVoicemail(c.Operation); err != nil {
		return err
	}
	if err := removeCapture(root, c.Operation, info); err != nil {
		return errors.New("settled voicemail scratch could not be removed")
	}
	return nil
}

func deliverVoicemail(ctx context.Context, client *http.Client, upload voicewire.VoicemailUpload) bool {
	if !upload.Valid() {
		return false
	}
	payload, err := json.Marshal(upload)
	if err != nil {
		return false
	}
	defer clear(payload)
	url := "https://" + net.JoinHostPort(voicewire.ServerName, deliveryPort) + voicewire.VoicemailUploadPath
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return false
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	var receipt struct {
		Outcome string `json:"outcome"`
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 513))
	return err == nil && len(body) <= 512 && response.StatusCode == http.StatusOK && wirejson.Decode(body, &receipt) &&
		(receipt.Outcome == "accepted" || receipt.Outcome == "retired" || receipt.Outcome == "conflict")
}
