package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// GUI-3. Use the actual embedded documents, generated locale bundle, script
// order, styles, CSP and host checks. No installed tenant or live service.
func TestGUILocaleChrome(t *testing.T) {
	chrome := os.Getenv("POUTINE_TEST_CHROME")
	if chrome == "" {
		t.Skip("set POUTINE_TEST_CHROME to the Chrome executable")
	}
	for _, page := range []string{"workspace", "console", "chat"} {
		t.Run(page, func(t *testing.T) {
			var handler http.Handler
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/api/") {
					w.WriteHeader(401)
					return
				}
				if r.URL.Path == "/smoke.js" || r.URL.Path == "/select.js" {
					w.Header().Set("Content-Type", "text/javascript")
					if r.URL.Path == "/select.js" {
						if page == "chat" {
							fmt.Fprint(w, "localStorage.setItem('poutine.ui.language','fr-CA');")
						}
						fmt.Fprint(w, "window.onerror=(message,source,line)=>document.documentElement.dataset.errors ??= message+' '+source+' '+line;")
						return
					}
					fmt.Fprintf(w, "const surface=%q;\n%s", page, localeSmoke)
					return
				}
				if r.URL.Path == "/" || r.URL.Path == "/chat" {
					rec := httptest.NewRecorder()
					handler.ServeHTTP(rec, r)
					for k, v := range rec.Header() {
						w.Header()[k] = v
					}
					b := strings.Replace(rec.Body.String(), "<script ", `<script defer src="/select.js"></script><script `, 1)
					fmt.Fprint(w, strings.Replace(b, "</body>", `<script defer src="/smoke.js"></script></body>`, 1))
					return
				}
				handler.ServeHTTP(w, r)
			}))
			host := "localhost:" + strings.Split(server.Listener.Addr().String(), ":")[1]
			app := application{host: host, system: page == "console"}
			handler = app.routes()
			server.Start()
			defer server.Close()
			url := "http://" + host + "/"
			if page == "chat" {
				url += "chat"
			}
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			output, err := exec.CommandContext(ctx, chrome, "--headless=new", "--no-first-run", "--disable-background-networking", "--disable-sync", "--user-data-dir="+t.TempDir(), "--host-resolver-rules=MAP localhost 127.0.0.1, MAP * ~NOTFOUND", "--virtual-time-budget=2600", "--window-size=390,860", "--dump-dom", url).Output()
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(output), `data-check="passed"`) || strings.Contains(string(output), `data-errors=`) {
				t.Fatalf("locale smoke failed %.320s", output)
			}
		})
	}
}

const localeSmoke = `
setTimeout(() => {
  const check = (name, pass) => {
    document.documentElement.dataset.check = name;
    if (!pass) throw Error(name);
  };
  const q = selector => document.querySelector(selector);
  const pick = q("#ui-language"), help = q(".page-tools .help-button"), panel = q(".help-dialog");
  if (surface !== "chat" && !sessionStorage.getItem("switched")) {
    check("default", document.documentElement.lang === "en-US" && pick.value === "en-US");
    check("sign-in", !q("#welcome").hidden && help.getAttribute("aria-label") === "Help");
    sessionStorage.setItem("switched", "yes");
    pick.value = "fr-CA";
    pick.dispatchEvent(new Event("change"));
    return;
  }
  check("language", document.documentElement.lang === "fr-CA" && pick.value === "fr-CA");
  const field = surface === "chat" ? q("#chat-form textarea") : q((surface === "console" ? "#operator-login" : "#tenant-login") + " input[name=password]");
  check("localized label", field.closest("label").textContent.includes(surface === "chat" ? "Message" : "Mot de passe"));
  if (surface === "workspace") {
    check("welcome", !q("#welcome").hidden && q("#welcome-title").textContent === "Connexion à votre espace de travail");
    check("wire", q("#report-zones option").value === "UTC" && q("option[value=reporting]").textContent === "Rapports");
    check("fixed choices", [...document.querySelectorAll("#admin [data-fixed-options]")].map(s => s.options.length).join() === "2,4,4,2");
    check("accessibility", q("#workflow-revision-graph").getAttribute("aria-label") === "Graphe de la révision enregistrée en JSON");
    check("error", PoutineUI.error("sign in to continue") === "Connectez-vous pour continuer.");
    check("login", q("#tenant-login button").textContent.trim() === "Se connecter");
  }
  if (surface === "console") check("template", q("#provision-template").content.querySelector("h2").textContent === "Détails du locataire");
  if (surface === "chat") check("message", q("#chat-form button").textContent === "Envoyer le message");
  help.focus();
  check("focus", !q("#ui-help-tip").hidden && q("#ui-help-tip").textContent.length > 15);
  document.dispatchEvent(new KeyboardEvent("keydown",{key:"Escape"}));
  check("escape", q("#ui-help-tip").hidden);
  help.click();
  check("help", panel.open && panel.querySelector("dd").textContent.length > 15 && panel.querySelector("dt").dataset.feature.startsWith(surface === "chat" ? "chat." : "welcome."));
  panel.querySelector("input").click();
  panel.querySelector("button").click();
  help.dispatchEvent(new MouseEvent("mouseenter"));
  check("switch", !panel.open && q("#ui-help-tip").hidden);
  if (surface === "workspace") {
    q("#welcome").hidden=true;
    q("#reporting").hidden=false;
    help.click();
    check("grouping hint", !!panel.querySelector('[data-feature="reporting.conditions"]') && panel.textContent.includes("Combiner les conditions"));
    panel.close();
    q('[data-help="reporting.conditions"] button').click();
    check("group examples", panel.open && panel.querySelectorAll('[data-feature^="reporting.conditions."]').length === 2);
    panel.close();
    q("#reporting").hidden=true;
    q("#welcome").hidden=false;
  }
  field.value="Refresh";
  pick.value="en-US";
  pick.dispatchEvent(new Event("change"));
  check("draft", field.value === "Refresh" && localStorage.getItem("poutine.ui.language")==="en-US" && q(".language-note").textContent.includes("next page"));
  document.documentElement.dataset.check="passed";
},850);
`
