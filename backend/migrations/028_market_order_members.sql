-- Canonical books/events/sales keep one row per source order. Membership is a
-- search/projection index, never a copy or allocation of the order's price.
-- Offered/traded quantities are ledger Word64s. A requested native amount may
-- be a recipient sum across up to 256 physical outputs (256 * MaxUint64).
CREATE TABLE market_order_members (
 chain text NOT NULL, document_kind text NOT NULL CHECK(document_kind IN ('listings','offers')),
 document_id text NOT NULL, order_id text NOT NULL,
 role text NOT NULL CHECK(role IN ('offered','requested','requested-policy')),
 payout_index integer NOT NULL CHECK(payout_index >= -1),
 unit text NOT NULL, policy_id text NOT NULL CHECK(policy_id ~ '^[a-f0-9]{56}$'),
 quantity text NOT NULL CHECK(quantity ~ '^[1-9][0-9]{0,23}$' AND quantity::numeric<=CASE WHEN role='offered' THEN 18446744073709551615 ELSE 4722366482869645213440 END),
 PRIMARY KEY(chain,document_kind,document_id,role,payout_index,unit,policy_id),
 CHECK((role='requested-policy' AND unit='') OR (unit ~ '^[a-f0-9]{56}([a-f0-9]{2}){0,32}$' AND left(unit,56)=policy_id))
);
CREATE INDEX market_order_members_unit ON market_order_members(chain,unit,document_kind,document_id);
CREATE INDEX market_order_members_policy ON market_order_members(chain,policy_id,document_kind,document_id);
CREATE INDEX market_order_members_identity ON market_order_members(chain,order_id);

CREATE TABLE sale_members (
 chain text NOT NULL, sale_id text NOT NULL, unit text NOT NULL CHECK(unit ~ '^[a-f0-9]{56}([a-f0-9]{2}){0,32}$'),
 policy_id text NOT NULL CHECK(policy_id=left(unit,56)),
 quantity text NOT NULL CHECK(quantity ~ '^[1-9][0-9]{0,23}$' AND quantity::numeric<=4722366482869645213440),
 PRIMARY KEY(chain,sale_id,unit)
);
CREATE INDEX sale_members_unit ON sale_members(chain,unit,sale_id);
CREATE INDEX sale_members_policy ON sale_members(chain,policy_id,sale_id);

CREATE TABLE activity_members (
 chain text NOT NULL, activity_id text NOT NULL,
 role text NOT NULL CHECK(role IN ('offered','requested','requested-policy','traded')),
 payout_index integer NOT NULL CHECK(payout_index >= -1),
 unit text NOT NULL, policy_id text NOT NULL CHECK(policy_id ~ '^[a-f0-9]{56}$'),
 quantity text NOT NULL CHECK(quantity ~ '^[1-9][0-9]{0,23}$' AND quantity::numeric<=CASE WHEN role='offered' THEN 18446744073709551615 ELSE 4722366482869645213440 END),
 PRIMARY KEY(chain,activity_id,role,payout_index,unit,policy_id),
 CHECK((role='requested-policy' AND unit='') OR (unit ~ '^[a-f0-9]{56}([a-f0-9]{2}){0,32}$' AND left(unit,56)=policy_id))
);
CREATE INDEX activity_members_unit ON activity_members(chain,unit,activity_id);
CREATE INDEX activity_members_policy ON activity_members(chain,policy_id,activity_id);

-- Manifest quantities are already authenticated and validated by protocol
-- decoding. Constraints also prevent malformed raw membership from being stored.
CREATE FUNCTION market_manifest_members(manifest jsonb)
 RETURNS TABLE(role text,payout_index integer,unit text,policy_id text,quantity text)
 LANGUAGE sql IMMUTABLE SET search_path=pg_catalog,public AS $$
 SELECT 'offered',-1,a->>'unit',left(a->>'unit',56),a->>'quantity'
 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(manifest->'offered')='array' THEN manifest->'offered' ELSE '[]'::jsonb END) a
 UNION ALL
 SELECT 'requested',(p->>'payoutIndex')::integer,a->>'unit',left(a->>'unit',56),a->>'quantity'
 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(manifest->'obligations')='array' THEN manifest->'obligations' ELSE '[]'::jsonb END) p
 CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(p->'exact'->'assets')='array' THEN p->'exact'->'assets' ELSE '[]'::jsonb END) a
 UNION ALL
 SELECT 'requested-policy',(p->>'payoutIndex')::integer,'',a->>'policyId',a->>'quantity'
 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(manifest->'obligations')='array' THEN manifest->'obligations' ELSE '[]'::jsonb END) p
 CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(p->'wildcards')='array' THEN p->'wildcards' ELSE '[]'::jsonb END) a;
$$;

CREATE FUNCTION maintain_market_order_members() RETURNS trigger LANGUAGE plpgsql
 SET search_path=pg_catalog,public AS $$
BEGIN
 IF TG_OP='TRUNCATE' THEN
  DELETE FROM public.market_order_members WHERE document_kind=TG_TABLE_NAME;
  RETURN NULL;
 END IF;
 IF TG_OP<>'INSERT' THEN
  DELETE FROM public.market_order_members WHERE chain=OLD.chain AND document_kind=TG_TABLE_NAME AND document_id=OLD.id;
 END IF;
 IF TG_OP<>'DELETE' AND jsonb_typeof(NEW.body->'marketOrder')='object' THEN
  INSERT INTO public.market_order_members
   SELECT NEW.chain,TG_TABLE_NAME,NEW.id,NEW.body->'marketOrder'->>'orderId',m.*
   FROM public.market_manifest_members(NEW.body->'marketOrder') m;
 END IF;
 RETURN NULL;
END;
$$;
CREATE TRIGGER listings_members_row AFTER INSERT OR UPDATE OR DELETE ON listings FOR EACH ROW EXECUTE FUNCTION maintain_market_order_members();
CREATE TRIGGER offers_members_row AFTER INSERT OR UPDATE OR DELETE ON offers FOR EACH ROW EXECUTE FUNCTION maintain_market_order_members();
CREATE TRIGGER listings_members_truncate AFTER TRUNCATE ON listings FOR EACH STATEMENT EXECUTE FUNCTION maintain_market_order_members();
CREATE TRIGGER offers_members_truncate AFTER TRUNCATE ON offers FOR EACH STATEMENT EXECUTE FUNCTION maintain_market_order_members();

CREATE FUNCTION maintain_sale_members() RETURNS trigger LANGUAGE plpgsql
 SET search_path=pg_catalog,public AS $$
BEGIN
 IF TG_OP='TRUNCATE' THEN DELETE FROM public.sale_members; RETURN NULL; END IF;
 IF TG_OP<>'INSERT' THEN DELETE FROM public.sale_members WHERE chain=OLD.chain AND sale_id=OLD.id; END IF;
 IF TG_OP<>'DELETE' THEN
  INSERT INTO public.sale_members
   SELECT NEW.chain,NEW.id,a->>'unit',left(a->>'unit',56),a->>'quantity'
   FROM jsonb_array_elements(CASE WHEN jsonb_typeof(NEW.body->'members')='array' THEN NEW.body->'members' ELSE '[]'::jsonb END) a;
 END IF;
 RETURN NULL;
END;
$$;
CREATE TRIGGER sales_members_row AFTER INSERT OR UPDATE OR DELETE ON sales FOR EACH ROW EXECUTE FUNCTION maintain_sale_members();
CREATE TRIGGER sales_members_truncate AFTER TRUNCATE ON sales FOR EACH STATEMENT EXECUTE FUNCTION maintain_sale_members();

CREATE FUNCTION maintain_activity_members() RETURNS trigger LANGUAGE plpgsql
 SET search_path=pg_catalog,public AS $$
BEGIN
 IF TG_OP='TRUNCATE' THEN DELETE FROM public.activity_members; RETURN NULL; END IF;
 IF TG_OP<>'INSERT' THEN DELETE FROM public.activity_members WHERE chain=OLD.chain AND activity_id=OLD.id; END IF;
 IF TG_OP<>'DELETE' THEN
  INSERT INTO public.activity_members
   SELECT NEW.chain,NEW.id,m.* FROM public.market_manifest_members(NEW.body->'marketOrder') m
   UNION ALL
   SELECT NEW.chain,NEW.id,'traded',-1,a->>'unit',left(a->>'unit',56),a->>'quantity'
   FROM jsonb_array_elements(CASE WHEN jsonb_typeof(NEW.body->'members')='array' THEN NEW.body->'members' ELSE '[]'::jsonb END) a;
 END IF;
 RETURN NULL;
END;
$$;
CREATE TRIGGER activity_members_row AFTER INSERT OR UPDATE OR DELETE ON activity FOR EACH ROW EXECUTE FUNCTION maintain_activity_members();
CREATE TRIGGER activity_members_truncate AFTER TRUNCATE ON activity FOR EACH STATEMENT EXECUTE FUNCTION maintain_activity_members();

-- A manifest is also useful for an ordinary singleton NFT. Price comparability
-- requires both one contractual target and independent catalog supply evidence;
-- a raw requested/source quantity of one never establishes that supply.
CREATE FUNCTION market_order_scalar_nft_price(doc jsonb) RETURNS boolean
 LANGUAGE plpgsql STABLE SET search_path=pg_catalog,public AS $$
DECLARE m jsonb:=doc->'marketOrder'; s jsonb; original_assets jsonb; offered jsonb;
 p jsonb; a jsonb; w jsonb; rows jsonb; exact_assets jsonb; wildcards jsonb;
 target text:=''; wildcard_policy text:=''; native_count numeric:=0; wildcard_count numeric:=0;
 ada numeric:=0; price numeric; original_ada numeric; target_is_source boolean:=false;
 members jsonb; member_unit text;
BEGIN
 IF jsonb_typeof(m) IS DISTINCT FROM 'object' OR m->>'version' IS DISTINCT FROM '1' OR m->>'network' IS DISTINCT FROM 'mainnet'
  OR COALESCE(doc->>'recoveryOnly','false')='true' OR doc ? 'nativePrice'
  OR doc ? 'priceAssets' OR doc ? 'amountAssets' THEN RETURN false; END IF;
 s:=m->'source';
 IF jsonb_typeof(s) IS DISTINCT FROM 'object' OR COALESCE(s->>'address','')=''
  OR COALESCE(s->>'datumHash','') !~ '^[a-f0-9]{64}$'
  OR COALESCE(s#>>'{ref,txHash}','') !~ '^[a-f0-9]{64}$'
  OR COALESCE(s#>>'{ref,index}','') !~ '^[0-9]{1,5}$' THEN RETURN false; END IF;
 IF (s#>>'{ref,index}')::numeric>65535 OR COALESCE(m->>'profile','') !~ '^[a-z][a-z0-9-]{0,63}$'
  OR m->>'orderId' IS DISTINCT FROM (m->>'profile')||':'||(s#>>'{ref,txHash}')||'#'||(s#>>'{ref,index}')
  OR COALESCE(s#>>'{value,lovelace}','') !~ '^[1-9][0-9]{0,19}$'
  OR COALESCE(doc->>'priceLovelace',doc->>'amountLovelace','') !~ '^[1-9][0-9]{0,23}$' THEN RETURN false; END IF;
 original_ada:=(s#>>'{value,lovelace}')::numeric;
 price:=COALESCE(doc->>'priceLovelace',doc->>'amountLovelace')::numeric;
 IF original_ada>18446744073709551615 OR price>4722366482869645213440 THEN RETURN false; END IF;
 original_assets:=COALESCE(s#>'{value,assets}','[]'::jsonb); offered:=m->'offered'; rows:=m->'obligations';
 IF jsonb_typeof(original_assets) IS DISTINCT FROM 'array' OR jsonb_typeof(offered) IS DISTINCT FROM 'array'
  OR jsonb_typeof(rows) IS DISTINCT FROM 'array' THEN RETURN false; END IF;
 IF jsonb_array_length(original_assets)>256 OR jsonb_array_length(offered)>1
  OR jsonb_array_length(rows)<1 OR jsonb_array_length(rows)>80 THEN RETURN false; END IF;
 FOR a IN SELECT value FROM jsonb_array_elements(original_assets) LOOP
  IF COALESCE(a->>'unit','') !~ '^[a-f0-9]{56}([a-f0-9]{2}){0,32}$'
   OR COALESCE(a->>'quantity','') !~ '^[1-9][0-9]{0,19}$' THEN RETURN false; END IF;
  IF (a->>'quantity')::numeric>18446744073709551615 THEN RETURN false; END IF;
 END LOOP;
 IF jsonb_array_length(offered)=1 THEN
  target:=offered->0->>'unit';
  IF COALESCE(target,'') !~ '^[a-f0-9]{56}([a-f0-9]{2}){0,32}$' OR offered->0->>'quantity' IS DISTINCT FROM '1' THEN RETURN false; END IF;
  SELECT EXISTS(SELECT FROM jsonb_array_elements(original_assets) AS original(value) WHERE original.value->>'unit'=target AND original.value->>'quantity'='1') INTO target_is_source;
  IF NOT target_is_source THEN RETURN false; END IF;
 ELSE
  IF jsonb_array_length(original_assets)<>0 OR price<>original_ada THEN RETURN false; END IF;
 END IF;
 FOR p IN SELECT value FROM jsonb_array_elements(rows) LOOP
  IF COALESCE(p#>>'{exact,lovelace}','') !~ '^(0|[1-9][0-9]{0,23})$' THEN RETURN false; END IF;
  ada:=ada+(p#>>'{exact,lovelace}')::numeric;
  exact_assets:=COALESCE(p#>'{exact,assets}','[]'::jsonb);wildcards:=COALESCE(p->'wildcards','[]'::jsonb);
  IF jsonb_typeof(exact_assets) IS DISTINCT FROM 'array' OR jsonb_typeof(wildcards) IS DISTINCT FROM 'array' THEN RETURN false; END IF;
  IF jsonb_array_length(exact_assets)>256 OR jsonb_array_length(wildcards)>256 THEN RETURN false; END IF;
  FOR a IN SELECT value FROM jsonb_array_elements(exact_assets) LOOP
   IF jsonb_array_length(offered)<>0 OR COALESCE(a->>'unit','') !~ '^[a-f0-9]{56}([a-f0-9]{2}){0,32}$'
    OR a->>'quantity' IS DISTINCT FROM '1' OR target<>'' AND target<>a->>'unit' THEN RETURN false; END IF;
   target:=a->>'unit';native_count:=native_count+1;
  END LOOP;
  FOR w IN SELECT value FROM jsonb_array_elements(wildcards) LOOP
   IF jsonb_array_length(offered)<>0 OR COALESCE(w->>'policyId','') !~ '^[a-f0-9]{56}$'
    OR w->>'quantity' IS DISTINCT FROM '1' OR wildcard_policy<>'' AND wildcard_policy<>w->>'policyId' THEN RETURN false; END IF;
   wildcard_policy:=w->>'policyId';wildcard_count:=wildcard_count+1;
  END LOOP;
 END LOOP;
 IF jsonb_array_length(offered)=1 THEN
  IF ada<>price THEN RETURN false; END IF;
 ELSIF native_count+wildcard_count<>1 OR ada>=price THEN RETURN false;
 END IF;
 -- A settlement must prove the actual one traded member as well as its request.
 members:=doc->'members';
 IF members IS NOT NULL THEN
  IF jsonb_typeof(members) IS DISTINCT FROM 'array' THEN RETURN false; END IF;
  IF jsonb_array_length(members)<>1 OR members->0->>'quantity' IS DISTINCT FROM '1' THEN RETURN false; END IF;
  member_unit:=members->0->>'unit';
  IF target<>'' AND member_unit IS DISTINCT FROM target OR wildcard_policy<>'' AND left(member_unit,56) IS DISTINCT FROM wildcard_policy THEN RETURN false; END IF;
  target:=member_unit;wildcard_policy:='';
 END IF;
 RETURN EXISTS(SELECT FROM public.assets catalog WHERE catalog.chain='cardano' AND catalog.quantity='1'
  AND ((target<>'' AND catalog.unit=target) OR (wildcard_policy<>'' AND catalog.policy_id=wildcard_policy))
  AND left(lower(catalog.asset_name),8) NOT IN ('000643b0','0014df10','001bc280'));
END;
$$;

CREATE FUNCTION market_order_price_scope(doc jsonb) RETURNS jsonb
 LANGUAGE sql STABLE SET search_path=pg_catalog,public AS $$
 SELECT CASE WHEN jsonb_typeof(doc->'marketOrder')='object'
  THEN doc||jsonb_build_object('priceScope',CASE WHEN public.market_order_scalar_nft_price(doc) THEN 'asset' ELSE 'order' END)
  ELSE doc END;
$$;

-- Asset projections retain the canonical id/outref and advertised raw source
-- quantity. Catalog metadata does not turn a source quantity into global supply.
CREATE VIEW market_listing_assets WITH (security_invoker=true) AS
 SELECT l.chain,l.id,l.collection_policy_id,l.unit,l.seller,l.seller_stake,l.price_num,l.listed_at_ms,l.needs_meta,l.run_id,l.body
 FROM listings l WHERE NOT(l.body ? 'marketOrder')
 UNION ALL
 SELECT l.chain,l.id,m.policy_id,m.unit,l.seller,l.seller_stake,l.price_num,l.listed_at_ms,l.needs_meta,l.run_id,
 (l.body-ARRAY['name','image','files','description','traits']) || jsonb_build_object(
  'orderId',m.order_id,'projectionId',l.id||':'||m.unit,'priceScope',CASE WHEN public.market_order_scalar_nft_price(l.body) THEN 'asset' ELSE 'order' END,'collectionPolicyId',m.policy_id,
  'asset',jsonb_build_object('unit',m.unit,'policyId',m.policy_id,'assetName',substr(m.unit,57),'quantity',m.quantity),
  'name',COALESCE(NULLIF(a.name,''),substr(m.unit,57)),'image',COALESCE(a.image,''))
  || jsonb_strip_nulls(jsonb_build_object('files',a.body->'files','description',a.body->'description','traits',a.body->'traits'))
 FROM market_order_members m JOIN listings l ON l.chain=m.chain AND l.id=m.document_id
 LEFT JOIN assets a ON a.chain=l.chain AND a.unit=m.unit
 WHERE m.document_kind='listings' AND m.role='offered' AND l.body ? 'marketOrder';

CREATE VIEW market_offer_targets WITH (security_invoker=true) AS
 SELECT o.chain,o.id,o.policy_id,o.unit,o.kind,o.run_id,o.amount_lovelace,o.body
 FROM offers o WHERE NOT(o.body ? 'marketOrder')
 UNION ALL
 SELECT o.chain,o.id,m.policy_id,m.unit,CASE WHEN m.unit='' THEN 'collection' ELSE 'asset' END,
 o.run_id,o.amount_lovelace,(o.body-'assetName') || jsonb_build_object(
  'orderId',o.body->'marketOrder'->>'orderId','projectionId',o.id||':'||CASE WHEN m.unit='' THEN 'policy:'||m.policy_id ELSE m.unit END,'priceScope',CASE WHEN public.market_order_scalar_nft_price(o.body) THEN 'asset' ELSE 'order' END,'policyId',m.policy_id,
  'kind',CASE WHEN m.unit='' THEN 'collection' ELSE 'asset' END)
  || CASE WHEN m.unit<>'' THEN jsonb_build_object('assetName',substr(m.unit,57)) ELSE '{}'::jsonb END
 FROM (SELECT DISTINCT chain,document_id,unit,policy_id FROM market_order_members WHERE document_kind='offers' AND role IN ('requested','requested-policy')) m
 JOIN offers o ON o.chain=m.chain AND o.id=m.document_id WHERE o.body ? 'marketOrder';

CREATE VIEW market_sale_assets WITH (security_invoker=true) AS
 SELECT s.chain,s.id,s.collection_policy_id,s.unit,s.sold_at_ms,s.price_lovelace,s.body
 FROM sales s WHERE COALESCE(s.body->>'priceScope','')<>'order'
 UNION ALL
 SELECT s.chain,s.id,m.policy_id,m.unit,s.sold_at_ms,s.price_lovelace,
 (s.body-ARRAY['name','image']) || jsonb_build_object(
  'projectionId',s.id||':'||m.unit,'collectionPolicyId',m.policy_id,'asset',jsonb_build_object('unit',m.unit,'policyId',m.policy_id,'assetName',substr(m.unit,57),'quantity',m.quantity),
  'name',COALESCE(NULLIF(a.name,''),substr(m.unit,57)),'image',COALESCE(a.image,''))
 FROM sale_members m JOIN sales s ON s.chain=m.chain AND s.id=m.sale_id
 LEFT JOIN assets a ON a.chain=s.chain AND a.unit=m.unit WHERE s.body->>'priceScope'='order';

-- Broad NFT grids require catalog supply; a raw source quantity of one is not
-- evidence of global uniqueness. Direct asset/token routes use the views above.
CREATE VIEW market_listing_cards WITH (security_invoker=true) AS
 SELECT l.chain,l.id,COALESCE(p.collection_policy_id,l.collection_policy_id) AS collection_policy_id,
 COALESCE(p.unit,l.unit) AS unit,l.seller,l.seller_stake,l.price_num,l.listed_at_ms,l.needs_meta,l.run_id,
 COALESCE(p.body,l.body) AS body FROM listings l
 LEFT JOIN LATERAL (
  SELECT projected.unit,projected.collection_policy_id,projected.body FROM market_listing_assets projected
  JOIN assets a ON a.chain=projected.chain AND a.unit=projected.unit
  WHERE projected.chain=l.chain AND projected.id=l.id AND l.body ? 'marketOrder' AND a.quantity='1'
   AND left(lower(a.asset_name),8) NOT IN ('000643b0','0014df10','001bc280')
  ORDER BY projected.unit LIMIT 1
 ) p ON (l.body ? 'marketOrder')
 WHERE NOT(l.body ? 'marketOrder') OR p.unit IS NOT NULL;
CREATE VIEW market_sale_cards WITH (security_invoker=true) AS
 SELECT s.chain,s.id,s.collection_policy_id,COALESCE(p.unit,s.unit) AS unit,s.sold_at_ms,s.price_lovelace,
 COALESCE(p.body,s.body)||jsonb_build_object('collectionPolicyId',s.collection_policy_id) AS body FROM sales s
 LEFT JOIN LATERAL (
  SELECT projected.unit,projected.body FROM market_sale_assets projected
  JOIN assets a ON a.chain=projected.chain AND a.unit=projected.unit
  WHERE projected.chain=s.chain AND projected.id=s.id AND s.body->>'priceScope'='order' AND a.quantity='1'
   AND left(lower(a.asset_name),8) NOT IN ('000643b0','0014df10','001bc280')
  ORDER BY projected.unit LIMIT 1
 ) p ON (s.body->>'priceScope'='order')
 WHERE COALESCE(s.body->>'priceScope','')<>'order' OR p.unit IS NOT NULL;

DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_api') THEN
  GRANT SELECT ON market_order_members,sale_members,activity_members,market_listing_assets,market_offer_targets,market_sale_assets,market_listing_cards,market_sale_cards TO aggro_api;
 END IF;
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_indexer') THEN
  GRANT SELECT,INSERT,UPDATE,DELETE ON market_order_members,sale_members,activity_members TO aggro_indexer;
  GRANT SELECT ON market_listing_assets,market_offer_targets,market_sale_assets,market_listing_cards,market_sale_cards TO aggro_indexer;
 END IF;
END $$;
