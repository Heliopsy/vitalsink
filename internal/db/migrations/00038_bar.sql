-- +goose Up

-- Pages in the bar, in order. Empty means the usual ones. The app knows the names, and
-- skips one that is gone. Five have room on a phone.
ALTER TABLE region_setting ADD COLUMN bar text[] NOT NULL DEFAULT '{}'
    CHECK (cardinality(bar) <= 5 AND array_position(bar, NULL) IS NULL);

-- Every page needs it, so it comes with the session.
DROP FUNCTION web_visitor(bytea);
-- +goose StatementBegin
CREATE FUNCTION web_visitor(p_session bytea)
    RETURNS TABLE (person_id uuid, person_name text, person_time_zone text, person_admin boolean,
        person_date_style text, person_clock smallint, person_week_start smallint, person_units text, person_nickname text, person_theme text, person_bar text[])
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT t.id, t.name, t.time_zone, coalesce(l.admin, false),
        coalesce(r.date_style, 'words'), coalesce(r.clock, 24::smallint), coalesce(r.week_start, 1::smallint), coalesce(r.units, 'metric'),
        coalesce(n.name, ''), coalesce(r.theme, 'auto'), coalesce(r.bar, '{}')
    FROM public.web_session s JOIN public.tenant t ON t.id = s.tenant_id
    LEFT JOIN public.web_login l ON l.tenant_id = t.id
    LEFT JOIN public.region_setting r ON r.tenant_id = t.id
    LEFT JOIN public.nickname n ON n.tenant_id = t.id
    WHERE s.token_hash = p_session AND s.expires_at > now()
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION web_visitor(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION web_visitor(bytea) TO vitalsink_app;
GRANT CREATE ON SCHEMA public TO vitalsink_identity;
ALTER FUNCTION web_visitor(bytea) OWNER TO vitalsink_identity;
REVOKE CREATE ON SCHEMA public FROM vitalsink_identity;
