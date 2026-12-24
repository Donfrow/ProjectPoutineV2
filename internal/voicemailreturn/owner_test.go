package voicemailreturn

import (
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func id(n int) string { return fmt.Sprintf("eeeeeeee-aaaa-4444-bbbb-%012d", n) }
func fixture(t *testing.T) (Owner, *Archive, *time.Time) {
	now := time.Now().UTC()
	s := &Archive{Assignment{id(1), id(2), id(3), id(4), id(5), id(6), id(7)}, true, true, true, now.Add(time.Hour), id(8)}
	return Owner{t.TempDir(), func(Assignment) (Archive, error) { return *s, nil }, func() time.Time { return now }}, s, &now
}
func TestSingleRecipient(t *testing.T) {
	o, s, _ := fixture(t)
	a := s.Assignment
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Go(func() {
			if _, err := o.Claim(a, Pair{id(100 + i), id(200 + i)}); err == nil {
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("dispatches %d", wins.Load())
	}
	s.Session = id(44)
	if _, err := o.Claim(s.Assignment, Pair{id(50), id(51)}); err == nil {
		t.Fatal("reaccept issued another permit")
	}
}
func TestExactBridge(t *testing.T) {
	o, s, _ := fixture(t)
	a := s.Assignment
	p := Pair{id(10), id(11)}
	for _, flag := range []*bool{&s.Assigned, &s.ActiveSession, &s.Finalized} {
		*flag = false
		if _, e := o.Claim(a, p); e == nil {
			t.Fatal("inactive archive")
		}
		*flag = true
	}
	foreign := a
	foreign.Tenant = id(88)
	if _, e := o.Claim(foreign, p); e == nil {
		t.Fatal("foreign")
	}
	if _, e := o.Claim(a, p); e != nil {
		t.Fatal(e)
	}
	if o.Observe(a, p, "joining", id(12)) == nil || o.Observe(a, Pair{id(30), p.RecipientLeg}, "waiting", "") == nil {
		t.Fatal("unmatched answer")
	}
	if o.Observe(a, p, "waiting", "") != nil || o.Observe(a, p, "joining", id(12)) != nil {
		t.Fatal("join")
	}
	if o.Observe(a, p, "connected", id(13)) == nil {
		t.Fatal("wrong leg")
	}
	s.Session = id(15)
	if o.Observe(a, p, "connected", id(12)) == nil {
		t.Fatal("revoked")
	}
	s.Session = a.Session
	if o.Observe(a, p, "connected", id(12)) != nil || o.Observe(a, p, "connected", id(12)) == nil {
		t.Fatal("bridge replay")
	}
	if o.Observe(a, p, "drained", id(12)) != nil {
		t.Fatal("drain")
	}
	s.Archive = id(21)
	if _, e := o.Claim(s.Assignment, Pair{id(22), id(12)}); e == nil {
		t.Fatal("leg reuse")
	}
}
func TestDispatchLoss(t *testing.T) {
	for _, mode := range []string{"restart", "timeout", "unknown", "no-answer", "station-timeout", "torn"} {
		t.Run(mode, func(t *testing.T) {
			o, s, now := fixture(t)
			a := s.Assignment
			p := Pair{id(20), id(21)}
			if _, e := o.Claim(a, p); e != nil {
				t.Fatal(e)
			}
			next := "waiting"
			want := "unknown"
			switch mode {
			case "restart":
				old := processID
				processID = "new"
				defer func() { processID = old }()
			case "timeout":
				*now = now.Add(4 * time.Second)
			case "station-timeout":
				if o.Observe(a, p, "waiting", "") != nil {
					t.Fatal("answer")
				}
				*now = now.Add(5 * time.Second)
				next = "joining"
			case "unknown", "no-answer":
				if o.Observe(a, p, mode, "") != nil {
					t.Fatal("outcome")
				}
				want = mode
			case "torn":
				if os.WriteFile(o.slot(a, 0), []byte("{"), 0600) != nil {
					t.Fatal("tear")
				}
			}
			if _, err := o.Claim(a, p); err == nil {
				t.Fatal("redial")
			}
			leg := ""
			if next == "joining" {
				leg = id(99)
			}
			if o.Observe(a, p, next, leg) == nil {
				t.Fatal("late event")
			}
			entry, err := o.Status(a, p)
			if mode == "torn" {
				if err == nil {
					t.Fatal("torn accepted")
				}
				return
			}
			if err != nil || entry.State != want {
				t.Fatal("wrong recovery", entry.State)
			}
			if want == "unknown" && o.Observe(a, p, "drained", "") != nil {
				t.Fatal("terminal proof")
			}
		})
	}
}
