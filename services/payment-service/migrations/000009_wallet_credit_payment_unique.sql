-- Migration 000009: Prevent a single verified payment from crediting a wallet more than once

CREATE UNIQUE INDEX IF NOT EXISTS idx_wallet_transactions_credit_payment_id
    ON wallet_transactions(payment_id)
    WHERE transaction_type = 'CREDIT' AND payment_id IS NOT NULL;
