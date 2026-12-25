-- INT-4, INT-5. A durable receipt can exist before any routing outbox row.
-- The same release checks also inspect pre-intake and C1 recovery snapshots.
DO $intake$
DECLARE
    receipts regclass := to_regclass('v2_routing.intake_outbox');
BEGIN
    IF receipts IS NULL THEN RETURN; END IF;
    IF EXISTS (SELECT FROM v2_routing.intake_outbox WHERE delivered_at IS NULL) THEN
        RAISE EXCEPTION 'Wait for pending intake to reach the Router';
    END IF;
    IF EXISTS (SELECT FROM pg_attribute WHERE attrelid=receipts AND NOT attisdropped
               AND attname IN ('history_required','history_sequence')) THEN
        -- A partial migration must also fail this check.
        IF EXISTS (SELECT FROM v2_routing.intake_outbox WHERE history_required AND history_sequence IS NULL) THEN
            RAISE EXCEPTION 'Wait for pending intake history publication';
        END IF;
    END IF;
END;
$intake$;
