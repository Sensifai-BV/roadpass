-- GRETA assessments: what ROADPASS sent to a stored GRETA scenario (the figures
-- computed from an organisation's records and the parameter overrides) and the
-- impact results GRETA returned. One row per scenario and run.
CREATE TABLE greta_assessments (
    id          bigserial PRIMARY KEY,
    org_id      text NOT NULL REFERENCES orgs(id),
    run_id      text NOT NULL,
    project     text NOT NULL,
    scenario    text NOT NULL,
    scenario_id text NOT NULL,
    figures     jsonb NOT NULL,
    overrides   jsonb NOT NULL,
    results     jsonb,
    error       text NOT NULL DEFAULT '',
    created_by  text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX greta_assessments_org ON greta_assessments (org_id, created_at DESC);
