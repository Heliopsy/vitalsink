-- +goose Up

-- After a sign-in with the identity provider, the service knows the name of a person from its
-- settings and needs the id to start a session. The names stay hidden: it must already know
-- one, gets at most one row and nothing but the id. web_password does the same for people with
-- a password. So a bug can use this to act as a person whose name it knows, but not to list
-- people, change anything or become an administrator.
-- +goose StatementBegin
CREATE FUNCTION web_person(p_name text) RETURNS TABLE (person_id uuid)
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    SELECT t.id FROM public.tenant t WHERE t.name = p_name
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION web_person(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION web_person(text) TO vitalsink_app;
GRANT CREATE ON SCHEMA public TO vitalsink_identity;
ALTER FUNCTION web_person(text) OWNER TO vitalsink_identity;
REVOKE CREATE ON SCHEMA public FROM vitalsink_identity;
