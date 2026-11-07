CREATE INDEX CONCURRENTLY chain_history_datum_metadata_page ON catalogue.chain_history_outputs USING btree (((body ->> 'datum_hash'::text)), outref);
