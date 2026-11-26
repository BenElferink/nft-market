-- Trait facets per collection, derived from catalogue.assets and catalogue.listings
-- by the collection refresh (archived NFT-445). A row in collection_trait_facet_sets says
-- the policy's facets were computed, so an empty set differs from a pending one.
-- trait and value are unbounded publisher text: no btree key may contain them.
CREATE TABLE catalogue.collection_trait_facets (
 chain text NOT NULL,
 policy_id text NOT NULL,
 trait text NOT NULL,
 value text NOT NULL,
 count bigint NOT NULL
);
CREATE INDEX collection_trait_facets_policy ON catalogue.collection_trait_facets USING btree (chain, policy_id);
CREATE TABLE catalogue.collection_trait_facet_sets (
 chain text NOT NULL,
 policy_id text NOT NULL,
 refreshed_at timestamptz NOT NULL,
 CONSTRAINT collection_trait_facet_sets_pkey PRIMARY KEY (chain, policy_id)
);
REVOKE ALL ON catalogue.collection_trait_facets,catalogue.collection_trait_facet_sets FROM PUBLIC;
GRANT SELECT ON catalogue.collection_trait_facets,catalogue.collection_trait_facet_sets TO aggro_render_api,aggro_render_backup;
GRANT SELECT,INSERT,UPDATE,DELETE ON catalogue.collection_trait_facets,catalogue.collection_trait_facet_sets TO aggro_render_broker;
