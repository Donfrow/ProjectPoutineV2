package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"projectpoutinev2/internal/wirejson"
)

// GUI-3. Markdown is the source of truth. Only the four plain text display
// columns go to the browser. Never interpret authored text as markup or code.
type featureHelp struct {
	Key     string `json:"key"`
	Title   string `json:"title"`
	TitleFR string `json:"titleFR"`
	Hint    string `json:"hint"`
	HintFR  string `json:"hintFR"`
}

type uiCatalogue struct {
	Features []featureHelp                `json:"features"`
	Messages map[string]map[string]string `json:"messages"`
}

var featureID = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+$`)

func readCatalogue(files fs.FS) (uiCatalogue, error) {
	var c uiCatalogue
	c.Messages = make(map[string]map[string]string)
	seen := map[string]bool{}
	paths, err := fs.Glob(files, "web/i18n/*")
	if err != nil {
		return c, err
	}
	for _, name := range paths {
		b, err := fs.ReadFile(files, name)
		if err != nil {
			return c, err
		}
		if !utf8.Valid(b) {
			return c, fmt.Errorf("invalid UTF-8 in %s", name)
		}
		switch path.Ext(name) {
		case ".json":
			var pairs map[string]string
			if !wirejson.Decode(b, &pairs) || len(pairs) == 0 {
				return c, fmt.Errorf("invalid translations in %s", name)
			}
			for key, value := range pairs {
				if strings.TrimSpace(key) == "" || strings.TrimSpace(value) == "" {
					return c, fmt.Errorf("missing translation in %s", name)
				}
			}
			c.Messages[strings.TrimSuffix(path.Base(name), ".json")] = pairs
		case ".md":
			before := len(c.Features)
			for i, line := range strings.Split(string(b), "\n") {
				line = strings.TrimSpace(line)
				if !strings.HasPrefix(line, "|") {
					continue
				}
				fields := strings.Split(strings.Trim(line, "|"), "|")
				if len(fields) != 6 || !strings.HasSuffix(line, "|") {
					return c, fmt.Errorf("expected six columns at %s:%d", name, i+1)
				}
				for j, field := range fields {
					fields[j] = strings.TrimSpace(field)
					if fields[j] == "" {
						return c, fmt.Errorf("empty field at %s:%d", name, i+1)
					}
				}
				key := fields[0]
				if key == "Key" || strings.Trim(key, ":-") == "" {
					continue
				}
				if !featureID.MatchString(key) || seen[key] {
					return c, fmt.Errorf("bad or duplicate feature at %s:%d", name, i+1)
				}
				seen[key] = true
				c.Features = append(c.Features, featureHelp{key, fields[2], fields[3], fields[4], fields[5]})
			}
			if len(c.Features) == before {
				return c, fmt.Errorf("no feature rows in %s", name)
			}
		default:
			return c, fmt.Errorf("unexpected catalogue file %s", name)
		}
	}
	if len(c.Features) == 0 || c.Messages["static"] == nil {
		return c, fmt.Errorf("missing help or static translations")
	}
	return c, nil
}

// Build once per mux from executable assets, shared across requests and tenants.
// A malformed release must fail the catalogue checks before handling traffic.
func localeAsset() http.HandlerFunc {
	c, err := readCatalogue(web)
	if err != nil {
		panic(err)
	}
	script, err := web.ReadFile("web/locale.js")
	if err != nil {
		panic(err)
	}
	data, err := json.Marshal(c)
	if err != nil {
		panic(err)
	}
	content := bytes.Replace(script, []byte("/*UI_CATALOGUE*/"), data, 1)
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write(content)
	}
}
