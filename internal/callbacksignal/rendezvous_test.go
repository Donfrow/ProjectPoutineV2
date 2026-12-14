package callbacksignal

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func signalFixture() (Intent, Adapter, string, string, clockSample) {
	id := func(n int) string { return fmt.Sprintf("94d390d9-3f4a-478f-82fd-%012d", n) }
	offer := "v=0\r\nm=audio 9 UDP/TLS/RTP/SAVPF 0\r\na=rtpmap:0 PCMU/8000\r\na=rtcp-mux\r\na=fingerprint:sha-256 A0" +
		strings.Repeat(":A0", 31) + "\r\n"
	answer := offer + "a=candidate:1 1 tcp 100 127.0.0.1 28572 typ host tcptype passive\r\n"
	now := clockSample{wall: time.Now(), elapsed: time.Second}
	intent := Intent{Tenant: id(1), Agent: id(2), Binding: id(3), Queue: id(4), Attempt: id(5), Interaction: id(6), Request: id(7),
		Revision: 37, Session: [32]byte{8}, OfferDigest: sha256.Sum256([]byte(offer)), Cutoff: now.wall.Add(20 * time.Second).UTC()}
	return intent, Adapter{Grant: id(9), Boot: id(10), Leaf: [32]byte{11}}, offer, answer, now
}

func signalNew(t *testing.T, intent Intent, adapter Adapter, now *clockSample, commit Commit, authorize Authorize) *Rendezvous {
	t.Helper()
	r, err := newRendezvous(intent, adapter, commit, authorize, func() clockSample { return *now })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return r
}

func freshCommit(context.Context, Intent) (bool, error) { return true, nil }
func allow(context.Context, Access) (bool, error)       { return true, nil }

func TestRendezvousOneOfferAndScopedAnswer(t *testing.T) {
	ctx := context.Background()
	intent, adapter, sdp, answer, now := signalFixture()
	var actions []Action
	var committed bool
	r := signalNew(t, intent, adapter, &now, func(_ context.Context, key Intent) (bool, error) {
		if key != intent || committed {
			t.Fatal("commit repeated or changed scope")
		}
		committed = true
		return true, nil
	}, func(_ context.Context, access Access) (bool, error) {
		if !committed || access.Intent != intent || access.Adapter != adapter {
			t.Fatal("authority observed before commit or changed scope")
		}
		actions = append(actions, access.Action)
		return true, nil
	})
	if err := r.Start(ctx, intent, sdp+"a=sendrecv\r\n"); err == nil || committed {
		t.Fatal("changed offer reached commit")
	}
	if err := r.Start(ctx, intent, sdp); err != nil {
		t.Fatal(err)
	}
	if err := r.Start(ctx, intent, sdp); err != nil {
		t.Fatal("original Start replay failed", err)
	}
	for _, bad := range []Adapter{
		{Grant: intent.Queue, Boot: adapter.Boot, Leaf: adapter.Leaf},
		{Grant: adapter.Grant, Boot: intent.Queue, Leaf: adapter.Leaf},
		{Grant: adapter.Grant, Boot: adapter.Boot, Leaf: [32]byte{12}},
	} {
		if got, err := r.Take(ctx, intent, bad); err == nil || got != (Offer{}) {
			t.Fatal("unauthorized adapter received the offer")
		}
	}
	ticket, err := r.Take(ctx, intent, adapter)
	if err != nil || ticket.SDP != sdp || ticket.Lease == (Lease{}) || ticket.Cutoff != intent.Cutoff || r.offer != "" {
		t.Fatal("offer handoff did not consume the exact offer")
	}
	if got, err := r.Take(ctx, intent, adapter); err == nil || got != (Offer{}) {
		t.Fatal("retry after a lost checkout reply returned another offer")
	}
	badLease := ticket.Lease
	badLease[0] ^= 1
	if r.AcceptAnswer(ctx, intent, adapter, badLease, answer) == nil ||
		r.AcceptAnswer(ctx, intent, adapter, ticket.Lease, sdp) == nil || r.LeaseCurrent(ctx, intent, adapter, ticket.Lease) {
		t.Fatal("invalid answer or lease progressed signaling")
	}
	if err := r.AcceptAnswer(ctx, intent, adapter, ticket.Lease, answer); err != nil {
		t.Fatal(err)
	}
	if err := r.AcceptAnswer(ctx, intent, adapter, ticket.Lease, answer); err != nil {
		t.Fatal("exact answer retry failed", err)
	}
	if err := r.AcceptAnswer(ctx, intent, adapter, ticket.Lease, answer+"a=sendrecv\r\n"); err == nil {
		t.Fatal("changed answer replaced original")
	}
	foreign, sibling, stale := intent, intent, intent
	foreign.Tenant = intent.Queue
	sibling.Session[0]++
	stale.Revision++
	for _, deny := range []Intent{foreign, sibling, stale} {
		if got, err := r.Answer(ctx, deny); err == nil || got != (Answer{}) {
			t.Fatal("changed owner or scope received the answer")
		}
	}
	got, err := r.Answer(ctx, intent)
	if err != nil || got.SDP != answer || got.Cutoff != intent.Cutoff || !r.LeaseCurrent(ctx, intent, adapter, ticket.Lease) {
		t.Fatal("original owner answer or lease not confirmed")
	}
	want := []Action{Publish, Publish, Checkout, StoreAnswer, StoreAnswer, StoreAnswer, ReadAnswer, CheckLease}
	if fmt.Sprint(actions) != fmt.Sprint(want) {
		t.Fatalf("unexpected current authority checks %v, wanted %v", actions, want)
	}
}

func TestRendezvousPreservesOnlyUnconfirmedOwnerAnswerReads(t *testing.T) {
	for _, scenario := range []string{"unconfirmed", "canceled-positive", "canceled-denial", "cutoff", "legacy-unconfirmed"} {
		t.Run(scenario, func(t *testing.T) {
			intent, adapter, offer, sdp, now := signalFixture()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reads := 0
			r := signalNew(t, intent, adapter, &now, freshCommit, func(_ context.Context, access Access) (bool, error) {
				if access.Action != ReadAnswer {
					return true, nil
				}
				reads++
				if reads > 1 {
					return true, nil
				}
				switch scenario {
				case "canceled-positive":
					cancel()
					return true, nil
				case "canceled-denial":
					cancel()
					return false, nil
				case "cutoff":
					now.elapsed += 21 * time.Second
				}
				return false, ErrAnswerReadUnconfirmed
			})
			if err := r.Start(ctx, intent, offer); err != nil {
				t.Fatal(err)
			}
			ticket, err := r.Take(ctx, intent, adapter)
			if err != nil {
				t.Fatal(err)
			}
			if err := r.AcceptAnswer(ctx, intent, adapter, ticket.Lease, sdp); err != nil {
				t.Fatal(err)
			}
			read := r.AnswerWhileAuthorizationPending
			if scenario == "legacy-unconfirmed" {
				read = r.Answer
			}
			if got, err := read(ctx, intent); !errors.Is(err, ErrUnavailable) || got != (Answer{}) {
				t.Fatal("unconfirmed or canceled read released answer", err)
			}
			got, err := read(t.Context(), intent)
			if scenario == "unconfirmed" || scenario == "canceled-positive" {
				if err != nil || got != (Answer{SDP: sdp, Cutoff: intent.Cutoff}) || reads != 2 {
					t.Fatal("second authorization did not see the exact original answer", err)
				}
			} else if !errors.Is(err, ErrUnavailable) || got != (Answer{}) || reads != 1 {
				t.Fatal("denied, expired, or legacy answer became available again", err)
			}
		})
	}
}

func TestRendezvousStopWhileAuthorizationIsUnresolved(t *testing.T) {
	intent, adapter, sdp, _, now := signalFixture()
	started, unblock := make(chan struct{}), make(chan struct{})
	r := signalNew(t, intent, adapter, &now, freshCommit, func(ctx context.Context, access Access) (bool, error) {
		if access.Action != Checkout {
			return true, nil
		}
		close(started)
		select {
		case <-unblock:
			return true, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	})
	ctx := context.Background()
	if err := r.Start(ctx, intent, sdp); err != nil {
		t.Fatal(err)
	}
	result := make(chan Offer, 1)
	go func() {
		offer, _ := r.Take(ctx, intent, adapter)
		result <- offer
	}()
	<-started
	r.Stop(intent)
	if r.offer != "" {
		t.Fatal("stopped offer remained in memory during the unresolved authority check")
	}
	close(unblock)
	if got := <-result; got != (Offer{}) || r.Start(ctx, intent, sdp) == nil {
		t.Fatal("resolved authority revived the stopped checkout")
	}
}

func TestRendezvousCommitLossDoesNotRepopulate(t *testing.T) {
	intent, adapter, sdp, _, now := signalFixture()
	ctx := context.Background()
	calls := 0
	commit := func(context.Context, Intent) (bool, error) {
		calls++
		if calls == 1 {
			return false, errors.New("commit acknowledgement lost")
		}
		return false, nil
	}
	authorize := func(context.Context, Access) (bool, error) {
		t.Fatal("unconfirmed or replayed commit reached publication")
		return false, nil
	}
	first := signalNew(t, intent, adapter, &now, commit, authorize)
	if first.Start(ctx, intent, sdp) == nil || first.Start(ctx, intent, sdp) == nil || calls != 1 {
		t.Fatal("ambiguous outcome retried in the same process")
	}
	replacement := signalNew(t, intent, adapter, &now, commit, authorize)
	if replacement.Start(ctx, intent, sdp) == nil || calls != 2 {
		t.Fatal("replacement recreated the offer from durable replay")
	}
	if got, err := replacement.Take(ctx, intent, adapter); err == nil || got != (Offer{}) {
		t.Fatal("replacement reconstructed the offer")
	}
}

func TestRendezvousPressureConsumesOneCheckout(t *testing.T) {
	intent, adapter, sdp, _, now := signalFixture()
	ctx := context.Background()
	var commits, takes, bad atomic.Int32
	r := signalNew(t, intent, adapter, &now, func(context.Context, Intent) (bool, error) {
		return commits.Add(1) == 1, nil
	}, allow)
	var clients sync.WaitGroup
	for range 20 {
		clients.Go(func() {
			if err := r.Start(ctx, intent, sdp); err != nil {
				bad.Add(1)
				return
			}
			if result, err := r.Take(ctx, intent, adapter); err == nil && result.SDP == sdp {
				takes.Add(1)
			}
		})
	}
	clients.Wait()
	if commits.Load() != 1 || takes.Load() != 1 || bad.Load() != 0 || r.offer != "" {
		t.Fatal("concurrent replay created multiple commits or offer handoffs")
	}
}

func TestRendezvousStopAndExpirySeal(t *testing.T) {
	for _, name := range []string{"owner stop", "authority denied", "wall cutoff", "monotonic cutoff", "cutoff during authorization"} {
		t.Run(name, func(t *testing.T) {
			intent, adapter, sdp, answer, now := signalFixture()
			readAllowed := true
			r := signalNew(t, intent, adapter, &now, freshCommit, func(_ context.Context, access Access) (bool, error) {
				if name == "cutoff during authorization" && access.Action == ReadAnswer {
					now.wall = intent.Cutoff
				}
				return readAllowed, nil
			})
			ctx := context.Background()
			if err := r.Start(ctx, intent, sdp); err != nil {
				t.Fatal(err)
			}
			ticket, err := r.Take(ctx, intent, adapter)
			if err != nil || r.AcceptAnswer(ctx, intent, adapter, ticket.Lease, answer) != nil {
				t.Fatal("could not establish the provisional answer")
			}
			initial := now
			switch name {
			case "owner stop":
				r.Stop(intent)
			case "authority denied":
				readAllowed = false
			case "wall cutoff":
				now.wall = intent.Cutoff
			case "monotonic cutoff":
				now.wall = initial.wall.Add(-time.Hour)
				now.elapsed += time.Minute
			}
			if got, err := r.Answer(ctx, intent); err == nil || got != (Answer{}) {
				t.Fatal("answer escaped after stop or cutoff")
			}
			now, readAllowed = initial, true
			if r.Start(ctx, intent, sdp) == nil || r.LeaseCurrent(ctx, intent, adapter, ticket.Lease) ||
				r.offer != "" || r.answer != "" || r.lease != (Lease{}) {
				t.Fatal("state revived after stop or expiry")
			}
		})
	}
}
