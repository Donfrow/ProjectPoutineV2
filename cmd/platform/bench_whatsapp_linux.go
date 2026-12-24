//go:build connectorlab && workbench

package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"projectpoutinev2/internal/identity"
	wa "projectpoutinev2/internal/whatsapp"
)

func benchWhatsApp(app *application, r *http.Request, s identity.Session, t labTenant, args []string) (any, error) {
	deny := wa.ErrUnavailable
	if len(args) != 2 || s.TenantID != t.ID {
		return nil, deny
	}
	action, id := args[0], args[1]
	ctx := r.Context()
	session, err := app.identity.Session(ctx, tokenFrom(r))
	if err != nil || session != s || !app.router.ConnectorQueue(ctx, t.ID, t.Queue) {
		return nil, deny
	}
	b := wa.Binding{Tenant: t.ID, Connection: caseUUID(t.ID + "/wa"), Business: "123", Phone: "456"}
	dir := filepath.Join(labRoot, "wa", t.ID)
	if os.MkdirAll(dir, 0700) != nil {
		return nil, deny
	}
	secret := fmt.Sprintf("%x", sha256.Sum256([]byte("wa:"+t.KeyHex)))
	f, err := wa.Open(dir, b, secret, fmt.Sprintf("%x", sha256.Sum256([]byte("verify:"+secret))), time.Now)
	if err != nil {
		return nil, deny
	}
	defer f.Close()
	hook := httptest.NewTLSServer(f)
	defer hook.Close()
	sender := fmt.Sprint(newSender(id))
	raw, _ := json.Marshal([]string{t.ID, b.Connection, sender, id})
	task := fmt.Sprintf("%x", sha256.Sum256(raw))
	post := func(phone, field, item, key string, want int) bool {
		body := fmt.Sprintf(`{"object":"whatsapp_business_account","entry":[{"id":"123","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"%s"},"%s":[%s]}}]}]}`, phone, field, item)
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write([]byte(body))
		req, e := http.NewRequestWithContext(ctx, "POST", hook.URL, strings.NewReader(body))
		if e != nil {
			return false
		}
		req.Header.Set("X-Hub-Signature-256", fmt.Sprintf("sha256=%x", mac.Sum(nil)))
		res, e := hook.Client().Do(req)
		if e != nil {
			return false
		}
		defer res.Body.Close()
		return res.StatusCode == want
	}
	if s.Role == "admin" && (action == "intake" || action == "stop") {
		file := filepath.Join(dir, "time-"+task)
		data, e := os.ReadFile(file)
		if os.IsNotExist(e) && action == "intake" {
			data = []byte(fmt.Sprint(time.Now().Unix()))
			e = os.WriteFile(file, data, 0600)
		}
		if e != nil {
			return nil, deny
		}
		message := func(suffix, kind, text string) string {
			return fmt.Sprintf(`{"id":%q,"from":%q,"timestamp":"%s","type":%q,"text":{"body":%q}}`, id+suffix, sender, data, kind, text)
		}
		if action == "intake" {
			msg := message("", "text", "hello")
			if !post("456", "messages", msg, "bad", 403) || !post("999", "messages", msg, secret, 403) || !post("456", "messages", msg, secret, 200) || !post("456", "messages", msg, secret, 200) || !post("456", "messages", message(":image", "image", "private"), secret, 200) {
				return nil, deny
			}
			if !post("456", "messages", message(":check", "text", "a"), secret, 200) || !post("456", "messages", message(":check", "text", "b"), secret, 409) {
				return nil, deny
			}
		} else if !post("456", "messages", message(":stop", "text", "STOP"), secret, 200) {
			return nil, deny
		}
		for i := 0; i < 4; i++ {
			x, e := f.DispatchOne(ctx, app.router, t.Queue)
			if e != nil {
				return nil, e
			}
			if x == "" {
				break
			}
		}
		item, _, e := app.router.ConnectorWork(ctx, t.ID, t.Queue, "whatsapp", task, false)
		if e != nil {
			return nil, e
		}
		return map[string]any{"task": item.ID, "action": action}, nil
	}
	if s.Role != "agent" || s.UserID != t.Agent || (action != "reply" && action != "finish") {
		return nil, deny
	}
	item, _, e := app.router.ConnectorWork(ctx, t.ID, t.Queue, "whatsapp", task, false)
	if e != nil {
		return nil, e
	}
	st, e := app.router.SetAvailable(ctx, t.ID, t.Agent, true)
	if e != nil {
		return nil, e
	}
	if st.Work == nil {
		st, e = app.router.Next(ctx, t.ID, t.Agent)
	}
	if e != nil || st.Work == nil || st.Work.ID != item.ID {
		return nil, deny
	}
	if st.Work.State == "offered" {
		st, e = app.router.Transition(ctx, t.ID, t.Agent, item.ID, "accept", st.Work.Revision)
	}
	if e != nil || st.Work == nil || st.Work.State != "active" {
		return nil, deny
	}
	lines, e := f.Transcript(ctx, app.router, t.Queue, item.ID, t.Agent)
	if e != nil || !strings.Contains(strings.Join(lines, "|"), "Unsupported") || !strings.Contains(strings.Join(lines, "|"), "hello") {
		return nil, deny
	}
	var calls atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body map[string]string
		if r.URL.Path != "/456/messages" || json.NewDecoder(r.Body).Decode(&body) != nil || body["to"] != sender || body["request_id"] != "reply:"+id {
			w.WriteHeader(400)
			return
		}
		fmt.Fprintf(w, `{"id":"out:%s"}`, id)
	}))
	defer peer.Close()
	x := wa.Access{Tenant: t.ID, Connection: b.Connection, Task: task, User: t.Agent, Session: caseUUID(tokenFrom(r)), Generation: strconv.FormatInt(st.Work.Revision, 10)}
	a := wa.Agent{Fixture: f, Endpoint: peer.Listener.Addr().(*net.TCPAddr), Resolve: func(input wa.Access) (wa.Assignment, error) {
		cur, e := app.identity.Session(ctx, tokenFrom(r))
		if e != nil || cur != s || input != x || !app.router.ConnectorAssigned(ctx, t.ID, t.Queue, "whatsapp", task, item.ID, t.Agent) {
			return wa.Assignment{}, deny
		}
		return wa.Assignment{Access: x, State: "Active"}, nil
	}}
	send := func(prefix, kind string) (wa.Send, error) {
		return a.Reply(ctx, x, wa.Request{ID: prefix + ":" + id, Kind: kind, Text: "ok"})
	}
	if action == "finish" {
		if !strings.Contains(strings.Join(lines, "|"), "STOP") {
			return nil, deny
		}
		if _, e := send("blocked", "text"); e != wa.ErrUnavailable || calls.Load() != 0 {
			return nil, deny
		}
		for _, op := range []string{"wrap", "complete"} {
			st, e = app.router.Transition(ctx, t.ID, t.Agent, item.ID, op, st.Work.Revision)
			if e != nil {
				return nil, e
			}
		}
		if f.CloseTask(task) != nil {
			return nil, deny
		}
		return map[string]any{"task": item.ID, "stopped": true, "completed": true}, nil
	}
	for _, kind := range []string{"image", "template"} {
		if _, e := send(kind, kind); e != wa.ErrUnavailable {
			return nil, deny
		}
	}
	first, e := send("reply", "text")
	if e != nil || first.State != "accepted" {
		return nil, deny
	}
	for _, status := range []string{"delivered", "sent"} {
		msg := fmt.Sprintf(`{"id":"out:%s","recipient_id":"%s","status":"%s","timestamp":"%d"}`, id, sender, status, time.Now().Unix())
		if !post("456", "statuses", msg, secret, 200) {
			return nil, deny
		}
	}
	final, e := send("reply", "text")
	if e != nil || final.State != "delivered" || calls.Load() != 1 {
		return nil, deny
	}
	return map[string]any{"task": item.ID, "delivery": final.State, "sends": calls.Load()}, nil
}
func newSender(id string) string {
	h := sha256.Sum256([]byte(id))
	return fmt.Sprintf("99%03d%03d%03d%03d%03d%03d%03d%03d", h[0], h[1], h[2], h[3], h[4], h[5], h[6], h[7])
}
