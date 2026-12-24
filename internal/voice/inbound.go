package voice

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"projectpoutinev2/internal/inbound"
	"projectpoutinev2/internal/wirejson"
)

// The switch authenticates the binding generation, not a caller-provided DID.
// Read the operator pin and evaluate it exactly once, when inserting the park.
// Unmanaged generations use the original path even without the setup schema.
func inboundDecision(ctx context.Context, tx *sql.Tx, b binding, now time.Time) (sql.NullString, error) {
	var resource sql.NullString
	// Callback installations can run the new binary before the optional
	// tenant migration. A missing column is equivalent to an unbound inlet.
	err := tx.QueryRowContext(ctx, `SELECT to_jsonb(b)->>'tenant_did_id' FROM v2_voice.bindings b
 WHERE tenant_id=$1 AND generation=$2 AND queue_id=$3`, b.tenant, b.id, b.queue).Scan(&resource)
	if err != nil || !resource.Valid {
		return sql.NullString{}, err
	}
	decision := sql.NullString{Valid: true, String: "deny"}
	var raw []byte
	var workflow, revision string
	err = tx.QueryRowContext(ctx, `SELECT s.routing,coalesce(p.workflow_id::text,''),coalesce(p.revision::text,'')
 FROM v2_voice.inbound_settings($1::uuid,$2::uuid) s
 LEFT JOIN v2_voice.workflow_bindings p ON p.tenant_id=$1 AND p.binding=$2 AND p.queue_id=$3 AND NOT p.callback_enabled`, b.tenant, b.id, b.queue).Scan(&raw, &workflow, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return decision, nil
	}
	if err != nil {
		return decision, err
	}
	decision.String = chooseInbound(raw, resource.String, b.queue, workflow, revision, now)
	return decision, nil
}

func chooseInbound(raw []byte, did, queue, workflow, revision string, now time.Time) string {
	var r inbound.Routing
	if did == "" || queue == "" || !wirejson.Decode(raw, &r) || inbound.Validate(r) != nil {
		return "deny"
	}
	zone, err := inbound.Location(r)
	if err != nil {
		return "deny"
	}
	open, _ := inbound.Open(r, now.In(zone))
	found := false
	decision := "deny"
	for _, route := range r.Routes {
		if route.ResourceID != did {
			continue
		}
		if found || route.Revision == "" {
			return "deny"
		}
		found = true
		for _, d := range []inbound.Destination{route.Open, route.Closed} {
			switch {
			case d == (inbound.Destination{}):
			case d.Kind == "queue" && d.ID == queue && d.Revision == "":
			case d.Kind == "workflow" && workflow != "" && revision != "" && d.ID == workflow && d.Revision == revision:
			default:
				return "deny"
			}
		}
		target := route.Closed
		if open {
			target = route.Open
		}
		if target.Kind != "" {
			decision = target.Kind
		}
	}
	return decision
}
