package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/queueposition"
	"projectpoutinev2/internal/routing"
)

func testPriority(t *testing.T, f coreFixture) {
	t.Helper()
	var queue routing.Queue
	f.call(f.admin, "admin/queues", `{"name":"Overflow QA"}`, 201, &queue)
	password := os.Getenv("V2_TASKROUTER_QA")
	var agent identity.User
	f.call(f.admin, "admin/agents", fmt.Sprintf(`{"displayName":"Reserve","email":"reserve@core.invalid","password":"%s"}`, password), 201, &agent)
	f.call(f.admin, "admin/members", fmt.Sprintf(`{"queueId":"%s","agentId":"%s"}`, queue.ID, agent.ID), 200, nil)
	h := f.call("", "login", fmt.Sprintf(`{"tenant":"core-first","email":"reserve@core.invalid","password":"%s"}`, password), 200, nil)
	cookie, _, _ := strings.Cut(h.Get("Set-Cookie"), ";")
	f.call(cookie, "agent/availability", `{"available":true}`, 200, nil)
	var receipt routing.IntakeReceipt
	f.call(f.admin, "admin/interactions", fmt.Sprintf(`{"queueId":"%s","externalId":"overflow-test","subject":"Synthetic"}`, queue.ID), 201, &receipt)
	path := "admin/priority/" + queue.ID
	f.call(f.foreign, path, "", 404, nil)
	f.call(cookie, path, "", 403, nil)
	var policy routing.QueuePriority
	f.call(f.admin, path, "", 200, &policy)
	if policy.Revision != 1 || len(policy.Members) != 1 {
		t.Fatal("missing routing defaults")
	}
	position := func(state queueposition.State) {
		t.Helper()
		var result queueposition.Result
		f.call(cookie, "agent/position", fmt.Sprintf(`{"taskId":"%s"}`, receipt.ID), 200, &result)
		if result.State != state || state == queueposition.Pending && result.Position != 1 {
			t.Fatalf("unexpected position %+v", result)
		}
	}
	position(queueposition.Pending)
	input := func(rev int64, enabled bool, skills []string, delay int) string {
		t.Helper()
		b, err := json.Marshal(map[string]any{"revision": rev, "requiredSkill": "french", "overflowSeconds": delay,
			"member": map[string]any{"agentId": agent.ID, "skills": skills, "slotEnabled": enabled, "dispatchPriority": 3, "reserveAgent": true}})
		coreCheck(t, err)
		return string(b)
	}
	f.call(f.admin, path, input(1, true, []string{"french", "french"}, 0), 422, nil)
	f.call(f.admin, path, input(1, true, []string{}, 0), 200, &policy)
	position(queueposition.NoEligibleAgents)
	skills := []string{"french"}
	f.call(f.admin, path, input(1, true, skills, 0), 409, nil)
	f.call(f.admin, path, input(2, false, skills, 0), 200, &policy)
	position(queueposition.NoEligibleAgents)
	f.call(f.admin, path, input(3, true, skills, 3600), 200, &policy)
	position(queueposition.NoEligibleAgents)
	_, err := f.db.ExecContext(t.Context(), "UPDATE v2_routing.interactions SET enqueued_at=now()-interval '2 hours' WHERE tenant_id=$1 AND id=$2", f.tenant, receipt.ID)
	coreCheck(t, err)
	position(queueposition.Pending)
	f.call(cookie, "agent/availability", `{"available":false}`, 200, nil)
	t.Log("ACD-6 role, queue scope, stale changes, skills, capacity and overflow position passed")
}
