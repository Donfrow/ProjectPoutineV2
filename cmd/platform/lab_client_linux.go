//go:build connectorlab

package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"projectpoutinev2/internal/customapi"
	"projectpoutinev2/internal/routing"
)

const labURL = "https://127.0.0.1:8443"

type labHTTP struct {
	client  *http.Client
	control string
	session *http.Cookie
}
type labFields map[string]any
type labDenied int

func (e labDenied) Error() string { return fmt.Sprintf("access or state refused (%d)", e) }

func (h labHTTP) request(path string, input any, want int, out any) error {
	method := "GET"
	var data []byte
	if input != nil {
		method = "POST"
		var err error
		data, err = json.Marshal(input)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequest(method, labURL+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	if strings.HasPrefix(path, "/lab/") {
		req.Header.Set("X-Lab-Control", h.control)
	} else {
		if h.session != nil {
			req.AddCookie(h.session)
		}
		if method == "POST" {
			req.Header.Set("Origin", labURL)
			req.Header.Set("Content-Type", "application/json")
		}
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		if path == "/api/bench" && (resp.StatusCode == 403 || resp.StatusCode == 409) {
			return labDenied(resp.StatusCode)
		}
		return fmt.Errorf("%s returned %d, expected %d", path, resp.StatusCode, want)
	}
	if cookie, ok := out.(*http.Cookie); ok {
		for _, c := range resp.Cookies() {
			if c.Name == sessionCookie && c.Secure && c.HttpOnly && c.Value != "" {
				*cookie = *c
				return nil
			}
		}
		return errors.New("missing authenticated session")
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

func (h labHTTP) login(t labTenant, role string) (labHTTP, error) {
	var cookie http.Cookie
	err := h.request("/api/login", labFields{"tenant": t.Slug, "email": role + "@example.org", "password": t.Password}, 200, &cookie)
	h.session = &cookie
	return h, err
}
func (h labHTTP) logout() { _ = h.request("/api/logout", labFields{}, 200, nil) }

func (h labHTTP) status(tenants []labTenant, probe bool) (labFields, error) {
	var state struct {
		Instance string
		Ready    bool
	}
	if err := h.request("/lab/status", nil, 200, &state); err != nil {
		return nil, err
	}
	if state.Instance == "" {
		return nil, errors.New("missing service instance")
	}
	result := labFields{"instance": state.Instance, "ready": state.Ready}
	if probe {
		return result, nil
	}
	if err := h.request("/healthz", nil, 204, nil); err != nil {
		return nil, err
	}
	var connectors []string
	for i, t := range tenants {
		admin, err := h.login(t, "admin")
		if err != nil {
			return nil, err
		}
		var states map[string]string
		err = admin.request("/api/admin/connectors", nil, 200, &states)
		admin.logout()
		if err != nil {
			return nil, err
		}
		kind := "customApi"
		if i == 2 {
			kind = "mail"
		}
		if len(states) != 3 || states[kind] == "" || states["whatsapp"] != "not configured" || (i == 2 && states["customApi"] != "not configured") || (i != 2 && states["mail"] != "not configured") {
			return nil, errors.New("invalid tenant connector scope")
		}
		connectors = append(connectors, states[kind])
	}
	result["connectors"] = connectors
	return result, nil
}

func (h labHTTP) signed(t labTenant, data []byte, bad bool, want int) error {
	return h.signedAt(labURL, t, data, bad, want)
}
func (h labHTTP) signedAt(endpoint string, t labTenant, data []byte, bad bool, want int) error {
	path := "/webhooks/custom-api/" + t.ID + "/" + t.Binding
	key, err := hex.DecodeString(t.KeyHex)
	if err != nil || len(key) != 32 {
		return errors.New("invalid lab signing key")
	}
	if bad {
		key[0] ^= 1
	}
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "v1\nPOST\n%s\n%s\nsupport\n", path, t.Account)
	mac.Write(data)
	req, err := http.NewRequest("POST", endpoint+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("X-Custom-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		return fmt.Errorf("webhook returned %d, expected %d", resp.StatusCode, want)
	}
	return nil
}

func (h labHTTP) submit(tenants []labTenant, id string, negative bool) (labFields, error) {
	if !regexp.MustCompile("^[A-Za-z0-9_-]{1,48}$").MatchString(id) {
		return nil, errors.New("invalid delivery ID")
	}
	event := customapi.Event{Kind: "message", ID: id, At: time.Now().Unix(), Customer: "contact-" + id, Text: "hello"}
	if negative {
		// A conflicting batch quarantines only the reserved probe identity.
		event.ID = "probe:" + id
		for _, t := range tenants[:2] {
			env := customapi.Envelope{Version: 1, Recipient: "wrong", Events: []customapi.Event{event}}
			data, _ := json.Marshal(env)
			if err := h.signed(t, data, false, 403); err != nil {
				return nil, err
			}
			env.Recipient = t.Account
			data, _ = json.Marshal(env)
			if err := h.signed(t, data, true, 403); err != nil {
				return nil, err
			}
			other := event
			other.Text = "changed"
			env.Events = append(env.Events, other)
			data, _ = json.Marshal(env)
			if err := h.signed(t, data, false, 409); err != nil {
				return nil, err
			}
		}
		return labFields{"id": id, "rejected": true}, nil
	}
	// Publish both exact envelopes before the first request. A partial send is
	// safely replayable without regenerating its timestamp.
	file := labRoot + "/delivery-" + id + ".json"
	data, err := os.ReadFile(file)
	replay := err == nil
	if errors.Is(err, os.ErrNotExist) {
		var envs []customapi.Envelope
		for _, t := range tenants[:2] {
			envs = append(envs, customapi.Envelope{Version: 1, Recipient: t.Account, Events: []customapi.Event{event}})
		}
		data, err = json.Marshal(envs)
		if err != nil {
			return nil, err
		}
		f, err := os.CreateTemp(labRoot, ".delivery-")
		if err != nil {
			return nil, err
		}
		defer os.Remove(f.Name())
		_, err = f.Write(data)
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if err = os.Link(f.Name(), file); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	var bodies []json.RawMessage
	if json.Unmarshal(data, &bodies) != nil || len(bodies) != 2 {
		return nil, errors.New("invalid delivery record")
	}
	for i, raw := range bodies {
		var env customapi.Envelope
		if json.Unmarshal(raw, &env) != nil || env.Recipient != tenants[i].Account || len(env.Events) != 1 || env.Events[0].ID != id || env.Events[0].At <= time.Now().Unix()-90*86400 {
			return nil, errors.New("invalid or expired delivery")
		}
		if err := h.signed(tenants[i], raw, false, 200); err != nil {
			return nil, err
		}
	}
	return labFields{"id": id, "replay": replay}, nil
}

func (h labHTTP) work(finish, mail bool) (string, error) {
	if err := h.request("/api/admin/connectors", nil, 403, nil); err != nil {
		return "", err
	}
	var state routing.AgentSnapshot
	post := func(action string, input any) error {
		state = routing.AgentSnapshot{}
		return h.request("/api/agent/"+action, input, 200, &state)
	}
	if err := post("availability", labFields{"available": true}); err != nil {
		return "", err
	}
	deadline := time.Now().Add(8 * time.Second)
	for state.Work == nil && !finish && time.Now().Before(deadline) {
		if err := post("next", labFields{}); err != nil {
			return "", err
		}
		if state.Work == nil {
			time.Sleep(200 * time.Millisecond)
		}
	}
	if state.Work == nil {
		if finish {
			return "", nil
		}
		return "", errors.New("no work available")
	}
	id := state.Work.ID
	transition := func(action string) error {
		return post(action, labFields{"id": id, "revision": state.Work.Revision})
	}
	if finish {
		if state.Work.State == "active" {
			if err := transition("wrap"); err != nil {
				return "", err
			}
		}
		if state.Work == nil || state.Work.ID != id || state.Work.State != "wrap_up" {
			return "", errors.New("work not in wrap")
		}
		if err := transition("complete"); err != nil {
			return "", err
		}
		if state.Work != nil {
			return "", errors.New("work not released")
		}
		return id, nil
	}
	route := "/api/agent/connectors/customApi/" + id
	if mail {
		route = "/api/agent/email/" + id
	}
	if state.Work.State == "offered" {
		if err := h.request(route, nil, 404, nil); err != nil {
			return "", err
		}
		if err := transition("accept"); err != nil {
			return "", err
		}
	}
	if state.Work == nil || state.Work.ID != id || state.Work.State != "active" {
		return "", errors.New("work not active")
	}
	var data json.RawMessage
	if err := h.request(route, nil, 200, &data); err != nil {
		return "", err
	}
	if !bytes.Contains(data, []byte("hello")) {
		return "", errors.New("transcript unavailable")
	}
	return id, nil
}

func (h labHTTP) tasks(tenants []labTenant, finish bool) (labFields, error) {
	var tasks []string
	var agents []labHTTP
	for _, t := range tenants[:2] {
		a, err := h.login(t, "agent")
		if err != nil {
			return nil, err
		}
		defer a.logout()
		agents = append(agents, a)
		id, err := a.work(finish, false)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, id)
	}
	if !finish {
		for i, a := range agents {
			if err := a.request("/api/agent/connectors/customApi/"+tasks[1-i], nil, 404, nil); err != nil {
				return nil, err
			}
		}
	}
	return labFields{"tasks": tasks, "finished": finish}, nil
}

func (h labHTTP) reply(t, foreign labTenant, request string, reconcile bool) (labFields, error) {
	if !regexp.MustCompile("^[A-Za-z0-9_-]{1,48}$").MatchString(request) {
		return nil, errors.New("invalid reply ID")
	}
	agent, err := h.login(t, "agent")
	if err != nil {
		return nil, err
	}
	defer agent.logout()
	task, err := agent.work(false, true)
	if err != nil {
		return nil, err
	}
	var reply struct{ MessageID, Status string }
	send := func(id, text string, want int) error {
		var out any
		if want == 200 {
			out = &reply
		}
		return agent.request("/api/agent/email/"+task+"/replies", labFields{"requestId": id, "text": text, "subject": "Help"}, want, out)
	}
	receiptPath := "/api/agent/email/" + task + "/replies/" + request
	lookup := func() error { return agent.request(receiptPath, nil, 200, &reply) }
	if reconcile {
		if err := lookup(); err != nil {
			return nil, err
		}
	} else if err := send(request, "response", 200); err != nil {
		return nil, err
	}
	if reply.MessageID == "" || (reply.Status != "unknown" && reply.Status != "sent") {
		return nil, errors.New("unexpected reply state")
	}
	other, err := h.login(foreign, "agent")
	if err != nil {
		return nil, err
	}
	defer other.logout()
	if err := other.request(receiptPath, nil, 404, nil); err != nil {
		return nil, err
	}
	prior := reply
	if err := lookup(); err != nil || prior != reply {
		return nil, errors.New("read-only receipt disagrees with saved delivery")
	}
	messageID := reply.MessageID
	if reply.Status == "unknown" {
		if !reconcile {
			if err := send(request, "changed", 409); err != nil {
				return nil, err
			}
			if err := send(strings.Repeat("x", 49), "another", 409); err != nil {
				return nil, err
			}
		}
		if reconcile {
			// Replaying a confirmed receipt must be safe if its acknowledgement was lost.
			for _, recipient := range []string{"other@example.org", "sender@example.org", "sender@example.org"} {
				code := 409
				if recipient == "sender@example.org" {
					code = 204
				}
				if err := h.request("/lab/reconcile", labFields{"messageId": messageID, "recipient": recipient}, code, nil); err != nil {
					return nil, err
				}
			}
			if err := lookup(); err != nil {
				return nil, err
			}
			if reply.Status != "sent" || reply.MessageID != messageID {
				return nil, errors.New("receipt verification failed")
			}
		}
	}
	return labFields{"task": task, "status": reply.Status, "messageHash": fmt.Sprintf("%x", sha256.Sum256([]byte(messageID)))}, nil
}

func labClient(c labConfig, args []string) error {
	invalid := errors.New("invalid lab command")
	if len(args) == 0 || len(c.Tenants) != 3 {
		return invalid
	}
	action := args[0]
	delivery := action == "submit" || action == "reject" || action == "mail" || action == "reconcile"
	if delivery && len(args) != 2 || !delivery && len(args) != 1 && !(benchEnabled && action == "work" && len(args) >= 4 && len(args) <= 10) {
		return invalid
	}
	pem, err := os.ReadFile(labRoot + "/ca.pem")
	if err != nil {
		return err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return errors.New("missing service certificate")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}
	defer transport.CloseIdleConnections()
	h := labHTTP{control: c.Control, client: &http.Client{Timeout: 12 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	var result labFields
	switch action {
	case "work":
		return benchCall(h, c, args[1:])
	case "probe", "status":
		result, err = h.status(c.Tenants, action == "probe")
	case "stop":
		err = h.request("/lab/stop", labFields{}, 204, nil)
		result = labFields{"stopped": true}
	case "submit", "reject":
		result, err = h.submit(c.Tenants, args[1], action == "reject")
	case "accept", "finish":
		result, err = h.tasks(c.Tenants, action == "finish")
	case "mail", "reconcile":
		result, err = h.reply(c.Tenants[2], c.Tenants[1], args[1], action == "reconcile")
	default:
		return invalid
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
