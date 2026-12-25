package main

import (
	"strconv"
	"testing"
)

func TestStreamAdmission(t *testing.T) {
	h := newWorkspaceStreams("")
	if ch, _ := h.subscribe("0"); ch != nil {
		t.Fatal("allowed a stream before listener readiness")
	}
	h.ready = true
	var cancel []func()
	for n := 0; n < 128; n++ {
		ch, release := h.subscribe(strconv.Itoa(n / 4))
		if ch == nil {
			t.Fatal("unexpected limit", n)
		}
		cancel = append(cancel, release)
		if n == 3 {
			if extra, _ := h.subscribe("0"); extra != nil {
				t.Fatal("exceeded per-account limit")
			}
		}
	}
	if ch, _ := h.subscribe("other"); ch != nil {
		t.Fatal("exceeded gateway limit")
	}
	for _, release := range cancel {
		release()
	}
	if h.count != 0 || len(h.watchers) != 0 {
		t.Fatal("admission leaked after disconnect")
	}
}
