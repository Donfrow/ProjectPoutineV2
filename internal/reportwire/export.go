// Package reportwire owns the public HTTP contract shared by both
// report-export proxies. No credentials or report values are logged.
package reportwire

import (
	"bytes"
	"encoding/csv"
	"io"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"projectpoutinev2/internal/wirejson"
)

const (
	Path        = "/api/reporting/exports"
	ContentType = "text/csv; charset=utf-8"
	Disposition = `attachment; filename="queue-report.csv"`
	MaxCSVBytes = 256 << 10
)

var ticket = regexp.MustCompile(`^[A-Z2-7]{26}$`)

// MatchesViewer protects a report tab if another sign-in replaces its cookie.
// Headers are optional assertions for the current session, never credentials.
func MatchesViewer(h http.Header, tenant, user string) bool {
	tenants, users := h.Values("X-Report-Tenant"), h.Values("X-Report-User")
	if len(tenants) == 0 && len(users) == 0 {
		return true
	}
	return tenant != "" && user != "" && slices.Equal(tenants, []string{tenant}) && slices.Equal(users, []string{user})
}

// ValidRequest rejects partial, conditional or speculative downloads before
// a one-use ticket can be claimed. Session and Origin checks stay at ingress.
func ValidRequest(r *http.Request) bool {
	u := r.URL
	if u.RawPath != "" || u.EscapedPath() != u.Path || u.RawQuery != "" || u.ForceQuery {
		return false
	}
	for _, key := range []string{"Range", "If-Range", "If-Match", "If-None-Match", "If-Modified-Since", "If-Unmodified-Since", "Purpose", "Sec-Purpose"} {
		if len(r.Header.Values(key)) != 0 {
			return false
		}
	}
	if r.Method == http.MethodPost && u.Path == Path {
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		return err == nil && media == "application/json" && len(r.Header.Values("Content-Type")) == 1
	}
	id, ok := strings.CutPrefix(u.Path, Path+"/")
	return r.Method == http.MethodGet && r.ContentLength == 0 && len(r.TransferEncoding) == 0 && ok && ticket.MatchString(id)
}

// Prepare keeps the shared, connection-limited transport. A non-rewindable
// empty reader sends no data for GET and makes the consuming request ineligible
// for net/http's automatic retries on reused connections.
func Prepare(out *http.Request) {
	out.Header.Set("Accept-Encoding", "identity")
	out.GetBody = nil
	if out.Method == http.MethodGet {
		out.Body = io.NopCloser(bytes.NewReader(nil))
	}
}

func CSVHeader(daily bool) []string {
	fields := []string{"Metric version", "Time zone", "From UTC inclusive", "To UTC exclusive", "Snapshot UTC", "Scope", "Queue", "Entered", "Completed", "Visits", "Transfer arrivals", "Transfer outs", "Accepted legs", "Reviewed segments by end", "Submitted evaluations", "Mean submitted score"}
	if daily {
		fields = append(fields, "Local date", "Abandoned")
	}
	return fields
}

// Validate the complete attachment before committing success headers. CSV
// readers enforce a constant column count, even for quoted queue labels.
func validCSV(body []byte) bool {
	if !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 || !bytes.HasSuffix(body, []byte("\r\n")) {
		return false
	}
	reader := csv.NewReader(bytes.NewReader(body))
	header, err := reader.Read()
	daily := slices.Equal(header, CSVHeader(true))
	if err != nil || !daily && !slices.Equal(header, CSVHeader(false)) {
		return false
	}
	total, err := reader.Read()
	if err != nil || total[5] != "Tenant" {
		return false
	}
	queues, days := 0, 0
	for row := total; ; {
		// Formula-like labels must have been escaped by the exporter.
		for _, cell := range row {
			if strings.TrimLeft(cell, " \t\r\n") != cell || len(cell) > 0 && strings.ContainsRune("=+-@", rune(cell[0])) {
				return false
			}
		}
		row, err = reader.Read()
		if err == io.EOF {
			return !daily || days > 0
		}
		if err != nil || !slices.Equal(total[:5], row[:5]) {
			return false
		}
		switch row[5] {
		case "Queue":
			queues++
		case "Day":
			if !daily || row[16] == "" {
				return false
			}
			days++
		default:
			return false
		}
		if queues > 200 || days > 31 {
			return false
		}
	}
}

// CopyResponse only writes after validating the entire bounded upstream
// response. The caller owns closing its body and handling a false return.
func CopyResponse(w http.ResponseWriter, method string, res *http.Response) bool {
	h := res.Header
	status := res.StatusCode
	download := method == http.MethodGet && status == http.StatusOK
	limit := int64(4096)
	media, cache := "application/json", "no-store"
	if download {
		limit = MaxCSVBytes
		media, cache = ContentType, "private, no-store"
		if !slices.Equal(h.Values("Content-Disposition"), []string{Disposition}) {
			return false
		}
	} else if len(h.Values("Content-Disposition")) > 0 {
		return false
	}
	if len(h.Values("Location")) != 0 || len(h.Values("Content-Range")) != 0 || len(h.Values("Content-Encoding")) != 0 ||
		!slices.Equal(h.Values("Content-Type"), []string{media}) || !slices.Equal(h.Values("Cache-Control"), []string{cache}) || res.ContentLength > limit {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || int64(len(body)) > limit || res.ContentLength > 0 && res.ContentLength != int64(len(body)) {
		return false
	}
	switch {
	case download:
		if !validCSV(body) {
			return false
		}
		w.Header().Set("Content-Disposition", Disposition)
	case method == http.MethodPost && status == http.StatusCreated:
		var result struct {
			ID string `json:"id"`
		}
		if !wirejson.Decode(body, &result) || !ticket.MatchString(result.ID) {
			return false
		}
	case status >= 400 && status < 500:
		var result struct {
			Error string `json:"error"`
		}
		if !wirejson.Decode(body, &result) || result.Error == "" {
			return false
		}
		if status == http.StatusTooManyRequests {
			if n, err := strconv.ParseUint(h.Get("Retry-After"), 10, 32); err == nil {
				w.Header().Set("Retry-After", strconv.FormatUint(n, 10))
			}
		}
	default:
		return false
	}
	w.Header().Set("Content-Type", media)
	w.Header().Set("Cache-Control", cache)
	w.WriteHeader(status)
	_, _ = w.Write(body)
	return true
}
