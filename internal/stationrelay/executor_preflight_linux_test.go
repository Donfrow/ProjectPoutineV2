package stationrelay

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestRecipientProfilePreflightFencesClaim(t *testing.T) {
	const named = `<?xml version="1.0"?><profile><profile-info><name>voice-callback-guard</name>`
	const ip = `<sip-ip>127.0.0.1</sip-ip>`
	const bind = `<bind-url>sip:mod_sofia@127.0.0.1:5072;maddr=127.0.0.1;transport=udp</bind-url>`
	const end = `</profile-info></profile>`
	const present = named + ip + bind + end
	const another = `<profiles><profile><name>v2</name><type>profile</type><state>RUNNING (0)</state></profile></profiles>`
	const guardListed = `<profiles><profile><name>voice-callback-guard</name><type>profile</type><state>RUNNING (0)</state></profile></profiles>`
	for _, tc := range []struct {
		name, status, listing string
		wrongCore             bool
		faultOnly             bool
		reportFails           bool
		advance               time.Duration
		wantReport            int
		wantClaim             int
	}{
		{name: "exact absence", status: "Invalid Profile!", listing: another, wantReport: 1},
		{name: "report response lost", status: "Invalid Profile!", listing: another, reportFails: true, wantReport: 1},
		{name: "confirmed present", status: present, wantClaim: 1},
		{name: "fault-only healthy profile never claims", status: present, faultOnly: true},
		{name: "fault-only exact absence reports without claim", status: "Invalid Profile!", listing: another, faultOnly: true, wantReport: 1},
		{name: "confirmed with native Latin-1 declaration",
			status: "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>" + present[len("<?xml version=\"1.0\"?>"):], wantClaim: 1},
		{name: "unknown failure", status: "-ERR command not found"},
		{name: "wrong profile", status: `<profile><profile-info><name>other</name></profile-info></profile>`},
		{name: "non-loopback positive", status: named + `<sip-ip>0.0.0.0</sip-ip>` + bind + end},
		{name: "wrong bind positive", status: named + ip + `<bind-url>sip:mod_sofia@127.0.0.1:5060;maddr=127.0.0.1;transport=udp</bind-url>` + end},
		{name: "missing bind positive", status: named + ip + end},
		{name: "duplicated IP positive", status: named + ip + ip + bind + end},
		{name: "lookup refused while exact profile remains", status: "Invalid Profile!", listing: guardListed},
		{name: "truncated profile list", status: "Invalid Profile!", listing: "<profiles>"},
		{name: "no running profile evidence", status: "Invalid Profile!", listing: "<profiles/>"},
		{name: "wrong core after probe", status: "Invalid Profile!", listing: another, wrongCore: true},
		{name: "expired before final core reply", status: "Invalid Profile!", listing: another, advance: 21 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := newExecutorTestInputs()
			in.scope.BrowserLinked = true
			in.scope.WindowedRecipient = true
			in.scope.RecipientParkReceipt = true
			in.scope.PhysicalBridgeMode = "live"
			in.scope.ReportMissingRecipientProfile = true
			in.scope.RequireMissingRecipientProfile = tc.faultOnly
			var reported, claimed int
			in.creds.reportMissingProfile = func(_ context.Context, input voicewire.CallbackPlatformPreflightReport) error {
				reported++
				if input.Attempt != in.scope.Attempt || input.Tenant != in.scope.Tenant || input.SwitchCore != in.scope.SwitchCore ||
					input.Runtime != in.scope.Runtime || input.Request != in.scope.Request || input.Stage != "trunk_lookup_failed" ||
					!input.ObservedAt.Equal(in.now) {
					t.Errorf("fault report changed the exact original attempt or observed clock: %+v", input)
				}
				if tc.reportFails {
					return io.ErrUnexpectedEOF
				}
				return nil
			}
			core := in.scope.SwitchCore
			finalCore := core
			if tc.wrongCore {
				finalCore = otherExecutorUUID
			}
			var elapsed atomic.Int64
			type step struct{ command, response string }
			steps := []step{
				{"global_getvar core_uuid", core},
				{"sofia xmlstatus profile voice-callback-guard", tc.status},
			}
			if tc.status == "Invalid Profile!" {
				steps = append(steps, step{"sofia xmlstatus", tc.listing})
			}
			steps = append(steps, step{"global_getvar core_uuid", finalCore})
			serverDone := make(chan error, 1)
			dial := func(context.Context) (net.Conn, error) {
				client, server := net.Pipe()
				go func() {
					defer server.Close()
					reader := bufio.NewReader(server)
					read := func(want string) error {
						line, err := reader.ReadString('\n')
						if err != nil || line != want+"\n" {
							return fmt.Errorf("unexpected ESL command %q", line)
						}
						line, err = reader.ReadString('\n')
						if err != nil || line != "\n" {
							return errors.New("missing ESL command terminator")
						}
						return nil
					}
					_, _ = io.WriteString(server, "Content-Type: auth/request\n\n")
					if err := read("auth " + in.creds.ESLPassword); err != nil {
						serverDone <- err
						return
					}
					_, _ = io.WriteString(server, "Content-Type: command/reply\nReply-Text: +OK accepted\n\n")
					for index, step := range steps {
						if err := read("api " + step.command); err != nil {
							serverDone <- err
							return
						}
						if index == len(steps)-1 {
							elapsed.Store(int64(tc.advance))
						}
						body := step.response + "\n"
						_, _ = fmt.Fprintf(server, "Content-Type: api/response\nContent-Length: %d\n\n%s", len(body), body)
					}
					serverDone <- nil
				}()
				return client, nil
			}
			err := execute(t.Context(), in.scope, in.creds, func(context.Context, voicewire.CallbackStationClaimV2Response) error {
				t.Fatal("test unexpectedly reached a native mutation")
				return nil
			}, func(context.Context, voicewire.CallbackStationClaimV2Request) (voicewire.CallbackStationClaimV2Response, error) {
				claimed++
				return voicewire.CallbackStationClaimV2Response{}, errors.New("test stops after verifying claim entry")
			}, dial, func() (time.Time, time.Duration) {
				advance := time.Duration(elapsed.Load())
				return in.now.Add(advance), advance
			})
			if err == nil || claimed != tc.wantClaim || reported != tc.wantReport {
				t.Fatalf("preflight outcome: err=%v claims=%d reports=%d", err, claimed, reported)
			}
			if err := <-serverDone; err != nil {
				t.Fatal(err)
			}
		})
	}
}
