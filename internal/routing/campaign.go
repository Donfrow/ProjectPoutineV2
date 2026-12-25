package routing

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
)

var (
	ErrCampaignAccess = errors.New("campaign access denied")
	ErrCampaignInput  = errors.New("invalid campaign settings")
	ErrCampaignLimit  = errors.New("campaign limit reached")
	campaignTag       = regexp.MustCompile("^[a-z][a-z0-9_-]{0,39}$")
)

type CampaignActor struct {
	Tenant, User string
	Session      [32]byte
}

type Campaign struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Tag      string `json:"tag"`
	QueueID  string `json:"queueId"`
	Revision int64  `json:"revision"`
}

type CampaignList struct {
	Owner     bool       `json:"owner"`
	Tags      []string   `json:"tags"`
	Queues    []Queue    `json:"queues"`
	Campaigns []Campaign `json:"campaigns"`
	Limit     int        `json:"limit"`
	CanCreate bool       `json:"canCreate"`
}

func (c CampaignList) allows(tag string) bool { return c.Owner || slices.Contains(c.Tags, tag) }

type CampaignSubmission struct {
	CampaignID string `json:"campaignId"`
	Revision   int64  `json:"revision"`
	ExternalID string `json:"externalId"`
	Subject    string `json:"subject"`
}
type CampaignReceipt struct {
	IntakeReceipt
	CampaignID       string `json:"campaignId"`
	CampaignRevision int64  `json:"campaignRevision"`
}

// Resolve access only after the same tenant lock used by group edits, receipt
// allocation, queue configuration and retirement. Never reuse a list decision.
func campaignTx[T any](ctx context.Context, s *Store, a CampaignActor, run func(*sql.Tx, CampaignList) (T, error)) (T, error) {
	return InTenant(ctx, s.db, a.Tenant, func(tx *sql.Tx) (T, error) {
		var zero T
		var scope CampaignList
		var tags []byte
		err := tx.QueryRowContext(ctx, "SELECT * FROM v2_identity.campaign_access($1,$2)", a.User, a.Session[:]).Scan(&scope.Owner, &tags, &scope.Limit)
		if errors.Is(err, sql.ErrNoRows) {
			return zero, ErrCampaignAccess
		}
		if err != nil {
			return zero, err
		}
		if err = json.Unmarshal(tags, &scope.Tags); err != nil {
			return zero, err
		}
		if !scope.Owner && len(scope.Tags) == 0 {
			return zero, ErrCampaignAccess
		}
		return run(tx, scope)
	})
}

func (s *Store) Campaigns(ctx context.Context, a CampaignActor) (CampaignList, error) {
	return campaignTx(ctx, s, a, func(tx *sql.Tx, list CampaignList) (CampaignList, error) {
		list.Campaigns = []Campaign{}
		list.Queues = []Queue{}
		rows, err := tx.QueryContext(ctx, "SELECT id,name,tag,queue_id,revision FROM v2_routing.campaigns WHERE tenant_id=$1 ORDER BY lower(name),id", a.Tenant)
		if err != nil {
			return list, err
		}
		defer rows.Close()
		count := 0
		for rows.Next() {
			var c Campaign
			if err := rows.Scan(&c.ID, &c.Name, &c.Tag, &c.QueueID, &c.Revision); err != nil {
				return list, err
			}
			count++
			if list.allows(c.Tag) {
				list.Campaigns = append(list.Campaigns, c)
			}
		}
		if err = rows.Err(); err != nil {
			return list, err
		}
		queues, err := tx.QueryContext(ctx, "SELECT id,name FROM v2_routing.queues WHERE tenant_id=$1 ORDER BY lower(name),id LIMIT 1000", a.Tenant)
		if err != nil {
			return list, err
		}
		defer queues.Close()
		for queues.Next() {
			var q Queue
			if err := queues.Scan(&q.ID, &q.Name); err != nil {
				return list, err
			}
			list.Queues = append(list.Queues, q)
		}
		list.CanCreate = count < list.Limit && len(list.Queues) > 0
		return list, queues.Err()
	})
}

func campaignByID(ctx context.Context, tx *sql.Tx, tenant, id string, scope CampaignList) (Campaign, error) {
	var c Campaign
	err := tx.QueryRowContext(ctx, "SELECT id,name,tag,queue_id,revision FROM v2_routing.campaigns WHERE tenant_id=$1 AND id=$2 FOR UPDATE", tenant, id).Scan(&c.ID, &c.Name, &c.Tag, &c.QueueID, &c.Revision)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !scope.allows(c.Tag) {
		return Campaign{}, ErrNotFound
	}
	return c, err
}

// REF-5. Only active assignments retain a queue dependency. Historical
// destinations are immutable snapshots that survive a safe change or removal.
func (s *Store) ChangeCampaign(ctx context.Context, a CampaignActor, c Campaign, remove bool) (Campaign, error) {
	c.Name = strings.TrimSpace(c.Name)
	if (c.ID == "" && (remove || c.Revision != 0)) || (c.ID != "" && (!uuidPattern.MatchString(c.ID) || c.Revision < 1)) ||
		!remove && (!campaignTag.MatchString(c.Tag) || !validText(c.Name, 80) || !uuidPattern.MatchString(c.QueueID)) {
		return Campaign{}, ErrCampaignInput
	}
	return campaignTx(ctx, s, a, func(tx *sql.Tx, scope CampaignList) (Campaign, error) {
		var err error
		if c.ID != "" {
			before, err := campaignByID(ctx, tx, a.Tenant, c.ID, scope)
			if err != nil {
				return Campaign{}, err
			}
			if before.Revision != c.Revision {
				return Campaign{}, ErrConflict
			}
			if remove {
				c = before
			} else if c.Tag != before.Tag && !scope.Owner {
				return Campaign{}, ErrCampaignAccess
			}
		}
		if !scope.allows(c.Tag) {
			return Campaign{}, ErrCampaignAccess
		}
		if remove {
			_, err = tx.ExecContext(ctx, "DELETE FROM v2_routing.campaigns WHERE tenant_id=$1 AND id=$2", a.Tenant, c.ID)
			c.Revision++
		} else {
			var exists, duplicate bool
			var count int
			err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_routing.queues WHERE tenant_id=$1 AND id=$2),
    EXISTS(SELECT FROM v2_routing.campaigns WHERE tenant_id=$1 AND lower(name)=lower($3) AND id IS DISTINCT FROM nullif($4,'')::uuid),
    (SELECT count(*) FROM v2_routing.campaigns WHERE tenant_id=$1)`, a.Tenant, c.QueueID, c.Name, c.ID).Scan(&exists, &duplicate, &count)
			if err != nil {
				return Campaign{}, err
			}
			if !exists {
				return Campaign{}, ErrNotFound
			}
			if duplicate {
				return Campaign{}, ErrConflict
			}
			if c.ID == "" {
				if count >= scope.Limit {
					return Campaign{}, ErrCampaignLimit
				}
				err = tx.QueryRowContext(ctx, `INSERT INTO v2_routing.campaigns(tenant_id,name,tag,queue_id)
      VALUES($1,$2,$3,$4) RETURNING id,revision`, a.Tenant, c.Name, c.Tag, c.QueueID).Scan(&c.ID, &c.Revision)
			} else {
				err = tx.QueryRowContext(ctx, `UPDATE v2_routing.campaigns SET name=$3,tag=$4,queue_id=$5,revision=revision+1
      WHERE tenant_id=$1 AND id=$2 RETURNING revision`, a.Tenant, c.ID, c.Name, c.Tag, c.QueueID).Scan(&c.Revision)
			}
		}
		if err != nil {
			return Campaign{}, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO v2_routing.campaign_versions(tenant_id,campaign_id,revision,name,tag,queue_id,removed,actor)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, a.Tenant, c.ID, c.Revision, c.Name, c.Tag, c.QueueID, remove, a.User)
		return c, err
	})
}

// INT-4. One event source per tenant and synthetic channel, independent of the
// current campaign configuration. No raw source value enters the routing key.
func campaignSource(value string) string {
	hash := sha256.Sum256([]byte(value))
	return "campaign:" + hex.EncodeToString(hash[:])
}

func (s *Store) SubmitCampaign(ctx context.Context, a CampaignActor, in CampaignSubmission) (CampaignReceipt, error) {
	in.ExternalID = strings.TrimSpace(in.ExternalID)
	in.Subject = strings.TrimSpace(in.Subject)
	if !uuidPattern.MatchString(in.CampaignID) || in.Revision <= 0 || !adminExternalID(in.ExternalID) || !validText(in.Subject, 200) {
		return CampaignReceipt{}, ErrCampaignInput
	}
	key := campaignSource(in.ExternalID)
	receipt, err := campaignTx(ctx, s, a, func(tx *sql.Tx, scope CampaignList) (CampaignReceipt, error) {
		var out CampaignReceipt
		var id, tag string
		// A replay authorizes the original tag and reads the previously committed
		// decision. Consulting the new destination could create a second effect.
		err := tx.QueryRowContext(ctx, `SELECT o.id,p.campaign_id,p.revision,v.tag
     FROM v2_routing.intake_outbox o JOIN v2_routing.campaign_receipts p USING(tenant_id,id)
     JOIN v2_routing.campaign_versions v USING(tenant_id,campaign_id,revision)
     WHERE o.tenant_id=$1 AND o.external_id=$2`, a.Tenant, key).Scan(&id, &out.CampaignID, &out.CampaignRevision, &tag)
		if errors.Is(err, sql.ErrNoRows) {
			c, err := campaignByID(ctx, tx, a.Tenant, in.CampaignID, scope)
			if err != nil {
				return out, err
			}
			if c.Revision != in.Revision {
				return out, ErrConflict
			}
			var conflict bool
			var waiting int
			err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_routing.intake_outbox WHERE tenant_id=$1 AND external_id=$2)
    OR EXISTS(SELECT FROM v2_routing.interactions WHERE tenant_id=$1 AND external_id=$2),
    (SELECT count(*) FROM v2_routing.intake_outbox WHERE tenant_id=$1 AND delivered_at IS NULL)`, a.Tenant, key).Scan(&conflict, &waiting)
			if err != nil {
				return out, err
			}
			if conflict {
				return out, ErrConflict
			}
			if waiting >= maxLiveWork {
				return out, ErrIntakeFull
			}
			err = tx.QueryRowContext(ctx, `INSERT INTO v2_routing.intake_outbox(tenant_id,external_id,subject,queue_id,history_required)
    VALUES($1,$2,$3,$4,true) RETURNING id`, a.Tenant, key, in.Subject, c.QueueID).Scan(&id)
			if err != nil {
				return out, err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO v2_routing.campaign_receipts(tenant_id,id,campaign_id,revision)
    VALUES($1,$2,$3,$4)`, a.Tenant, id, c.ID, c.Revision)
			if err != nil {
				return out, err
			}
			out.CampaignID, out.CampaignRevision = c.ID, c.Revision
		} else if err != nil {
			return out, err
		} else if !scope.allows(tag) {
			return out, ErrNotFound
		}
		out.IntakeReceipt, err = readReceipt(ctx, tx, a.Tenant, id)
		if err == nil && (!strings.EqualFold(in.CampaignID, out.CampaignID) || out.Subject != in.Subject) {
			return CampaignReceipt{}, ErrConflict
		}
		return out, err
	})
	if err == nil && receipt.State == "received" {
		if routed, e := s.relayReceipt(ctx, a.Tenant, receipt.ID); e == nil && routed.ID == receipt.ID {
			receipt.IntakeReceipt = routed
		}
	}
	return receipt, err
}
