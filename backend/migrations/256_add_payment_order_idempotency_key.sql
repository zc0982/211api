-- Prevent duplicate pure-wallet subscription purchases on retries or concurrent
-- submissions while keeping the index empty for legacy and non-idempotent rows.
ALTER TABLE payment_orders
    ADD COLUMN IF NOT EXISTS client_idempotency_key VARCHAR(128) NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS idx_payment_orders_user_idempotency_key
    ON payment_orders (user_id, client_idempotency_key)
    WHERE client_idempotency_key <> '';
