-- J09 (design §35.5, DEC-041): the agent budget counts provider requests, not calls. A reservation
-- of min(6, remaining) is made before each agent call and charged max(1, used) after it.
ALTER TABLE budget_reservations DROP CONSTRAINT budget_reservations_resource_check;
ALTER TABLE budget_reservations ADD CONSTRAINT budget_reservations_resource_check
    CHECK (resource IN ('patch_attempts', 'causal_experiments', 'adversarial_cases', 'agent_calls', 'provider_requests',
                        'wall_clock_seconds', 'sandboxes', 'tokens', 'spend_usd'));
-- The allowance first reserved. A charge lowers `amount` to what was really sent; a retry of the
-- same call must send the same allowance again, because the agent service hashes the whole
-- request under one idempotency key.
ALTER TABLE budget_reservations ADD COLUMN allowance NUMERIC CHECK (allowance IS NULL OR allowance > 0);
