package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"time"
	"unicode/utf8"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/sms"
	"projectpoutinev2/internal/wirejson"
)

const (
	smsHookPrefix = "/api/local/sms/"
	smsBodyLimit  = 8 << 10
	smsClockSkew  = 5 * time.Minute
)

var (
	smsTimestamp = regexp.MustCompile(`^[1-9][0-9]{9}$`)
	smsSignature = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func smsSigningKey(root []byte, binding string) []byte {
	mac := hmac.New(sha256.New, root)
	mac.Write([]byte("projectpoutine-v2/sms-fixture-key/v1\x00" + binding))
	return mac.Sum(nil)
}

func verifySMSDelivery(key []byte, path, timestamp, signature string, body []byte, now time.Time) bool {
	if !smsTimestamp.MatchString(timestamp) || !smsSignature.MatchString(signature) {
		return false
	}
	seconds, _ := strconv.ParseInt(timestamp, 10, 64)
	age := now.Sub(time.Unix(seconds, 0))
	if age < -smsClockSkew || age > smsClockSkew {
		return false
	}
	signed, _ := hex.DecodeString(signature)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("sms-fixture/v1\nPOST\n" + path + "\n" + timestamp + "\n"))
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), signed)
}

func (app *application) smsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/sms/bindings", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		bindings, err := app.sms.Bindings(r.Context(), s.TenantID)
		smsResult(w, http.StatusOK, map[string]any{"bindings": bindings}, err)
	}))
	mux.HandleFunc("POST /api/admin/sms/bindings", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var input struct {
			Queue        string `json:"queueId"`
			Account      string `json:"account"`
			Destination  string `json:"destination"`
			AllowReplies bool   `json:"allowReplies"`
		}
		if !decode(w, r, &input) {
			return
		}
		binding, err := app.sms.Create(r.Context(), s.TenantID, s.UserID, input.Queue, input.Account, input.Destination, input.AllowReplies)
		if err != nil {
			smsResult(w, 0, nil, err)
			return
		}
		write(w, http.StatusCreated, map[string]any{
			"binding": binding, "path": smsHookPrefix + binding.ID,
			"signingKey": hex.EncodeToString(smsSigningKey(app.smsKey, binding.ID)),
		})
	}))
	mux.HandleFunc("POST "+smsHookPrefix+"{bindingId}", app.acceptSMS)
	mux.HandleFunc("GET /api/agent/sms/{interactionId}", app.authorized("agent", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		view, err := app.sms.ReadAssigned(r.Context(), s.TenantID, s.UserID, r.PathValue("interactionId"))
		smsResult(w, http.StatusOK, view, err)
	}))
	mux.HandleFunc("POST /api/agent/sms/{interactionId}/replies", app.authorized("agent", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var input struct {
			RequestID string `json:"requestId"`
			Revision  int64  `json:"revision"`
			Text      string `json:"text"`
		}
		if !decodeBounded(w, r, &input, smsBodyLimit) {
			return
		}
		reply, err := app.sms.SendReply(r.Context(), s.TenantID, s.UserID, r.PathValue("interactionId"), input.RequestID, input.Revision, input.Text)
		smsResult(w, http.StatusAccepted, reply, err)
	}))
}

func (app *application) acceptSMS(w http.ResponseWriter, r *http.Request) {
	binding := r.PathValue("bindingId")
	path := smsHookPrefix + binding
	if !ids(binding) || r.URL.EscapedPath() != path || r.URL.ForceQuery || r.URL.RawQuery != "" {
		smsError(w, http.StatusNotFound, "this local SMS binding is unavailable")
		return
	}
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "application/json" {
		smsError(w, http.StatusUnsupportedMediaType, "send a JSON SMS fixture")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, smsBodyLimit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			smsError(w, http.StatusRequestEntityTooLarge, "the SMS fixture is too large")
		} else {
			smsError(w, http.StatusBadRequest, "the SMS fixture could not be read")
		}
		return
	}
	timestamps := r.Header.Values("X-Poutine-Timestamp")
	signatures := r.Header.Values("X-Poutine-Signature")
	if len(timestamps) != 1 || len(signatures) != 1 ||
		!verifySMSDelivery(smsSigningKey(app.smsKey, binding), path, timestamps[0], signatures[0], body, time.Now()) {
		smsError(w, http.StatusUnauthorized, "the SMS fixture signature is invalid or expired")
		return
	}
	var delivery sms.Delivery
	if !utf8.Valid(body) || !wirejson.Decode(body, &delivery) {
		smsError(w, http.StatusUnprocessableEntity, "check the SMS fixture fields")
		return
	}
	receipt, err := app.sms.Accept(r.Context(), binding, delivery)
	smsResult(w, http.StatusAccepted, receipt, err)
}

func smsError(w http.ResponseWriter, status int, message string) {
	write(w, status, map[string]string{"error": message})
}

func smsResult(w http.ResponseWriter, status int, value any, err error) {
	switch {
	case err == nil:
		write(w, status, value)
	case errors.Is(err, sms.ErrInput):
		smsError(w, http.StatusUnprocessableEntity, "check the synthetic account, destination and SMS input")
	case errors.Is(err, sms.ErrNotFound):
		smsError(w, http.StatusNotFound, "this local SMS binding, queue or interaction is unavailable")
	case errors.Is(err, sms.ErrConflict):
		smsError(w, http.StatusConflict, "this local SMS request conflicts with a saved record")
	case errors.Is(err, sms.ErrLimit):
		smsError(w, http.StatusTooManyRequests, "this tenant has reached its local SMS fixture limit")
	default:
		smsError(w, http.StatusServiceUnavailable, "local SMS is temporarily unavailable")
	}
}
