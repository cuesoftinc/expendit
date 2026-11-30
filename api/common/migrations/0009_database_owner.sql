-- Hands the database to the role the service connects as. Aiven creates a database owned by its admin role,
-- and the IaC holds no database connection, so this runs from the service's own start in Cloud Run. It changes
-- the owner only when Postgres lets the connecting role do so (it may create databases and is, or is a member of,
-- the current owner) and is a no-op once it owns the database or when it may not.
DO $$
DECLARE
  current_owner oid;
BEGIN
  SELECT datdba INTO current_owner FROM pg_database WHERE datname = current_database();
  IF current_owner <> (SELECT oid FROM pg_roles WHERE rolname = current_user)
     AND pg_has_role(current_user, current_owner, 'MEMBER')
     AND (SELECT rolsuper OR rolcreatedb FROM pg_roles WHERE rolname = current_user) THEN
    EXECUTE format('ALTER DATABASE %I OWNER TO %I', current_database(), current_user);
  END IF;
END
$$;
