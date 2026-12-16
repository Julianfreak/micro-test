DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conrelid = 'idempotency_requests'::regclass
          AND conname = 'idempotency_requests_outcome_extended_check'
    ) THEN
        ALTER TABLE idempotency_requests
            DROP CONSTRAINT IF EXISTS idempotency_requests_outcome_check;
        ALTER TABLE idempotency_requests
            ADD CONSTRAINT idempotency_requests_outcome_extended_check
            CHECK (outcome IN (
                'pending',
                'created',
                'conflict',
                'decremented',
                'insufficient_stock',
                'not_found'
            ));
    END IF;

    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conrelid = 'idempotency_requests'::regclass
          AND conname = 'idempotency_requests_item_extended_check'
    ) THEN
        ALTER TABLE idempotency_requests
            DROP CONSTRAINT IF EXISTS idempotency_requests_check;
        ALTER TABLE idempotency_requests
            ADD CONSTRAINT idempotency_requests_item_extended_check
            CHECK (
                (outcome IN ('created', 'decremented') AND item IS NOT NULL)
                OR (
                    outcome IN ('pending', 'conflict', 'insufficient_stock', 'not_found')
                    AND item IS NULL
                )
            );
    END IF;
END
$$;
