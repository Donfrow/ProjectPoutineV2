// Package servicehealth reports Pod and process readiness to the operator
// registry. Reporters have no Kubernetes credentials or arbitrary commands.
package servicehealth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	registryHost = "postgres.projectpoutine-v2.svc.cluster.local"
	exports      = "report-exports"
	startPhase   = "start-v2"
	beatTimeout  = 1500 * time.Millisecond
)

var profiles = []string{
	"task-initiator", "agent-presence", "admin-history", "live-supervision", "reporting",
	exports, "queue-position", "interaction-log", "schedule", "worker-pool", "media-library",
	"directory", "workflow-preview", "queue-insights", "delivery-health", "worker-health",
}
var hosts = []string{
	"platform-tenant", "platform-system", "taskrouter", "workflow", "events-relay",
	"events-projector", "voicewatch", "tenantadmin", "callbackservice", "tenantportal",
}

// Controllable limits supervision to services with reviewed drain behavior.
// Other roles may report their readiness but cannot act on exit requests.
func Controllable(mode string) bool {
	switch mode {
	case exports, "reporting", "admin-history", "queue-position", "live-supervision",
		"workflow-preview", "queue-insights", "delivery-health", "worker-health":
		return true
	}
	return false
}

var (
	invalid     = errors.New("invalid service health configuration")
	uidPattern  = regexp.MustCompile("^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$")
	namePattern = regexp.MustCompile("^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$")
)

// One connection per reporting process. A failed call never retries a drain
// or exit through a pool. PostgreSQL verifies the exact profile login too.
type reporter struct {
	cfg                      *pgx.ConnConfig
	conn                     *pgx.Conn
	service, pod, boot, name string
	selection                []string
	supervised               bool
}

func configure(service string, selection []string, env func(string) string) (*reporter, error) {
	dsn, uid, name := env("V2_SERVICE_HEALTH_DB"), env("V2_POD_UID"), env("V2_POD_NAME")
	supervised := env("V2_HEALTH_SUPERVISED")
	if dsn == "" && uid == "" && name == "" && supervised == "" {
		return nil, nil
	}
	if dsn == "" || !uidPattern.MatchString(uid) || uid == "00000000-0000-0000-0000-000000000000" ||
		!namePattern.MatchString(name) || len(name) > 253 ||
		(supervised != "" && (supervised != "true" || !Controllable(service))) ||
		(!slices.Contains(profiles, service) && !slices.Contains(hosts, service)) {
		return nil, invalid
	}
	mapped := make([]string, 0, len(profiles))
	for _, profile := range selection {
		if service != "platform-tenant" || !slices.Contains(profiles, profile) || slices.Contains(mapped, profile) {
			return nil, invalid
		}
		mapped = append(mapped, profile)
	}
	slices.Sort(mapped)
	login := "v2_health_" + strings.ReplaceAll(service, "-", "_")
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.User != login || cfg.Database == "" || len(cfg.Fallbacks) != 0 || len(cfg.RuntimeParams) != 0 {
		return nil, invalid
	}
	if cfg.Host != "/var/run/postgresql" && (cfg.Host != registryHost || cfg.Port != 5432 || cfg.Database != "poutine_v2" || cfg.Password == "") {
		return nil, invalid
	}
	cfg.ConnectTimeout = beatTimeout
	cfg.RuntimeParams = map[string]string{"synchronous_commit": "on", "statement_timeout": "1200", "lock_timeout": "600", "application_name": login}
	var b [16]byte
	rand.Read(b[:])
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	boot := fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
	return &reporter{cfg: cfg, service: service, pod: uid, name: name, boot: boot, selection: mapped, supervised: supervised == "true"}, nil
}

func (r *reporter) close() {
	if r.conn == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = r.conn.Close(ctx)
	r.conn = nil
}

func (r *reporter) beat(ctx context.Context, phase string, ready bool) (string, error) {
	if r.conn == nil || r.conn.IsClosed() {
		conn, err := pgx.ConnectConfig(ctx, r.cfg)
		if err != nil {
			return "", err
		}
		r.conn = conn
	}
	var result string
	err := r.conn.QueryRow(ctx, "SELECT v2_health.beat($1,$2,$3,$4,$5,$6,$7,$8,$9)",
		r.service, r.pod, r.boot, r.name, os.Getpid(), ready, r.selection, r.supervised, phase).Scan(&result)
	return result, err
}

// Start validates the opt-in environment synchronously, then reports readiness
// independently of the request path. Stop the parent context before waiting.
// A supervised server must close admission before counting active requests.
// Its exit callback receives true only for a confirmed idle termination.
func Start(ctx context.Context, service string, selection []string, ready func(context.Context) bool, draining func(bool), exit func(terminate bool), active ...func() bool) (wait func(), err error) {
	r, err := configure(service, selection, os.Getenv)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return func() {}, nil
	}
	if ready == nil || r.supervised && (draining == nil || exit == nil || len(active) != 1 || active[0] == nil) {
		return nil, invalid
	}
	loop := reportingLoop{ready: ready, draining: draining, exit: exit, supervised: r.supervised, beat: r.beat,
		pulse: 3 * time.Second, quiesce: 7 * time.Second}
	if r.supervised {
		loop.active = active[0]
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer r.close()
		loop.run(ctx)
	}()
	return func() { <-done }, nil
}

type reportingLoop struct {
	ready          func(context.Context) bool
	draining       func(bool)
	exit           func(bool)
	active         func() bool
	supervised     bool
	beat           func(context.Context, string, bool) (string, error)
	pulse, quiesce time.Duration
}

func (l reportingLoop) run(ctx context.Context) {
	phase := startPhase
	delay := time.Duration(0)
	failed := false
	for {
		select {
		case <-ctx.Done():
			if phase != startPhase {
				short, cancel := context.WithTimeout(context.Background(), beatTimeout)
				_, _ = l.beat(short, "stop", false)
				cancel()
			}
			return
		case <-time.After(delay):
		}
		probe, cancel := context.WithTimeout(ctx, beatTimeout)
		ok := l.ready(probe) && probe.Err() == nil
		cancel()
		if phase == "drained" && l.active() {
			phase = "busy"
		}
		call, cancel := context.WithTimeout(ctx, beatTimeout)
		action, err := l.beat(call, phase, ok)
		if err == nil {
			err = call.Err()
		}
		cancel()
		delay = l.pulse
		if err != nil {
			if !failed {
				log.Print("service health reporting unavailable")
			}
			failed = true
		} else if failed {
			log.Print("service health reporting restored")
			failed = false
		}
		if phase == "drained" || phase == "busy" {
			// Fail closed on ambiguous commit or lost acknowledgement. A late
			// result must never terminate an instance without a live grant.
			terminate := action == "terminate" && phase == "drained" && !l.active()
			if err == nil && ok && (action == "exit" || terminate) && ctx.Err() == nil {
				l.exit(terminate)
				return
			}
			l.draining(false)
			phase = "pulse"
		} else if phase == "pulse" && l.supervised && ok && err == nil && action == "drain" && ctx.Err() == nil {
			l.draining(true)
			phase, delay = "drained", l.quiesce
		} else if phase == startPhase && err == nil && action == "continue" {
			phase = "pulse"
		}
		if err == nil && action == "rejected" {
			log.Print("service health identity rejected")
			return
		}
	}
}
