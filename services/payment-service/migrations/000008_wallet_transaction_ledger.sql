-- Migration 000008: Enhance wallet_transactions into an immutable, auditable ledger

ALTER TABLE wallet_transactions
    ADD COLUMN IF NOT EXISTS transaction_reference VARCHAR(100),
    ADD COLUMN IF NOT EXISTS reason TEXT,
    ADD COLUMN IF NOT EXISTS order_id UUID,
    ADD COLUMN IF NOT EXISTS payment_id UUID REFERENCES payments(id) ON DELETE RESTRICT;

-- Backfill unique transaction_reference for any pre-existing ledger rows
UPDATE wallet_transactions
SET transaction_reference = 'WTX-' || upper(replace(id::text, '-', ''))
WHERE transaction_reference IS NULL OR btrim(transaction_reference) = '';

UPDATE wallet_transactions
SET reason = description
WHERE reason IS NULL AND description IS NOT NULL;

ALTER TABLE wallet_transactions
    ALTER COLUMN transaction_reference SET NOT NULL;

DO $$ BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'wallet_transactions_transaction_reference_key'
    ) THEN
        ALTER TABLE wallet_transactions
            ADD CONSTRAINT wallet_transactions_transaction_reference_key UNIQUE (transaction_reference);
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'chk_wallet_transactions_balance_math'
    ) THEN
        ALTER TABLE wallet_transactions
            ADD CONSTRAINT chk_wallet_transactions_balance_math CHECK (
                (transaction_type IN ('CREDIT', 'REFUND') AND balance_after = balance_before + amount)
                OR (transaction_type = 'DEBIT' AND balance_after = balance_before - amount)
                OR (transaction_type = 'ADJUSTMENT' AND balance_after >= 0)
            );
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_wallet_transactions_order_id
    ON wallet_transactions(order_id)
    WHERE order_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_wallet_transactions_payment_id
    ON wallet_transactions(payment_id)
    WHERE payment_id IS NOT NULL;

-- Enforce immutability: prevent silent modification or deletion of ledger entries
CREATE OR REPLACE FUNCTION prevent_wallet_transaction_mutation()
RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'wallet_transactions records are immutable and cannot be %', TG_OP
        USING ERRCODE = 'integrity_constraint_violation';
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_wallet_transactions_immutable ON wallet_transactions;

CREATE TRIGGER trg_wallet_transactions_immutable
    BEFORE UPDATE OR DELETE ON wallet_transactions
    FOR EACH ROW
    EXECUTE FUNCTION prevent_wallet_transaction_mutation();
