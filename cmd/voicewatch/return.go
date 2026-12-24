package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	vm "projectpoutinev2/internal/voicemailreturn"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

func returnRPC(ctx context.Context, c *http.Client, e vm.Exchange) (p vm.Permit) {
	if !e.Valid() {
		return
	}
	body, _ := json.Marshal(e)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+net.JoinHostPort(voicewire.ServerName, deliveryPort)+vm.Path, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
	if err != nil {
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 1025))
	if err != nil || len(data) > 1024 || !wirejson.Decode(data, &p) {
		return vm.Permit{}
	}
	return
}

func (s *deliverySpool) returnWorker(ctx context.Context, client *http.Client, password string) {
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.mu.Lock()
			var e vm.Exchange
			if a := s.state.Active; a != nil {
				e.Binding, e.Observation = a.Binding, a.Observation
			}
			s.mu.Unlock()
			if !e.Valid() {
				continue
			}
			p := returnRPC(ctx, client, e)
			if p.ValidDial(time.Now()) {
				runReturn(ctx, client, password, e, p)
			}
		}
	}
}

// A fixed loopback fixture routes by the archive's immutable call identity.
// No phone number, URI, port or SIP headers are supplied by the workspace.
func returnDial(p vm.Permit, now time.Time) string {
	if !p.ValidDial(now) {
		return ""
	}
	return fmt.Sprintf("originate {origination_uuid=%s,sip_invite_call_id=%s,poutine_return_attempt=%s,poutine_voice_observer=v2-voicemail-return,ignore_early_media=true,originate_timeout=2,leg_timeout=2,park_timeout=6:ALLOTTED_TIMEOUT,hangup_after_bridge=true,absolute_codec_string=PCMU}sofia/voice-switch/sip:recipient-%s@127.0.0.1:5091 &park()", p.RecipientLeg, p.RecipientLeg, p.Attempt, p.Recipient)
}

func runReturn(ctx context.Context, client *http.Client, password string, e vm.Exchange, p vm.Permit) {
	e.Attempt, e.RecipientLeg = p.Attempt, p.RecipientLeg
	report := func(result string) vm.Permit {
		e.Result = result
		r := returnRPC(ctx, client, e)
		if r.Attempt != p.Attempt || r.RecipientLeg != p.RecipientLeg || r.Recipient != p.Recipient {
			return vm.Permit{}
		}
		return r
	}
	// A blocking originate runs on a separate ESL connection, never on the
	// observation stream or the hold/end command loop.
	var result string
	_ = withSwitchControlUntil(ctx, password, p.Deadline, func(_ context.Context, conn net.Conn, reader *bufio.Reader) error {
		dial := returnDial(p, time.Now())
		if dial == "" || conn.SetDeadline(p.Deadline) != nil {
			return nil
		}
		result, _ = boundedESLAPI(conn, reader, dial)
		return nil
	})
	if result == "-ERR NO_ANSWER" || result == "-ERR NO_USER_RESPONSE" || result == "-ERR USER_BUSY" || result == "-ERR CALL_REJECTED" {
		report("no_answer")
		return
	}
	if result == "+OK "+p.RecipientLeg && time.Now().Before(p.Deadline) {
		r := report("waiting")
		if r.State == "waiting" && r.Deadline.Before(time.Now().Add(6*time.Second)) {
			_ = withSwitchControl(ctx, password, r.Deadline, func(_ context.Context, c net.Conn, b *bufio.Reader) error {
				if returnRecipient(c, b, p) {
					_, _ = boundedESLAPI(c, b, "uuid_broadcast "+p.RecipientLeg+" playback::"+workflowTone+" aleg")
				}
				return nil
			})
			for r.State == "waiting" && time.Now().Before(r.Deadline) && ctx.Err() == nil {
				time.Sleep(120 * time.Millisecond)
				r = report("poll")
			}
			if r.State == "joining" && voicewire.IsUUID(r.Station) && r.Station != p.RecipientLeg && r.Deadline.After(time.Now()) {
				e.Station = r.Station
				confirmed := false
				_ = withSwitchControl(ctx, password, r.Deadline, func(sub context.Context, c net.Conn, b *bufio.Reader) error {
					if !returnRecipient(c, b, p) || !verifySwitchLeg(c, b, r.Station, eslStationID) {
						return nil
					}
					if !time.Now().Before(r.Deadline) {
						return nil
					}
					reply, err := boundedESLAPI(c, b, "uuid_bridge "+p.RecipientLeg+" "+r.Station)
					if err != nil || !strings.HasPrefix(reply, "+OK") {
						return nil
					}
					for sub.Err() == nil {
						a, err := boundedESLAPI(c, b, "uuid_getvar "+p.RecipientLeg+" bridge_uuid")
						if err != nil {
							return nil
						}
						z, err := boundedESLAPI(c, b, "uuid_getvar "+r.Station+" bridge_uuid")
						if err != nil {
							return nil
						}
						if a == r.Station && z == p.RecipientLeg {
							confirmed = true
							return nil
						}
						time.Sleep(35 * time.Millisecond)
					}
					return nil
				})
				if confirmed {
					report("connected")
					return
				}
			}
		}
	}
	// Ambiguous writes remain fenced. An independent read of every issued
	// leg after the dial window may settle the attempt, never authorize redial.
	r := report("unknown")
	if r.State != "unknown" || r.Station != "" && !voicewire.IsUUID(r.Station) {
		return
	}
	e.Station = r.Station
	select {
	case <-ctx.Done():
		return
	case <-time.After(time.Until(p.Deadline.Add(6 * time.Second))):
	}
	_ = withSwitchControl(ctx, password, time.Now().Add(time.Second), func(_ context.Context, c net.Conn, b *bufio.Reader) error {
		for _, leg := range []string{p.RecipientLeg, e.Station} {
			if leg != "" {
				if v, err := boundedESLAPI(c, b, "uuid_exists "+leg); err != nil || v != "false" {
					return nil
				}
			}
		}
		report("drained")
		return nil
	})
}

func returnRecipient(c net.Conn, b *bufio.Reader, p vm.Permit) bool {
	if !verifySwitchLeg(c, b, p.RecipientLeg, "v2-voicemail-return") {
		return false
	}
	marker, err := boundedESLAPI(c, b, "uuid_getvar "+p.RecipientLeg+" poutine_return_attempt")
	return err == nil && marker == p.Attempt
}
