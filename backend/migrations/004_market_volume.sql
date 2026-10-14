-- Existing installations already applied 001. Freeze sales mutations while
-- seeding the aggregate and installing its trigger, in this same transaction.
-- Old application images remain compatible: every sales writer uses it.
SET LOCAL lock_timeout='30s';
LOCK TABLE sales IN SHARE ROW EXCLUSIVE MODE;
CREATE TABLE market_volume_totals (
  chain text NOT NULL,
  policy_id text NOT NULL,
  volume_lovelace numeric NOT NULL DEFAULT 0,
  PRIMARY KEY(chain,policy_id)
);
INSERT INTO market_volume_totals(chain,policy_id,volume_lovelace)
 SELECT chain,collection_policy_id,sum(price_lovelace::numeric)
 FROM sales GROUP BY chain,collection_policy_id;

CREATE FUNCTION maintain_market_volume() RETURNS trigger LANGUAGE plpgsql
SET search_path=pg_catalog,public AS $$
DECLARE old_chain text; old_policy text; old_amount numeric := 0;
        new_chain text; new_policy text; new_amount numeric := 0;
        change record;
BEGIN
  IF TG_OP='TRUNCATE' THEN
    DELETE FROM public.market_volume_totals;
    RETURN NULL;
  END IF;
  IF TG_OP<>'INSERT' THEN
    old_chain := OLD.chain; old_policy := OLD.collection_policy_id;
    old_amount := OLD.price_lovelace::numeric;
  END IF;
  IF TG_OP<>'DELETE' THEN
    new_chain := NEW.chain; new_policy := NEW.collection_policy_id;
    new_amount := NEW.price_lovelace::numeric;
  END IF;
  -- Sorting both identities also bounds lock ordering for a corrected sale
  -- moving between policies; zero-delta redeliveries don't lock totals.
  FOR change IN
    SELECT chain,policy,sum(delta) AS delta FROM (
      VALUES (old_chain,old_policy,-old_amount),(new_chain,new_policy,new_amount)
    ) AS changes(chain,policy,delta) WHERE chain IS NOT NULL
    GROUP BY chain,policy HAVING sum(delta)<>0 ORDER BY chain,policy
  LOOP
    INSERT INTO public.market_volume_totals(chain,policy_id,volume_lovelace)
      VALUES(change.chain,change.policy,change.delta)
    ON CONFLICT(chain,policy_id) DO UPDATE
      SET volume_lovelace=market_volume_totals.volume_lovelace+EXCLUDED.volume_lovelace;
  END LOOP;
  RETURN NULL;
END;
$$;
CREATE TRIGGER sales_volume_row AFTER INSERT OR UPDATE OR DELETE ON sales
 FOR EACH ROW EXECUTE FUNCTION maintain_market_volume();
CREATE TRIGGER sales_volume_truncate AFTER TRUNCATE ON sales
 FOR EACH STATEMENT EXECUTE FUNCTION maintain_market_volume();
DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_indexer') THEN
  GRANT SELECT,INSERT,UPDATE,DELETE ON market_volume_totals TO aggro_indexer;
 END IF;
END $$;
