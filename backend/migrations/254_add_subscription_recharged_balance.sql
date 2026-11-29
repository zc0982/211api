-- Old aggregate balances cannot prove their source. Start eligibility at
-- zero and preserve each user's existing balance and BatchImage reservations.
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS recharged_balance DECIMAL(20,8) NOT NULL DEFAULT 0 CHECK (recharged_balance >= 0),
    ADD COLUMN IF NOT EXISTS frozen_recharged_balance DECIMAL(20,8) NOT NULL DEFAULT 0 CHECK (frozen_recharged_balance >= 0);

ALTER TABLE payment_orders
    ADD COLUMN IF NOT EXISTS balance_amount DECIMAL(20,2) NOT NULL DEFAULT 0 CHECK (balance_amount >= 0),
    ADD COLUMN IF NOT EXISTS balance_status VARCHAR(20) NOT NULL DEFAULT 'NONE'
        CHECK (balance_status IN ('NONE', 'FROZEN', 'CAPTURED', 'RELEASED', 'REFUNDED')),
    ADD COLUMN IF NOT EXISTS settled_refund_amount DECIMAL(20,2) NOT NULL DEFAULT 0 CHECK (settled_refund_amount >= 0);

-- The BatchImage spend source must survive process restart and settlement
-- retries, even when the request dedup entry has moved to its archive.
CREATE TABLE IF NOT EXISTS batch_image_wallet_holds (
    batch_id TEXT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    api_key_id BIGINT NOT NULL,
    amount DECIMAL(20,8) NOT NULL CHECK (amount > 0),
    principal DECIMAL(20,8) NOT NULL CHECK (principal >= 0 AND principal <= amount),
    settled BOOLEAN NOT NULL DEFAULT FALSE
);
