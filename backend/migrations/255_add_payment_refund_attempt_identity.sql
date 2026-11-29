ALTER TABLE payment_orders
    ADD COLUMN IF NOT EXISTS refund_attempt_id VARCHAR(32) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS wallet_recovery_deadline TIMESTAMPTZ,
    ALTER COLUMN pay_amount TYPE DECIMAL(21,3);

-- Backfill released orders with an immutable event time. Expires_at is the
-- conservative fallback for an expired order with no close audit. An
-- unaudited cancellation/failure stays closed to wallet recovery.
UPDATE payment_orders AS o
SET wallet_recovery_deadline = COALESCE(
    (SELECT MIN(a.created_at)
     FROM payment_audit_logs AS a
     WHERE a.order_id = o.id::text
       AND a.action IN ('ORDER_CANCELLED', 'ORDER_EXPIRED')),
    CASE WHEN o.status = 'EXPIRED' THEN o.expires_at END
) + INTERVAL '5 minutes'
WHERE o.balance_status = 'RELEASED'
  AND o.wallet_recovery_deadline IS NULL
  AND o.paid_at IS NULL;
