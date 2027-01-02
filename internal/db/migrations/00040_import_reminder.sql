-- +goose Up

-- After how many days a person wants to hear that a new file of a format is due. 0 is never.
-- No row means the usual time, which the app knows.
CREATE TABLE import_reminder (
    tenant_id uuid NOT NULL REFERENCES tenant ON DELETE CASCADE,
    format    text NOT NULL CHECK (length(format) <= 50),
    days      smallint NOT NULL CHECK (days BETWEEN 0 AND 3660),
    PRIMARY KEY (tenant_id, format)
);
SELECT protect('import_reminder');
GRANT SELECT, INSERT, UPDATE ON import_reminder TO vitalsink_app;

-- The same as a message. In alert_state its subject is "file:<format>".
ALTER TABLE alert_setting ADD COLUMN files boolean NOT NULL DEFAULT false;

-- As in 00032, with the new choice.
DROP FUNCTION tenants_with_alerts();
-- +goose StatementBegin
CREATE FUNCTION tenants_with_alerts() RETURNS SETOF uuid
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT s.tenant_id FROM public.alert_setting s
    WHERE (s.silent OR s.garmin OR s.week OR s.files) AND EXISTS (SELECT FROM public.push_device d WHERE d.tenant_id = s.tenant_id)
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION tenants_with_alerts() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION tenants_with_alerts() TO vitalsink_app;
GRANT CREATE ON SCHEMA public TO vitalsink_identity;
ALTER FUNCTION tenants_with_alerts() OWNER TO vitalsink_identity;
REVOKE CREATE ON SCHEMA public FROM vitalsink_identity;
