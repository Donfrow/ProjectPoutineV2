package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
	"golang.org/x/net/websocket"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/workspacewire"
)

// An event only requests a scoped refresh. Payloads, permissions and current
// reservations always come from the existing ticketed snapshot endpoint.
type workspaceStreams struct {
	file     string
	mu       sync.Mutex
	ready    bool
	count    int
	watchers map[string]map[chan struct{}]bool
}

func newWorkspaceStreams(file string) *workspaceStreams {
	return &workspaceStreams{file: file, watchers: make(map[string]map[chan struct{}]bool)}
}

var errStream = errors.New("workspace stream unavailable")

// Project a dedicated 32-byte Kubernetes Secret as a directory, not subPath.
// Read it at issue, consumption and renewal so key rotation also drains peers.
func (h *workspaceStreams) key() ([]byte, error) {
	file, err := os.Open(h.file)
	if err != nil {
		return nil, errStream
	}
	defer file.Close()
	key, err := io.ReadAll(io.LimitReader(file, 33))
	if err != nil || len(key) != 32 || [32]byte(key) == [32]byte{} {
		return nil, errStream
	}
	return key, nil
}

func streamCipher(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func streamAudience(s identity.Session, token string) []byte {
	sum := sha256.Sum256([]byte(workspacewire.Protocol + "\x00" + s.Role + "\x00" + s.TenantID + "\x00" + s.UserID + "\x00" + token))
	return sum[:]
}

func (app *application) streamTicket(w http.ResponseWriter, r *http.Request, s identity.Session) {
	h := app.streams
	h.mu.Lock()
	ready := h.ready
	h.mu.Unlock()
	key, err := h.key()
	if !ready || err != nil {
		writeError(w, errStream)
		return
	}
	seal, err := streamCipher(key)
	if err != nil {
		writeError(w, errStream)
		return
	}
	token := tokenFrom(r)
	ticket, err := app.identity.IssueUpdate(r.Context(), s, token, "")
	if err != nil {
		updateError(w, err)
		return
	}
	// A sealed stream ticket cannot be used as an HTTP snapshot ticket.
	proof := seal.Seal(nil, nil, []byte(ticket), streamAudience(s, token))
	write(w, 200, workspaceTicket{base64.RawURLEncoding.EncodeToString(proof), s.TenantID, s.UserID})
}

func streamTopic(s identity.Session) string {
	topic := sha256.Sum256([]byte(s.TenantID + ":" + s.UserID))
	return hex.EncodeToString(topic[:])
}

func (h *workspaceStreams) subscribe(topic string) (chan struct{}, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	group := h.watchers[topic]
	if !h.ready || h.count >= 128 || len(group) >= 4 {
		return nil, nil
	}
	if group == nil {
		group = map[chan struct{}]bool{}
		h.watchers[topic] = group
	}
	ch := make(chan struct{}, 1)
	group[ch] = true
	h.count++
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(group, ch)
		if len(group) == 0 {
			delete(h.watchers, topic)
		}
		h.count--
	}
}

func (h *workspaceStreams) listen(ctx context.Context, db *sql.DB) {
	for ctx.Err() == nil {
		h.listenOnce(ctx, db)
		if ctx.Err() != nil {
			return
		}
		log.Print("workspace change listener interrupted, reconnecting")
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (h *workspaceStreams) listenOnce(ctx context.Context, db *sql.DB) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return
	}
	defer conn.Close()
	// Reserve only one connection per gateway. Discard it after LISTEN so a
	// normal routing transaction can never inherit a subscription.
	_ = conn.Raw(func(raw any) error {
		pg, ok := raw.(*stdlib.Conn)
		if !ok {
			return driver.ErrBadConn
		}
		c := pg.Conn()
		var installed bool
		if err := c.QueryRow(ctx, `SELECT count(*)=4 FROM pg_trigger t JOIN pg_class c ON t.tgrelid=c.oid
			JOIN pg_namespace n ON c.relnamespace=n.oid
			WHERE t.tgname='workspace_changes' AND t.tgenabled='O'
			AND (n.nspname,c.relname) IN (('v2_routing','interactions'),('v2_routing','agent_state'),
			 ('v2_routing','queue_members'),('v2_operations','supervisor_queues'))`).Scan(&installed); err != nil || !installed {
			return driver.ErrBadConn
		}
		if _, err := c.Exec(ctx, "LISTEN v2_workspace_changes"); err != nil {
			return driver.ErrBadConn
		}
		h.mu.Lock()
		h.ready = true
		h.mu.Unlock()
		defer func() {
			h.mu.Lock()
			h.ready = false
			for _, group := range h.watchers {
				for ch, active := range group {
					if active {
						close(ch)
						group[ch] = false
					}
				}
			}
			h.mu.Unlock()
		}()
		for {
			event, err := c.WaitForNotification(ctx)
			if err != nil {
				return driver.ErrBadConn
			}
			h.mu.Lock()
			for ch, active := range h.watchers[event.Payload] {
				if !active {
					continue
				}
				select {
				case ch <- struct{}{}:
				default:
				}
			}
			h.mu.Unlock()
		}
	})
}

func (app *application) workspaceUpgrade(role string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		proof, ok := workspacewire.Upgrade(r, app.origin)
		_, canUpgrade := w.(http.Hijacker)
		if !ok || !canUpgrade || len(r.CookiesNamed(sessionCookie)) != 1 {
			writeError(w, errAccess)
			return
		}
		h := app.streams
		token := tokenFrom(r)
		handshake, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		s, err := app.identity.Session(handshake, token)
		if err != nil {
			writeError(w, err)
			return
		}
		if s.Role != role {
			writeError(w, errAccess)
			return
		}
		key, err := h.key()
		if err != nil {
			writeError(w, errStream)
			return
		}
		seal, err := streamCipher(key)
		if err != nil {
			writeError(w, errStream)
			return
		}
		wire, _ := base64.RawURLEncoding.Strict().DecodeString(proof)
		id, err := seal.Open(nil, nil, wire, streamAudience(s, token))
		if err != nil {
			writeError(w, errAccess)
			return
		}
		ch, leave := h.subscribe(streamTopic(s))
		if ch == nil {
			writeError(w, errBusy)
			return
		}
		defer leave()
		if err := app.identity.RedeemUpdate(handshake, s, token, "", string(id)); err != nil {
			updateError(w, err)
			return
		}
		cancel()
		// Negotiate a constant protocol. Remove credentials before the library
		// sees this request. Hijacked connections have their own deadlines.
		r.Header.Set("Sec-WebSocket-Protocol", workspacewire.Protocol)
		r.Header.Del("Cookie")
		ws := websocket.Server{Handler: func(conn *websocket.Conn) {
			app.runStream(conn, s, token, key, ch)
		}}
		ws.ServeHTTP(w, r)
	}
}

func (app *application) runStream(conn *websocket.Conn, s identity.Session, token string, key []byte, ch <-chan struct{}) {
	// This is a server-push stream. Any client application message is invalid.
	conn.MaxPayloadBytes = 128
	done := make(chan struct{})
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Minute))
	go func() {
		defer close(done)
		var discard string
		_ = websocket.Message.Receive(conn, &discard)
	}()
	defer func() { _ = conn.SetDeadline(time.Now()); _ = conn.Close(); <-done }()
	heartbeat := time.NewTicker(5 * time.Second)
	defer heartbeat.Stop()
	last := time.Now()
	kind := "refresh"
	for seq := uint64(1); ; seq++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		current, err := app.identity.Session(ctx, token)
		cancel()
		next, keyErr := app.streams.key()
		if err != nil || keyErr != nil || [32]byte(next) != [32]byte(key) || current.UserID != s.UserID || current.TenantID != s.TenantID || current.Role != s.Role {
			return
		}
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		if err := websocket.JSON.Send(conn, struct {
			Type     string `json:"type"`
			Revision uint64 `json:"revision"`
		}{kind, seq}); err != nil {
			return
		}
		if kind == "refresh" {
			last = time.Now()
		}
		select {
		case <-done:
			return
		case _, open := <-ch:
			if !open {
				return
			}
			// Collapse a burst to one outstanding invalidation per browser.
			select {
			case <-done:
				return
			case <-time.After(250 * time.Millisecond):
			}
			kind = "refresh"
		case <-heartbeat.C:
			kind = "heartbeat"
			if time.Since(last) >= 10*time.Second {
				kind = "refresh"
			}
		}
	}
}
