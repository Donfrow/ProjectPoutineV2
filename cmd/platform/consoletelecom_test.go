package main

import (
	"strings"
	"testing"
)

func TestTelecomDialRules(t *testing.T) {
	p, ok := telecomPatterns("1XX\n1XX\r\n +1202555XXXX \n")
	if !ok || p != "1XX\n+1202555XXXX" {
		t.Fatalf("normalization: %q", p)
	}
	for _, tc := range []struct {
		digits string
		want   bool
	}{{"123", true}, {"1000", false}, {"+12025550123", true}, {"12025550123", false}, {"1XX", false}, {"", false}} {
		if telecomAllowed(p, tc.digits) != tc.want {
			t.Errorf("mismatch for %q", tc.digits)
		}
	}
	for _, bad := range []string{"*", "1.2", "XXX\n**", "123\n+", "X+", strings.Repeat("X", 33)} {
		if telecomAllowed(bad, "123") {
			t.Errorf("accepted invalid pattern %q", bad)
		}
	}
	if telecomAllowed("XXX", "+12") {
		t.Error("X matched a plus sign")
	}
}

func TestTelecomReferenceValidation(t *testing.T) {
	const trunk = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	const ext = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
	const other = "cccccccc-cccc-cccc-cccc-cccccccccccc"
	all := map[string]telecomItem{
		trunk: {Kind: "trunk", Settings: map[string]string{"domain": "d", "provider": "p"}},
		ext:   {Kind: "extension", Settings: map[string]string{"domain": "d", "plan": "z"}},
		"d":   {Kind: "domain"}, "p": {Kind: "provider"}, "z": {Kind: "plan"},
	}
	did := telecomItem{Name: "Inbound", Kind: "did", Settings: map[string]string{"number": "+12025550123", "trunk": trunk}}
	if msg := validateTelecom(&did, all); msg != "" {
		t.Fatal(msg)
	}
	all["did"] = did
	if msg := telecomLinks(all); msg != "" {
		t.Fatal(msg)
	}
	for _, invalid := range []string{other, ext} {
		did.Settings["trunk"] = invalid
		if validateTelecom(&did, all) == "" {
			t.Error("accepted missing or wrong-kind trunk")
		}
	}
	did.Settings["trunk"] = trunk
	all["d2"] = telecomItem{Kind: "domain"}
	all[ext].Settings["domain"] = "d2"
	if msg := telecomLinks(all); msg != "" {
		t.Fatal("Tenant DID should not depend on extension ownership", msg)
	}
	delete(all, trunk)
	if telecomLinks(all) == "" {
		t.Error("allowed removing a DID's trunk")
	}
	all[trunk] = telecomItem{Kind: "trunk", Settings: map[string]string{"domain": "d", "provider": "p"}}
	all["cid"] = telecomItem{Kind: "callerid", Settings: map[string]string{"trunk": trunk, "did": "did"}}
	delete(all, "did")
	if telecomLinks(all) == "" {
		t.Error("allowed removing a DID referenced by a caller ID")
	}
	all["did"] = did
	all[other] = all[trunk]
	did.Settings["trunk"] = other
	if telecomLinks(all) == "" {
		t.Error("allowed moving a DID away from its caller ID trunk")
	}
	did.Settings["trunk"] = trunk
	did.Settings["extension"] = ext
	if !legacyDID(did) || validateTelecom(&did, all) == "" {
		t.Error("accepted a new extension override")
	}
	if telecomLinks(all) == "" {
		t.Error("accepted cross-domain route")
	}
	all[ext].Settings["domain"] = "d"
	if msg := telecomLinks(all); msg != "" {
		t.Error("valid legacy links must remain readable", msg)
	}
	previous := all[ext]
	delete(all, ext)
	if telecomLinks(all) == "" {
		t.Error("allowed removing an extension referenced by a legacy DID")
	}
	all[ext] = previous
	delete(all, "z")
	if telecomLinks(all) == "" {
		t.Error("allowed deleting an assigned plan")
	}
}

func TestTelecomProviderValidation(t *testing.T) {
	p := telecomItem{Name: "Test", Kind: "provider", Settings: map[string]string{"host": "local.test", "port": "5060", "transport": "UDP", "credential": "secret:test-1"}}
	if msg := validateTelecom(&p, nil); msg != "" {
		t.Fatal(msg)
	}
	for k, v := range map[string]string{"host": "https://user:test@host", "port": "99999", "credential": "pass123", "transport": "smtp", "password": "abc"} {
		old := p.Settings[k]
		p.Settings[k] = v
		if validateTelecom(&p, nil) == "" {
			t.Errorf("accepted invalid %s", k)
		}
		if old == "" {
			delete(p.Settings, k)
		} else {
			p.Settings[k] = old
		}
	}
}
