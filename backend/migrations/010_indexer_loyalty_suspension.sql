-- Stable-history failure handling uses the existing one-way suspension helper.
-- Preserve the indexer's existing accounting grants; add no table privileges.
DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_indexer') THEN
  GRANT EXECUTE ON FUNCTION suspend_loyalty_program(text) TO aggro_indexer;
 END IF;
END $$;
