-- An import whose statement could not be fully read is marked incomplete and
-- keeps which part each staged row came from.
SET LOCAL lock_timeout = '10s';
ALTER TABLE import_job ADD COLUMN incomplete boolean NOT NULL DEFAULT false, ADD COLUMN extraction jsonb;
ALTER TABLE staged_txn ADD COLUMN source_part integer;
