package identity

import (
	"errors"
	"strings"
	"testing"
)

func TestUpdateTicketsRejectInvalidScopeBeforeDatabaseAccess(t *testing.T) {
	const tenant = "00112233-4455-6677-8899-aabbccddeeff"
	token := tenant + "." + strings.Repeat("A", 43)
	s := Session{TenantID: tenant, Role: "agent", UserID: tenant}
	for _, tc := range []struct {
		store        *Store
		session      Session
		token, voice string
	}{
		{NewSessionReader(nil), s, token, ""},
		{New(nil), s, "malformed", ""},
		{New(nil), s, "10112233-4455-6677-8899-aabbccddeeff." + strings.Repeat("A", 43), ""},
		{New(nil), s, token, "bad"},
		{New(nil), Session{TenantID: tenant, Role: "admin"}, token, ""},
		{New(nil), Session{TenantID: tenant, Role: "supervisor"}, token, tenant},
	} {
		if ticket, err := tc.store.IssueUpdate(t.Context(), tc.session, tc.token, tc.voice); ticket != "" || !errors.Is(err, ErrTicket) {
			t.Fatal("invalid scope accepted for issue")
		}
		if err := tc.store.RedeemUpdate(t.Context(), tc.session, tc.token, tc.voice, strings.Repeat("A", 43)); !errors.Is(err, ErrTicket) {
			t.Fatal("invalid scope accepted for redemption")
		}
	}
	for _, candidate := range []string{"", strings.Repeat("A", 44), strings.Repeat("!", 43), strings.Repeat("A", 42) + "B"} {
		if err := New(nil).RedeemUpdate(t.Context(), s, token, "", candidate); !errors.Is(err, ErrTicket) {
			t.Fatal("accepted a noncanonical ticket")
		}
	}
}
