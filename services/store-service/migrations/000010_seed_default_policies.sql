INSERT INTO default_policies (id, policy_type, content)
VALUES
    (
        gen_random_uuid(),
        'RETURN_POLICY',
        'Eligible items may be returned within 7 days of delivery in unused condition with original packaging.'
    ),
    (
        gen_random_uuid(),
        'REFUND_POLICY',
        'Approved refunds are processed within 5 to 7 business days to the original payment method.'
    ),
    (
        gen_random_uuid(),
        'CANCELLATION_POLICY',
        'Orders may be cancelled before shipment. Once shipped, cancellation is subject to the return policy.'
    ),
    (
        gen_random_uuid(),
        'SHIPPING_POLICY',
        'Orders are typically processed within 1 to 2 business days. Delivery timelines depend on the destination.'
    ),
    (
        gen_random_uuid(),
        'PRIVACY_POLICY',
        'Customer personal information is used solely to fulfill orders and provide support in accordance with applicable laws.'
    ),
    (
        gen_random_uuid(),
        'TERMS_AND_CONDITIONS',
        'By placing an order with this store, you agree to the store policies and platform terms of service.'
    )
ON CONFLICT (policy_type) DO NOTHING;
