package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// GUI-3. Fail at build/test time, before malformed or partial help can ship.
func TestGUICatalogue(t *testing.T) {
	c, err := readCatalogue(web)
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"static", "app", "chat", "console", "admin", "reports", "work", "tools"} {
		if len(c.Messages[scope]) == 0 {
			t.Errorf("missing %s catalogue", scope)
		}
	}
	if len(c.Features) == 0 {
		t.Fatal("no feature hints")
	}
	base := "| chat.send | Must send | Send | Envoyer | Click to send | Cliquez pour envoyer |"
	const valid = `{"Send":"Envoyer"}`
	for _, tc := range []struct{ row, labels string }{
		{base + "\n" + base, valid},
		{base, `{"Send":"Envoyer","Send":"Renvoyer"}`},
		{base, `{"Send":""}`},
		{strings.Replace(base, "Envoyer", " ", 1), valid},
		{strings.Replace(base, "chat.send", "bad key", 1), valid},
		{base + "extra", valid},
	} {
		files := fstest.MapFS{
			"web/i18n/chat.md":     {Data: []byte(tc.row)},
			"web/i18n/static.json": {Data: []byte(tc.labels)},
		}
		if _, err := readCatalogue(files); err == nil {
			t.Error("accepted invalid catalogue", tc)
		}
	}
}

func TestGUILocaleAsset(t *testing.T) {
	for _, system := range []bool{true, false} {
		app := application{host: "fixture.localhost", system: system}
		mux := app.routes()
		for _, p := range []string{"/", "/chat", "/assets/locale.js", "/assets/i18n/admin.md"} {
			if system && p == "/chat" {
				continue
			}
			r := httptest.NewRequest("GET", "https://"+app.host+p, nil)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if strings.HasSuffix(p, ".md") {
				if w.Code == 200 {
					t.Fatal("internal requirements leaked")
				}
				continue
			}
			if w.Code != 200 {
				t.Fatalf("system=%v path=%s code=%d", system, p, w.Code)
			}
			b := w.Body.String()
			if p == "/assets/locale.js" {
				if !strings.Contains(w.Header().Get("Content-Type"), "javascript") || strings.Contains(b, "/*UI_CATALOGUE*/") || !strings.Contains(b, "reporting.conditions") || !strings.Contains(b, "Enregistrer") || strings.Contains(b, "Support nested match-all") {
					t.Error("runtime catalogue not bound correctly")
				}
			} else {
				_, first, ok := strings.Cut(b, "<script ")
				if !ok || !strings.HasPrefix(first, `src="/assets/locale.js" defer></script>`) {
					t.Fatal("load locale before workspace", p)
				}
			}
		}
	}
}
