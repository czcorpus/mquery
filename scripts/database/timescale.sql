-- TimescaleDB tables used by MQuery monitoring (see the `monitoring`
-- section of the configuration and monitoring/tswriter.go)

-- ---------------- fresh installation ----------------

-- one row per finished job (written by the API server)
CREATE TABLE mquery_operations_stats (
  "time" timestamp with time zone NOT NULL,
  instance text,          -- MQuery instance (monitoring.instanceName)
  num_jobs int,
  num_errors int,         -- all failed jobs (incl. user errors and timeouts)
  num_user_errors int,    -- jobs failed due to invalid user input (e.g. CQL syntax)
  num_timeouts int,       -- jobs with no worker answer in time
  duration_secs float,    -- processing time (for timeouts: time the client waited)
  queue_wait_secs float   -- time before a worker started the job (NULL if unknown)
);
SELECT create_hypertable('mquery_operations_stats', 'time');

-- one row per finished job (written by the API server)
CREATE TABLE mquery_called_funcs (
  "time" timestamp with time zone NOT NULL,
  instance text,          -- MQuery instance (monitoring.instanceName)
  func text,
  num_calls int
);
SELECT create_hypertable('mquery_called_funcs', 'time');

-- periodic snapshot of workers and the query queue
-- (written by the API server, see monitoring.workersSampleIntervalSecs)
CREATE TABLE mquery_workers_stats (
  "time" timestamp with time zone NOT NULL,
  instance text,          -- MQuery instance (monitoring.instanceName)
  num_connected int,      -- workers subscribed to the query channel (NULL on Redis error)
  num_reporting int,      -- workers with a live heartbeat
  num_busy int,           -- workers processing a job
  max_busy_secs float,    -- longest running current job
  num_restarts int,       -- workers restarted since the previous sample
  queue_length int        -- queries waiting for a worker (NULL on Redis error)
);
SELECT create_hypertable('mquery_workers_stats', 'time');

-- periodic snapshot of individual workers
-- (counters are increments since the previous sample)
CREATE TABLE mquery_worker_status (
  "time" timestamp with time zone NOT NULL,
  instance text,          -- MQuery instance (monitoring.instanceName)
  worker text,            -- [host]:[worker ID]
  busy boolean,
  current_func text,
  busy_secs float,
  uptime_secs float,
  restarted int,
  jobs_done int,
  jobs_failed int,        -- failed due to non-user errors
  jobs_abandoned int,     -- skipped as the client was no longer waiting
  panics int
);
SELECT create_hypertable('mquery_worker_status', 'time');


-- ---------------- upgrade of an existing installation ----------------
-- (must be applied BEFORE deploying the MQuery version writing these columns;
-- the two new tables above must be created too)

-- ALTER TABLE mquery_operations_stats ADD COLUMN IF NOT EXISTS num_user_errors int;
-- ALTER TABLE mquery_operations_stats ADD COLUMN IF NOT EXISTS num_timeouts int;
-- ALTER TABLE mquery_operations_stats ADD COLUMN IF NOT EXISTS queue_wait_secs float;
-- ALTER TABLE mquery_operations_stats ADD COLUMN IF NOT EXISTS instance text;
-- ALTER TABLE mquery_called_funcs ADD COLUMN IF NOT EXISTS instance text;
