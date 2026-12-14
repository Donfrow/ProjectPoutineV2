package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type qaCallbackRequest struct {
	Attempt, Core, Agent, Recipient string
	Port                            int
	Deadline                        time.Time
}

type qaCallbackFence struct {
	Request qaCallbackRequest
	State   string
}

func qaCallbackAnswered(conn net.Conn, reader *bufio.Reader, leg string) bool {
	if !eslUUID(leg) {
		return false
	}
	if _, err := io.WriteString(conn, "api uuid_dump "+leg+"\n\n"); err != nil {
		return false
	}
	reply, err := readESLFrame(reader)
	if err != nil || reply.contentType != "api/response" {
		return false
	}
	for _, line := range strings.Split(string(reply.body), "\n") {
		if strings.TrimSpace(line) == "Answer-State: answered" {
			return true
		}
	}
	return false
}

func (r qaCallbackRequest) valid() bool {
	return eslUUID(r.Attempt) && eslUUID(r.Core) && eslUUID(r.Agent) && eslUUID(r.Recipient) &&
		r.Agent != r.Recipient && r.Port >= 1024 && r.Port <= 65535 && !r.Deadline.IsZero()
}

func (r qaCallbackRequest) matches(other qaCallbackRequest) bool {
	return r.Attempt == other.Attempt && r.Core == other.Core && r.Agent == other.Agent &&
		r.Recipient == other.Recipient && r.Port == other.Port && r.Deadline.Equal(other.Deadline)
}

func qaReadCallbackFence(directory, attempt string) (qaCallbackFence, error) {
	var fence qaCallbackFence
	if !eslUUID(attempt) {
		return fence, errors.New("invalid callback attempt")
	}
	data, err := os.ReadFile(filepath.Join(directory, attempt+".json"))
	if err != nil {
		return fence, err
	}
	if err := json.Unmarshal(data, &fence); err != nil {
		return fence, err
	}
	if !fence.Request.valid() || fence.Request.Attempt != attempt || (fence.State != "claimed" && fence.State != "cancelled") {
		return fence, errors.New("invalid callback fence")
	}
	return fence, nil
}

// Publish one immutable decision after syncing its contents. A cancel and a
// dispatch compete for the same filename without replacing an earlier winner.
func qaCommitCallbackFence(directory string, fence qaCallbackFence) error {
	file, err := os.CreateTemp(directory, ".callback-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(fence)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Link(file.Name(), filepath.Join(directory, fence.Request.Attempt+".json")); err != nil {
		return err
	}
	dir, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func qaStartCallbackWorker(t *testing.T, ctx context.Context, directory string, request qaCallbackRequest, action string) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	worker := exec.CommandContext(ctx, executable, "-test.run=^TestNativeCallbackWorker$")
	worker.Env = append(os.Environ(), "V2_CALLBACK_WORKER="+action, "V2_CALLBACK_FENCE_DIRECTORY="+directory)
	worker.Stdin = strings.NewReader(string(data))
	worker.Stdout, worker.Stderr = os.Stdout, os.Stderr
	if err := worker.Start(); err != nil {
		t.Fatal(err)
	}
	// Some cases explicitly reap a killed worker. This cleanup also reaps
	// workers on assertion failure while their switch command is pending.
	t.Cleanup(func() {
		if worker.ProcessState == nil {
			_ = worker.Process.Kill()
			_ = worker.Wait()
		}
	})
	return worker
}

func TestNativeCallbackWorker(t *testing.T) {
	action := os.Getenv("V2_CALLBACK_WORKER")
	if os.Getenv("V2_VOICE_CALLBACK_QA") != "1" || action == "" {
		t.Skip("requires the disposable native callback switch and worker command")
	}
	directory := os.Getenv("V2_CALLBACK_FENCE_DIRECTORY")
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	var request qaCallbackRequest
	decoder := json.NewDecoder(io.LimitReader(os.Stdin, 2048))
	decoder.DisallowUnknownFields()
	if directory == "" || !eslValidPassword(password) || decoder.Decode(&request) != nil || !request.valid() {
		t.Fatal("invalid disposable callback worker request")
	}
	alternateGuardRoute := action == "dispatch-alternate-guard" && os.Getenv("V2_VOICE_CALLBACK_GUARD_QA") == "1"
	if action != "dispatch" && action != "cancel" && action != "pause-before-write" && !alternateGuardRoute {
		t.Fatal("invalid disposable callback worker action")
	}
	replay := func() bool {
		prior, err := qaReadCallbackFence(directory, request.Attempt)
		if errors.Is(err, os.ErrNotExist) {
			return false
		}
		if err != nil {
			t.Fatal(err)
		}
		if !prior.Request.matches(request) {
			fmt.Println("callback worker rejected changed request")
			os.Exit(2)
		}
		fmt.Printf("callback worker replay observed %s fence, no command write\n", prior.State)
		return true
	}
	if replay() {
		return
	}
	state := "claimed"
	if action == "cancel" {
		state = "cancelled"
	}
	ctx, cancel := context.WithDeadline(context.Background(), request.Deadline)
	defer cancel()
	if action != "cancel" && ctx.Err() != nil {
		t.Fatal("callback expired before dispatch claim")
	}
	if err := qaCommitCallbackFence(directory, qaCallbackFence{Request: request, State: state}); err != nil {
		if errors.Is(err, os.ErrExist) && replay() {
			return
		}
		t.Fatal(err)
	}
	if action == "cancel" {
		fmt.Println("callback worker committed pre-dispatch cancellation")
		return
	}
	if action == "pause-before-write" {
		<-ctx.Done()
		return
	}
	conn, reader, err := qaESL(ctx, password)
	if err != nil {
		t.Fatalf("callback dispatch claim remains fenced: %v", err)
	}
	defer conn.Close()
	if conn.SetDeadline(request.Deadline) != nil {
		t.Fatal("could not bound callback ESL socket")
	}
	core, err := boundedESLAPI(conn, reader, "global_getvar core_uuid")
	if err != nil || core != request.Core {
		t.Fatal("callback switch boot identity changed")
	}
	marker, err := boundedESLAPI(conn, reader, "uuid_getvar "+request.Agent+" poutine_callback_attempt")
	if err != nil || marker != request.Attempt || !verifySwitchLeg(conn, reader, request.Agent, eslStationID) ||
		!qaCallbackAnswered(conn, reader, request.Agent) || ctx.Err() != nil {
		t.Fatal("callback Agent identity or dispatch deadline changed")
	}
	logConn, logReader, logErr := qaESL(ctx, password)
	if logErr == nil {
		defer logConn.Close()
		logErr = eslCommand(logConn, logReader, "log warning\n\n")
	}
	// The fixture keeps the route fixed and only accepts a numeric loopback
	// port from its local recipient. A native timeout bounds ring and answered park.
	profile := "voice-switch"
	if os.Getenv("V2_VOICE_CALLBACK_GUARD_QA") == "1" {
		if request.Port != 5078 {
			t.Fatal("guarded fixture destination does not match its fixed loopback port")
		}
		if !alternateGuardRoute {
			profile = "voice-callback-guard"
		}
	}
	nativeParkCutoff := request.Deadline.Unix()
	if os.Getenv("V2_VOICE_CALLBACK_BRIDGE_QA") == "1" {
		// The negative bridge case must keep both dialogs alive across the
		// authorization deadline. The disposable recipient still has a park cap.
		nativeParkCutoff = time.Now().Add(8 * time.Second).Unix()
	}
	reply, err := boundedESLAPI(conn, reader, qaCallbackOriginateCommand(request, profile, nativeParkCutoff))
	if fields := strings.Fields(reply); err == nil && len(fields) != 0 {
		fmt.Printf("callback ESL response received (%q)\n", reply)
		if logErr == nil && strings.HasPrefix(reply, "-ERR") && logConn.SetReadDeadline(time.Now().Add(100*time.Millisecond)) == nil {
			for range 8 {
				frame, err := readESLFrame(logReader)
				if err != nil || frame.contentType != "log/data" {
					break
				}
				fmt.Print(string(frame.body))
			}
		}
	} else {
		fmt.Println("callback ESL response unknown; claim retained")
	}
}

func qaCallbackOriginateCommand(request qaCallbackRequest, profile string, nativeParkCutoff int64) string {
	return fmt.Sprintf("originate {origination_uuid=%s,sip_invite_call_id=%s,sip_h_X-Poutine-Callback-Attempt=%s,"+
		"poutine_callback_attempt=%s,poutine_voice_observer=v2-callback-recipient,ignore_early_media=true,"+
		"originate_timeout=3,leg_timeout=3,hangup_after_bridge=true,absolute_codec_string=PCMU,"+
		"poutine_callback_cutoff=%d}sofia/%s/sip:recipient@127.0.0.1:%d 7006 XML voice-callback-qualification",
		request.Recipient, request.Recipient, request.Attempt, request.Attempt, nativeParkCutoff, profile, request.Port)
}
