-- Migration 000010: Prevent a single order from being debited more than once from a wallet

CREATE UNIQUE INDEX IF NOT EXISTS idx_wallet_transactions_debit_order_id
    ON wallet_transactions(order_id)
    WHERE transaction_type = 'DEBIT' AND order_id IS NOT NULL;
