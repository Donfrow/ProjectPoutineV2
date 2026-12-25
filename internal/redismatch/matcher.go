// Package redismatch selects offer candidates in a disposable Redis generation.
package redismatch

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/wirejson"
)

type Matcher struct{ client *redis.Client }

func New(address, password string) *Matcher {
	return &Matcher{client: redis.NewClient(&redis.Options{
		Addr: address, Username: "v2_matcher", Password: password, Protocol: 2,
		DisableIdentity: true, MaxRetries: -1, PoolSize: 8,
		DialTimeout: 450 * time.Millisecond, ReadTimeout: 550 * time.Millisecond,
		WriteTimeout: 450 * time.Millisecond, PoolTimeout: 450 * time.Millisecond, ContextTimeoutEnabled: true,
	})}
}

func (m *Matcher) Close() error { return m.client.Close() }

// Prepare never reads a previous generation. It sends the complete tenant
// snapshot from the current SQL transaction and bounds time under its lock.
func (m *Matcher) Prepare(ctx context.Context, tenant string, snapshot routing.CandidateSnapshot, limit int) ([]routing.Candidate, error) {
	if len(tenant) != 36 || limit < 1 || limit > 16 {
		return nil, errors.New("invalid matching request")
	}
	if len(snapshot.Tasks) == 0 || len(snapshot.Agents) == 0 {
		return []routing.Candidate{}, nil
	}
	var generation [16]byte
	if _, err := rand.Read(generation[:]); err != nil {
		return nil, err
	}
	key := "poutine:v2:match:" + tenant + ":" + hex.EncodeToString(generation[:])
	input, err := marshalSnapshot(snapshot)
	if err != nil {
		return nil, err
	}
	if len(input) > 768<<10 {
		return nil, errors.New("matching snapshot exceeds the local limit")
	}
	ctx, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
	defer cancel()
	payload, err := m.client.Eval(ctx, prepare, []string{key}, input, limit).Text()
	if err != nil {
		return nil, err
	}
	var candidates []routing.Candidate
	if len(payload) > 16<<10 || !wirejson.Decode([]byte(payload), &candidates) || candidates == nil || len(candidates) > limit {
		return nil, errors.New("invalid matching result")
	}
	return candidates, nil
}

// CAP-1, D-8. A membership can serve fourteen channel/overflow lanes.
// Alias only the lane keys within this disposable generation. Leave the
// original snapshot untouched for validation against the SQL identities.
func marshalSnapshot(snapshot routing.CandidateSnapshot) ([]byte, error) {
	aliases := make(map[string]string)
	wire := routing.CandidateSnapshot{
		Tasks:  make([]routing.PendingCandidate, len(snapshot.Tasks)),
		Agents: make([]routing.ReadyCandidate, len(snapshot.Agents)),
	}
	for i, task := range snapshot.Tasks {
		if _, ok := aliases[task.QueueID]; !ok {
			aliases[task.QueueID] = strconv.FormatInt(int64(len(aliases)), 36)
		}
		task.QueueID = aliases[task.QueueID]
		wire.Tasks[i] = task
	}
	for i, agent := range snapshot.Agents {
		lanes := make([]string, len(agent.QueueIDs))
		for j, lane := range agent.QueueIDs {
			alias, ok := aliases[lane]
			if !ok {
				return nil, errors.New("unknown matching lane")
			}
			lanes[j] = alias
		}
		wire.Agents[i] = routing.ReadyCandidate{ID: agent.ID, QueueIDs: lanes}
	}
	return json.Marshal(wire)
}

// Input arrays carry canonical database ordering. IDs and revisions are
// strings, keeping Redis Lua's floating-point precision out of offer fences.
const prepare = `
local snapshot = cjson.decode(ARGV[1])
local limit = tonumber(ARGV[2])
local queues = {}
for _, agent in ipairs(snapshot.agents) do
    for _, queueId in ipairs(agent.queueIds) do
        local members = queues[queueId]
        if not members then
            members = {}
            queues[queueId] = members
        end
        members[#members + 1] = agent.id
    end
end
local cursor = {}
local occupied = {}
local prepared = {}
for _, item in ipairs(snapshot.tasks) do
    local members = queues[item.queueId]
    if members then
        local index = cursor[item.queueId] or 1
        while members[index] and occupied[members[index]] do
            index = index + 1
        end
        cursor[item.queueId] = index
        local agentId = members[index]
        if agentId then
            occupied[agentId] = true
            prepared[#prepared + 1] = {id = item.id, agentId = agentId, revision = item.revision}
            if #prepared == limit then
                break
            end
        end
    end
end
local payload = "[]"
if #prepared > 0 then
    payload = cjson.encode(prepared)
end
redis.call("SET", KEYS[1], payload, "PX", 10000)
return payload
`
