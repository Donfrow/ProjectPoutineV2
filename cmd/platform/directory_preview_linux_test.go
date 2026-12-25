package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"projectpoutinev2/internal/directory"
)

// INV-3, TOP-2. Exercise the tenant API with the private profiles selected.
func testDirectoryPreview(t *testing.T, f coreFixture) {
	t.Helper()
	const contacts = "directory/contacts"
	const save = `{"action":"save","scope":"shared","name":"Test entry","phone":"+15550100222"}`
	var out directory.Result
	f.call(f.member, contacts, save, 404, nil)
	f.call(f.admin, contacts, save, 200, &out)
	if !ids(out.ID) || out.Revision != 1 {
		t.Fatal("missing directory receipt")
	}
	var rows directory.Result
	const list = `{"action":"list","scope":"shared"}`
	f.call(f.foreign, contacts, list, 200, &rows)
	if rows.Total != 0 || len(rows.Entries) > 0 {
		t.Fatal("foreign directory result")
	}
	f.call(f.member, contacts, list, 200, &rows)
	if rows.Total != 1 || len(rows.Entries) != 1 || rows.Entries[0].ID != out.ID {
		t.Fatal("missing shared entry")
	}
	remove := fmt.Sprintf(`{"action":"delete","scope":"shared","id":"%s","revision":1}`, out.ID)
	f.call(f.foreign, contacts, remove, 404, nil)
	f.call(f.member, contacts, remove, 404, nil)
	f.call(f.admin, contacts, strings.Replace(remove, `"revision":1`, `"revision":2`, 1), 404, nil)
	f.call(f.admin, contacts, remove, 200, nil)
	f.call(f.admin, contacts, remove, 404, nil)
	const book = `{"action":"createBook","name":"QA table"}`
	f.call(f.member, "directory/rows", book, 404, nil)
	f.call(f.admin, "directory/rows", book, 200, &out)
	f.call(f.admin, "directory/rows", book, 409, nil)
	drop := fmt.Sprintf(`{"action":"deleteBook","book":"%s"}`, out.ID)
	f.call(f.foreign, "directory/rows", drop, 404, nil)
	f.call(f.admin, "directory/rows", drop, 200, nil)
	const catalog = "admin/workflows/catalog"
	const preview = "admin/workflows/preview"
	f.call(f.member, catalog, "", 403, nil)
	f.call(f.admin, catalog, "", 200, nil)
	graph := fmt.Sprintf(`{"graph":{"channel":"voice","role":"standard","nodes":[{"id":"start","kind":"start","exits":{"next":"queue"}},{"id":"queue","kind":"enqueue","config":{"queueId":"%s"}}]}}`, f.queue)
	f.call(f.member, preview, graph, 403, nil)
	var result json.RawMessage
	f.call(f.admin, preview, strings.Repeat(" ", 20<<10)+graph, 200, &result)
	if !strings.Contains(string(result), `"digest"`) {
		t.Fatal("missing workflow digest")
	}
	f.call(f.admin, preview, strings.Repeat(" ", workflowRequestLimit)+graph, 413, nil)
	f.call(f.admin, preview, `{"graph":{}}`, 422, nil)
	t.Log("INV-3 TOP-2 directory real contact and table writes, stale and unauthorized deletes, session-only workflow preview with 144 KiB bound passed")
}
