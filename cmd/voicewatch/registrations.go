package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

// OPC-6. Keep the poll separate from call events, dispatches and the durable
// journal. A failed poll is not evidence of absence. Never retry a stale poll.
func (s *deliverySpool) registrationWorker(ctx context.Context, client *http.Client, password string) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.pollRegistrations(ctx, client, password)
		}
	}
}

func (s *deliverySpool) registrationScope() (binding, observation string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.state.Active; a != nil && !s.stopped {
		return a.Binding, a.Observation
	}
	return "", ""
}

func (s *deliverySpool) pollRegistrations(parent context.Context, client *http.Client, password string) {
	binding, observation := s.registrationScope()
	if binding == "" || observation == "" {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	var body []byte
	_ = withSwitchControl(ctx, password, time.Now().Add(time.Second), func(_ context.Context, c net.Conn, reader *bufio.Reader) error {
		body = registrationReport(c, reader, binding, observation, time.Now().UTC().Truncate(time.Microsecond))
		return nil
	})
	if b, o := s.registrationScope(); body == nil || b != binding || o != observation {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+net.JoinHostPort(voicewire.ServerName, deliveryPort)+voicewire.RegistrationsPath, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if res, err := client.Do(req); err == nil {
		res.Body.Close()
	}
}

// Only the fixed, read-only command may cross the local ESL connection.
// Parse the pinned mod_commands JSON projection. In particular, zero rows
// have an explicit row_count but no rows key. Reject truncated lists,
// duplicate addresses and invalid expirations before sending anything.
func registrationReport(c io.Writer, reader *bufio.Reader, binding, observation string, at time.Time) []byte {
	if _, err := io.WriteString(c, "api show registrations as json\n\n"); err != nil {
		return nil
	}
	f, err := readESLFrame(reader)
	if err != nil || f.contentType != "api/response" {
		return nil
	}
	var frame struct {
		Count *int            `json:"row_count"`
		Rows  json.RawMessage `json:"rows"`
	}
	if !wirejson.Decode(f.body, &frame) || frame.Count == nil || *frame.Count < 0 || *frame.Count > voicewire.MaxRegistrations {
		return nil
	}
	var rows []map[string]string
	if frame.Rows != nil && (json.Unmarshal(frame.Rows, &rows) != nil || rows == nil) {
		return nil
	}
	if len(rows) != *frame.Count {
		return nil
	}
	snapshot := voicewire.Registrations{Binding: binding, Observation: observation, At: at, Rows: make([]voicewire.Registration, 0, len(rows))}
	for _, r := range rows {
		expires, err := strconv.ParseInt(r["expires"], 10, 64)
		if err != nil || !eslDigits(r["expires"]) {
			return nil
		}
		snapshot.Rows = append(snapshot.Rows, voicewire.Registration{Number: r["reg_user"], Realm: strings.ToLower(r["realm"]), Expires: expires})
	}
	if !snapshot.Valid() {
		return nil
	}
	body, _ := json.Marshal(snapshot)
	return body
}
