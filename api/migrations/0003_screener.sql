-- +goose Up
-- +goose StatementBegin

-- One row per weekly screening run; funnel records how many companies
-- survived each filter, so a quiet week can be told from a broken one.
CREATE TABLE screener_runs (
  id           BIGSERIAL PRIMARY KEY,
  data_period  TEXT NOT NULL,            -- e.g. 'CY2026Q3'
  funnel       JSONB NOT NULL,
  created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- The top candidates of each run (announced or not), with the prices needed
-- for the monthly report card.
CREATE TABLE screener_picks (
  run_id     BIGINT NOT NULL REFERENCES screener_runs(id) ON DELETE CASCADE,
  ticker     TEXT NOT NULL,
  name       TEXT NOT NULL,
  rank       SMALLINT NOT NULL,
  score      SMALLINT NOT NULL,
  metrics    JSONB NOT NULL,
  risks      JSONB NOT NULL DEFAULT '[]',
  price      NUMERIC(14,4) NOT NULL,
  iwm_price  NUMERIC(14,4) NOT NULL,
  sent_at    TIMESTAMPTZ,
  PRIMARY KEY (run_id, ticker)
);

CREATE INDEX screener_picks_ticker_idx ON screener_picks (ticker);
CREATE INDEX screener_picks_sent_idx   ON screener_picks (sent_at) WHERE sent_at IS NOT NULL;

-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS screener_picks;
DROP TABLE IF EXISTS screener_runs;
