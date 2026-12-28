-- Migration 000007: Scope wallet transaction idempotency keys to wallet_id

ALTER TABLE wallet_transactions
    DROP CONSTRAINT IF EXISTS wallet_transactions_idempotency_key_key;

DROP INDEX IF EXISTS idx_wallet_transactions_wallet_idempotency;

CREATE UNIQUE INDEX IF NOT EXISTS idx_wallet_transactions_wallet_idempotency
    ON wallet_transactions(wallet_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;
