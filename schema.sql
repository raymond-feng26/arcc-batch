DROP TABLE IF EXISTS tasks;

CREATE TABLE tasks (
  id          BIGSERIAL PRIMARY KEY,
  experiment  TEXT NOT NULL,
  strategy    TEXT NOT NULL,
  seed        INT NOT NULL,
  config      TEXT NOT NULL,
  status      TEXT NOT NULL DEFAULT 'idle',
  tries       INT NOT NULL DEFAULT 0,
  deadline    TIMESTAMPTZ,
  result      JSONB,
  finished_at TIMESTAMPTZ,
  worker      TEXT,
  run_ms    BIGINT,
  UNIQUE (experiment, strategy, seed)
);
