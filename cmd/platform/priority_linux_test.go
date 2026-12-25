package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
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
	// A valid Admin login without a routing grant cannot use the API.
	ctx := t.Context()
	var delegated string
	coreCheck(t, f.db.QueryRowContext(ctx, `INSERT INTO v2_identity.users(tenant_id,email,display_name,role,salt,password_hash)
	 SELECT tenant_id,'delegate@core.invalid','Delegate',role,salt,password_hash FROM v2_identity.users
	 WHERE tenant_id=$1 AND email='admin@core.invalid' RETURNING id`, f.tenant).Scan(&delegated))
	_, seedErr := f.db.ExecContext(ctx, `INSERT INTO v2_tenantadmin.setup(tenant_id,owner_id,revision,config)
	  SELECT tenant_id,id,1,'{"Accounts":{}}' FROM v2_identity.users WHERE tenant_id=$1 AND email='admin@core.invalid'`, f.tenant)
	coreCheck(t, seedErr)
	login := f.call("", "login", fmt.Sprintf(`{"tenant":"core-first","email":"delegate@core.invalid","password":"%s"}`, password), 200, nil)
	delegate, _, _ := strings.Cut(login.Get("Set-Cookie"), ";")
	change := input(1, true, []string{"french"}, 0)
	f.call(delegate, path, "", 403, nil)
	f.call(delegate, path, change, 403, nil)
	config := func(value string) {
		_, err := f.db.ExecContext(ctx, "UPDATE v2_tenantadmin.setup SET config=$2::jsonb,revision=revision+1 WHERE tenant_id=$1", f.tenant, value)
		coreCheck(t, err)
	}
	config(fmt.Sprintf(`{"People":{"Groups":[{"Members":["%s"],"Permissions":["routing"]}]}}`, delegated))
	f.call(delegate, path, "", 200, nil)
	f.call(delegate, "admin/campaigns", "", 403, nil)
	_, grantErr := f.db.ExecContext(ctx, "INSERT INTO v2_identity.campaign_tag_grants VALUES($1,$2,'priority')", f.tenant, delegated)
	coreCheck(t, grantErr)
	f.call(delegate, "admin/campaigns", "", 200, nil)
	config(fmt.Sprintf(`{"Accounts":{"%s":["routing"]},"People":{"Groups":[]}}`, delegated))
	f.call(delegate, path, "", 200, nil)
	f.call(delegate, "admin/campaigns", "", 200, nil)
	config("{}")
	f.call(delegate, path, "", 200, nil)
	config(`{"Accounts":{}}`)
	f.call(delegate, "admin/campaigns", "", 403, nil)
	f.call(delegate, path, change, 403, nil)
	f.call(delegate, path, "", 403, nil)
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
	if m := policy.Members[0]; m.DigitalMax == nil || *m.DigitalMax != 1 || m.CapacityRevision == nil || *m.CapacityRevision != 1 {
		t.Fatal("missing single-slot default")
	}
	withCapacity := func(rev int64, fields string) string {
		return strings.Replace(input(rev, true, skills, 3600), `"agentId"`, fields+`,"agentId"`, 1)
	}
	for _, fields := range []string{`"digitalMax":0,"capacityRevision":1`, `"digitalMax":5,"capacityRevision":1`, `"digitalMax":2`, `"capacityRevision":1`} {
		f.call(f.admin, path, withCapacity(policy.Revision, fields), 422, nil)
	}
	const two = `"digitalMax":2,"capacityRevision":1`
	f.call(f.admin, path, withCapacity(policy.Revision, two), 200, &policy)
	f.call(f.admin, path, withCapacity(policy.Revision, two), 409, nil)
	// Only the first queue is visible to this supervisor. Both count toward
	// the agent's own availability, even across different memberships.
	f.call(f.admin, "admin/members", fmt.Sprintf(`{"queueId":"%s","agentId":"%s"}`, f.queue, agent.ID), 200, nil)
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := f.db.ExecContext(ctx, query, args...)
		coreCheck(t, err)
	}
	exec(`INSERT INTO v2_operations.supervisor_queues (tenant_id,supervisor_id,queue_id)
	 SELECT tenant_id,id,$2 FROM v2_identity.users WHERE tenant_id=$1 AND email='supervisor@core.invalid'`, f.tenant, queue.ID)
	exec(`INSERT INTO v2_routing.interactions (tenant_id,queue_id,external_id,subject,state,assigned_agent_id)
	 VALUES ($1,$2,'slots-visible','QA','active',$4),($1,$3,'slots-hidden','QA','active',$4)`, f.tenant, queue.ID, f.queue, agent.ID)
	var slots routing.AgentSnapshot
	f.call(cookie, "agent", "", 200, &slots)
	if slots.DigitalMax != 2 || len(slots.Assignments) != 2 || slots.Assignments[0].Work.ID == slots.Assignments[1].Work.ID {
		t.Fatal("agent did not receive both assignments")
	}
	var board operations.SupervisorSnapshot
	f.call(f.boss, "supervisor", "", 200, &board)
	if len(board.Agents) != 1 || board.Agents[0].DigitalMax != 2 || board.Agents[0].Occupied != 1 {
		t.Fatal("scope did not restrict occupancy")
	}
	exec(`DELETE FROM v2_operations.supervisor_queues WHERE tenant_id=$1 AND queue_id=$2`, f.tenant, queue.ID)
	exec(`DELETE FROM v2_routing.interactions WHERE tenant_id=$1 AND external_id IN ('slots-visible','slots-hidden')`, f.tenant)
	exec(`DELETE FROM v2_routing.queue_members WHERE tenant_id=$1 AND queue_id=$2 AND agent_id=$3`, f.tenant, f.queue, agent.ID)
	t.Log("CAP-1/2 bounded capacity writes, stale revisions, agent assignments and scoped supervision passed")
	f.call(cookie, "agent/availability", `{"available":false}`, 200, nil)
	t.Log("ACD-6 role, queue scope, stale changes, skills, capacity and overflow position passed")
}
