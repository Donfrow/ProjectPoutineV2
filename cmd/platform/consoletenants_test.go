package main

import (
	"strings"
	"testing"
)

func TestConsoleTenantValidation(t *testing.T) {
	rev := int64(0)
	quality := false
	base := consoleTenantChange{Action: "save", Revision: &rev, Lifecycle: &rev, Name: "  Acme  ", Quality: &quality, Channels: []string{"Voice"}, Limits: map[string]*int64{}}
	if !base.valid() || base.Name != "Acme" {
		t.Fatal("valid configuration refused")
	}
	seen := map[string]bool{}
	for _, entry := range tenantLimitCatalogue {
		if seen[entry.Key] || entry.Key == "" || entry.Min > entry.Default || entry.Max < entry.Default {
			t.Fatal(entry.Key)
		}
		seen[entry.Key] = true
		for _, v := range []int64{entry.Min, entry.Default, entry.Max, entry.Min - 1, entry.Max + 1} {
			base.Limits[entry.Key] = &v
			if base.valid() != (v >= entry.Min && v <= entry.Max) {
				t.Fatal(entry.Key, v)
			}
		}
		base.Limits[entry.Key] = &entry.Default
	}
	if len(seen) != 83+len(telecomFields)+1 || !seen["capacity.station"] || !base.valid() {
		t.Fatal("Appendix B mismatch")
	}
	for _, change := range []func(*consoleTenantChange){
		func(c *consoleTenantChange) { c.Revision = nil },
		func(c *consoleTenantChange) { c.Lifecycle = nil },
		func(c *consoleTenantChange) { c.Name = strings.Repeat("a", 121) },
		func(c *consoleTenantChange) { c.Quality = nil },
		func(c *consoleTenantChange) { c.Channels = []string{"Voice", "Voice"} },
		func(c *consoleTenantChange) { c.Channels = []string{"unknown"} },
		func(c *consoleTenantChange) { c.Limits = map[string]*int64{"unknown": &rev} },
		func(c *consoleTenantChange) { c.Limits = map[string]*int64{tenantLimitCatalogue[0].Key: nil} },
		func(c *consoleTenantChange) { c.Action = "archive" },
		func(c *consoleTenantChange) { c.Action = "delete" },
	} {
		c := base
		change(&c)
		if c.valid() {
			t.Error("invalid request accepted", c)
		}
	}
	for _, action := range []string{"suspend", "reactivate", "archive", "restore", "purge_sessions"} {
		c := consoleTenantChange{Action: action, Revision: &rev, Lifecycle: &rev}
		if !c.valid() {
			t.Fatal(action)
		}
	}
}
