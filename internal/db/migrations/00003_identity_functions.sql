-- +goose Up

-- The service must resolve tokens and pairing codes before it knows the tenant,
-- when row-level security still hides every row. Two functions do only that.
-- They run as a role of their own: forced row-level security also binds the
-- table owner, and this role can touch nothing but the columns granted below.
-- +goose StatementBegin
DO $$
BEGIN
    PERFORM pg_advisory_xact_lock(hashtext('vitalsink roles'));
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'vitalsink_identity') THEN
        CREATE ROLE vitalsink_identity NOLOGIN;
    END IF;
    -- Handing over a function needs SET on the new owner, which only superusers have by default.
    IF NOT pg_has_role(current_user, 'vitalsink_identity', 'SET') THEN
        GRANT vitalsink_identity TO CURRENT_USER WITH INHERIT FALSE, SET TRUE;
    END IF;
END $$;
-- +goose StatementEnd

GRANT USAGE ON SCHEMA public TO vitalsink_identity;
GRANT SELECT, INSERT, UPDATE (last_used_at) ON credential TO vitalsink_identity;
GRANT SELECT, UPDATE (attempts, redeemed_at) ON pairing_code TO vitalsink_identity;
CREATE POLICY identity ON credential TO vitalsink_identity USING (true);
CREATE POLICY identity ON pairing_code TO vitalsink_identity USING (true);

-- Returns no row for a token that is unknown, expired, revoked or meant for another adapter.
-- +goose StatementBegin
CREATE FUNCTION authenticate_token(p_token_hash bytea, p_adapter text)
    RETURNS TABLE (device_id uuid, device_tenant_id uuid)
    LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
    UPDATE public.credential c SET last_used_at = now()
    WHERE c.token_hash = p_token_hash AND c.adapter = p_adapter
        AND c.revoked_at IS NULL AND (c.expires_at IS NULL OR c.expires_at > now())
    RETURNING c.id, c.tenant_id;
$$;
-- +goose StatementEnd

-- Returns no row on any failure. It must not raise, or the counted attempt would roll back.
-- +goose StatementBegin
CREATE FUNCTION redeem_pairing_code(p_selector text, p_secret_hash bytea, p_adapter text, p_token_hash bytea)
    RETURNS TABLE (device_id uuid, device_tenant_id uuid)
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    code public.pairing_code;
    salt bytea := uuid_send(gen_random_uuid());
BEGIN
    -- The row lock makes a second device wait and then see redeemed_at.
    SELECT * INTO code FROM public.pairing_code p WHERE p.selector = p_selector FOR UPDATE;
    IF NOT FOUND OR code.redeemed_at IS NOT NULL OR code.attempts >= 5
        OR code.expires_at <= clock_timestamp() THEN
        RETURN;
    END IF;
    -- bytea comparison stops at the first difference. Hashing both sides with a
    -- random salt makes its timing useless, and the stored hash never leaves here.
    IF sha256(salt || code.secret_hash) IS DISTINCT FROM sha256(salt || p_secret_hash)
        OR code.adapter IS DISTINCT FROM p_adapter THEN
        UPDATE public.pairing_code p SET attempts = p.attempts + 1 WHERE p.selector = p_selector;
        RETURN;
    END IF;
    UPDATE public.pairing_code p SET redeemed_at = now() WHERE p.selector = p_selector;
    RETURN QUERY
        INSERT INTO public.credential AS c (tenant_id, adapter, label, token_hash)
        VALUES (code.tenant_id, code.adapter, code.label, p_token_hash)
        RETURNING c.id, c.tenant_id;
END $$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION authenticate_token(bytea, text),
    redeem_pairing_code(text, bytea, text, bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION authenticate_token(bytea, text),
    redeem_pairing_code(text, bytea, text, bytea) TO vitalsink_app;

-- A new owner needs CREATE on the schema, but only at the moment of the change.
GRANT CREATE ON SCHEMA public TO vitalsink_identity;
ALTER FUNCTION authenticate_token(bytea, text) OWNER TO vitalsink_identity;
ALTER FUNCTION redeem_pairing_code(text, bytea, text, bytea) OWNER TO vitalsink_identity;
REVOKE CREATE ON SCHEMA public FROM vitalsink_identity;
