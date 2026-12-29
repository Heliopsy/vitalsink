-- +goose Up

-- What a person wrote about one or more of their days, such as "sick" or "new watch".
CREATE TABLE day_note (
    tenant_id uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    id        bigint GENERATED ALWAYS AS IDENTITY,
    first_day date NOT NULL,
    last_day  date NOT NULL CHECK (last_day >= first_day),
    text      text NOT NULL CHECK (char_length(text) BETWEEN 1 AND 80 AND text !~ '[[:cntrl:]]'),
    PRIMARY KEY (tenant_id, id)
);
SELECT protect('day_note');
-- What people write can be about their health, so EXPLAIN must not tell it either, see 00014.
ALTER TABLE day_note ALTER COLUMN text SET STATISTICS 0,
    ALTER COLUMN first_day SET STATISTICS 0, ALTER COLUMN last_day SET STATISTICS 0;
GRANT SELECT, INSERT, UPDATE, DELETE ON day_note TO vitalsink_app;
GRANT SELECT ON day_note TO vitalsink_admin; -- vitalsink export
GRANT SELECT ON day_note TO vitalsink_dashboard;
