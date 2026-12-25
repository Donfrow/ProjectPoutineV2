package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"time"
	_ "time/tzdata"

	"projectpoutinev2/internal/servicehealth"
	"projectpoutinev2/internal/wirejson"
	"projectpoutinev2/internal/workflow"
)

const maxBody = 256 << 10

func main() {
	server := &http.Server{
		Addr:              ":8080",
		Handler:           routes(),
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      8 * time.Second,
		IdleTimeout:       15 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	if err := servicehealth.Serve("workflow", func(ctx context.Context) bool {
		return ctx.Err() == nil
	}, server, server.ListenAndServe); err != nil {
		log.Fatal(err)
	}
}

func routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /v1/workflows/catalog", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, workflow.Catalog())
	})
	slots := make(chan struct{}, 8)
	mux.HandleFunc("POST /v1/workflows/validate", func(w http.ResponseWriter, r *http.Request) {
		if !admit(w, slots) {
			return
		}
		defer func() { <-slots }()
		var graph workflow.Graph
		if !readJSON(w, r, &graph) {
			return
		}
		if issues := workflow.Validate(graph); len(issues) > 0 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"status": "invalid_graph", "issues": issues})
			return
		}
		digest, err := workflow.Digest(graph)
		if err != nil {
			problem(w, http.StatusUnprocessableEntity, "invalid_graph")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "structurally_valid", "revision": graph.Revision, "digest": digest})
	})
	mux.HandleFunc("POST /v1/workflows/preview", func(w http.ResponseWriter, r *http.Request) {
		if !admit(w, slots) {
			return
		}
		defer func() { <-slots }()
		var input workflow.PreviewInput
		if !readJSON(w, r, &input) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		result := workflow.Preview(ctx, input)
		status := http.StatusOK
		switch result.Status {
		case "invalid_graph", "invalid_input":
			status = http.StatusUnprocessableEntity
		case "revision_mismatch":
			status = http.StatusConflict
		case "canceled":
			status = http.StatusRequestTimeout
		}
		writeJSON(w, status, result)
	})
	return mux
}

func admit(w http.ResponseWriter, slots chan<- struct{}) bool {
	select {
	case slots <- struct{}{}:
		return true
	default:
		w.Header().Set("Retry-After", "1")
		problem(w, http.StatusTooManyRequests, "busy")
		return false
	}
}

func readJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		problem(w, http.StatusUnsupportedMediaType, "json_required")
		return false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		problem(w, http.StatusRequestEntityTooLarge, "body_limit")
		return false
	}
	if err != nil || !wirejson.Decode(body, target) {
		problem(w, http.StatusBadRequest, "invalid_json")
		return false
	}
	return true
}

func problem(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"status": code})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
