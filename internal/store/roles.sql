-- Prepares the database it is run in for a2p: the two roles, and who may connect. It can be run
-- again. Whoever runs it is a superuser, or owns the database and has CREATEDB and CREATEROLE, as
-- with a managed service. It sets no password. An administrator is one more login:
--   CREATE ROLE <name> LOGIN PASSWORD '...' IN ROLE a2p_admin;
DO $$
BEGIN
  -- Who owns the database can have made functions there that this would call, with these rights.
  PERFORM pg_catalog.set_config('search_path'::text, 'pg_catalog'::text, true);
  -- Before 15, everybody may create tables in the schema public.
  IF current_setting('server_version_num')::int < 150000 THEN
    RAISE EXCEPTION 'a2p needs PostgreSQL 15 or later';
  END IF;
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'a2p_admin') THEN
    CREATE ROLE a2p_admin NOLOGIN;
  END IF;
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'a2p_server') THEN
    CREATE ROLE a2p_server LOGIN;
  END IF;
  -- Only a member can give a database to a role. A superuser counts as one.
  IF NOT pg_has_role('a2p_admin', 'USAGE') THEN
    GRANT a2p_admin TO CURRENT_USER;
  END IF;
  EXECUTE format('REVOKE ALL ON DATABASE %I FROM PUBLIC', current_database());
  EXECUTE format('GRANT CONNECT ON DATABASE %I TO a2p_admin, a2p_server', current_database());
  EXECUTE format('ALTER DATABASE %I OWNER TO a2p_admin', current_database());
END
$$;
