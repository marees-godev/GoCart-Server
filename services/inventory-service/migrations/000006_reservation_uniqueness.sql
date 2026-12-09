CREATE UNIQUE INDEX IF NOT EXISTS uq_inventory_reservations_active_order_inv
    ON inventory_reservations (order_id, inventory_id)
    WHERE status IN ('RESERVED', 'CONFIRMED') AND inventory_id IS NOT NULL;
