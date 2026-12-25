package servicehealth

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestServeOptionalMonitor(t *testing.T) {
	for _, name := range []string{"V2_SERVICE_HEALTH_DB", "V2_POD_UID", "V2_POD_NAME", "V2_HEALTH_SUPERVISED"} {
		t.Setenv(name, "")
	}
	listenerError := errors.New("synthetic bind failure")
	runs := 0
	run := func() error {
		return Serve("workflow", func(context.Context) bool { return true }, &http.Server{}, func() error { runs++; return listenerError })
	}
	if run() != listenerError || runs != 1 {
		t.Fatal("unconfigured listener changed")
	}
	t.Setenv("V2_POD_NAME", "workflow-1")
	if run() != invalid || runs != 1 {
		t.Fatal("listened with partial monitoring configuration")
	}
}

func TestConfiguration(t *testing.T) {
	const baseDSN = "host=/var/run/postgresql dbname=ppv2_taskrouter_qa sslmode=disable user=v2_health_"
	env := map[string]string{}
	get := func(key string) string { return env[key] }
	if cfg, err := configure(exports, nil, get); cfg != nil || err != nil {
		t.Fatal("disabled configuration changed")
	}
	env["V2_POD_UID"] = "6abf5721-ea23-48b8-906b-d69863621f86"
	env["V2_POD_NAME"] = "report-exports-smoke"
	for _, service := range append(slices.Clone(profiles), hosts...) {
		env["V2_SERVICE_HEALTH_DB"] = baseDSN + strings.ReplaceAll(service, "-", "_")
		a, err := configure(service, nil, get)
		if err != nil || a.supervised || !uidPattern.MatchString(a.boot) || a.selection == nil {
			t.Fatalf("bad monitor for %s", service)
		}
		b, err := configure(service, nil, get)
		if err != nil || b.boot == a.boot {
			t.Fatal("process identity reused")
		}
	}
	env["V2_SERVICE_HEALTH_DB"] = baseDSN + "platform_tenant"
	cfg, err := configure("platform-tenant", []string{exports, "agent-presence"}, get)
	if err != nil || !slices.Equal(cfg.selection, []string{"agent-presence", exports}) {
		t.Fatal("gateway profile mapping")
	}
	for _, choice := range [][]string{{"unknown"}, {exports, exports}, {"platform-system"}} {
		if _, err := configure("platform-tenant", choice, get); err == nil {
			t.Fatal("accepted invalid mapping")
		}
	}
	env["V2_HEALTH_SUPERVISED"] = "true"
	if _, err := configure("platform-tenant", nil, get); err == nil {
		t.Fatal("supervised gateway")
	}
	env["V2_SERVICE_HEALTH_DB"] = "host=" + registryHost + " port=5432 password=synthetic dbname=poutine_v2 sslmode=disable user=v2_health_report_exports"
	cfg, err = configure(exports, nil, get)
	if err != nil || !cfg.supervised {
		t.Fatal("supervised exporter")
	}
	if _, err := configure(exports, []string{"reporting"}, get); err == nil {
		t.Fatal("reported routing map outside gateway")
	}
	for key, values := range map[string][]string{
		"V2_SERVICE_HEALTH_DB": {"", baseDSN + "reporting", baseDSN + "report_exports options='-c role=postgres'", strings.Replace(env["V2_SERVICE_HEALTH_DB"], registryHost, "elsewhere", 1)},
		"V2_POD_UID":           {"", "invalid", "00000000-0000-0000-0000-000000000000"},
		"V2_POD_NAME":          {"", "Bad Name", "a/b", strings.Repeat("m", 254)},
		"V2_HEALTH_SUPERVISED": {"false", "1"},
	} {
		prev := env[key]
		for _, v := range values {
			env[key] = v
			if _, err := configure(exports, nil, get); !errors.Is(err, invalid) {
				t.Fatal("unsafe reporter credential or field", key)
			}
		}
		env[key] = prev
	}
}

func TestExitOnlyAfterRecheck(t *testing.T) {
	for _, tc := range []struct {
		name, action            string
		err                     error
		supervised, ready, exit bool
	}{
		{"success", "exit", nil, true, true, true},
		{"lost approval", "exit", context.DeadlineExceeded, true, true, false},
		{"withdrawn peer", "resume", nil, true, true, false},
		{"failed probe", "exit", nil, true, false, false},
		{"monitor", "exit", nil, false, true, false},
		{"superseded", "rejected", nil, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var phases []string
			var changes []bool
			exited := false
			l := reportingLoop{
				ready: func(context.Context) bool { return len(phases) != 2 || tc.ready },
				beat: func(ctx context.Context, phase string, ok bool) (string, error) {
					phases = append(phases, phase)
					switch len(phases) {
					case 1:
						return "continue", nil
					case 2:
						return "drain", nil
					case 3:
						if phase == "drained" {
							return tc.action, tc.err
						}
					}
					return "rejected", nil
				},
				draining:   func(d bool) { changes = append(changes, d) },
				exit:       func() { exited = true },
				supervised: tc.supervised,
			}
			l.run(t.Context())
			if exited != tc.exit {
				t.Fatal("unsafe exit outcome", phases)
			}
			if !tc.supervised {
				if len(changes) != 0 || slices.Contains(phases, "drained") {
					t.Fatal("monitor began draining")
				}
			} else {
				want := []bool{true}
				if !tc.exit {
					want = append(want, false)
				}
				if !slices.Equal(changes, want) || !slices.Equal(phases[:3], []string{"start", "pulse", "drained"}) {
					t.Fatal("drain transitions", phases, changes)
				}
			}
		})
	}
}

func TestShutdownDuringDrain(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var phases []string
	l := reportingLoop{
		ready: func(context.Context) bool { return true },
		beat: func(ctx context.Context, phase string, ok bool) (string, error) {
			phases = append(phases, phase)
			if phase == "pulse" {
				return "drain", nil
			}
			if phase == "stop" && (ctx.Err() != nil || ok) {
				t.Fatal("invalid stop heartbeat")
			}
			return "continue", nil
		},
		draining:   func(bool) { cancel() },
		exit:       func() { t.Fatal("exit approved after external shutdown") },
		supervised: true, quiesce: time.Hour,
	}
	l.run(ctx)
	if !slices.Equal(phases, []string{"start", "pulse", "stop"}) {
		t.Fatal(phases)
	}
}
