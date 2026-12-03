-- TimescaleDB tables used by MQuery monitoring (see the `monitoring`
-- section of the configuration and monitoring/tswriter.go)

-- ---------------- fresh installation ----------------

CREATE TABLE mquery_operations_stats (
  "time" timestamp with time zone NOT NULL,
  num_jobs int,
  num_errors int,        -- all failed jobs (incl. user errors and timeouts)
  num_user_errors int,   -- jobs failed due to invalid user input (e.g. CQL syntax)
  num_timeouts int,      -- jobs with no worker answer in time
  duration_secs float
);
SELECT create_hypertable('mquery_operations_stats', 'time');

CREATE TABLE mquery_called_funcs (
  "time" timestamp with time zone NOT NULL,
  func text,
  num_calls int
);
SELECT create_hypertable('mquery_called_funcs', 'time');


-- ---------------- upgrade of an existing installation ----------------
-- (must be applied BEFORE deploying the MQuery version writing these columns)

-- ALTER TABLE mquery_operations_stats ADD COLUMN IF NOT EXISTS num_user_errors int;
-- ALTER TABLE mquery_operations_stats ADD COLUMN IF NOT EXISTS num_timeouts int;
