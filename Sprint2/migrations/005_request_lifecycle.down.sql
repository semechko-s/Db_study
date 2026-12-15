BEGIN;

DROP TRIGGER request_lifecycle ON request;
DROP FUNCTION enforce_request_transition();
DROP TRIGGER used_part_snapshot_price ON used_part;
DROP FUNCTION snapshot_used_part_price();
ALTER TABLE used_part DROP COLUMN unit_price;
ALTER TABLE diagnosis DROP COLUMN cost;
ALTER TABLE request DROP COLUMN approval_method, DROP COLUMN status_change_reason;

COMMIT;
