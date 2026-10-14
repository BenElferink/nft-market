// Generated from backend/openapi.json. Run pnpm api:generate; do not edit.
import type { operations } from "./schema.ts";
import { createTransport, type RequestOptions } from "./transport.ts";

export function createAPIClient(base: string, options: RequestOptions & { fetcher?: typeof fetch } = {}) {
 const transport = createTransport(base, options);
 return {
 publicConfig(input: RequestOptions & {  } = {}) { return transport<operations["publicConfig"]["responses"][200]["content"]["application/json"]>("GET", "/config", input); },
 home(input: RequestOptions & {  } = {}) { return transport<operations["home"]["responses"][200]["content"]["application/json"]>("GET", "/home", input); },
 listings(input: RequestOptions & {  } = {}) { return transport<operations["listings"]["responses"][200]["content"]["application/json"]>("GET", "/listings", input); },
 offers(input: RequestOptions & {  } = {}) { return transport<operations["offers"]["responses"][200]["content"]["application/json"]>("GET", "/offers", input); },
 collections(input: RequestOptions & { query?: operations["collections"]["parameters"]["query"] } = {}) { return transport<operations["collections"]["responses"][200]["content"]["application/json"]>("GET", "/collections", input); },
 collection(input: RequestOptions & { path: operations["collection"]["parameters"]["path"]; query?: operations["collection"]["parameters"]["query"] }) { return transport<operations["collection"]["responses"][200]["content"]["application/json"]>("GET", "/collections/{chain}/{policy}", input); },
 saveCollection(input: RequestOptions & { path: operations["saveCollection"]["parameters"]["path"]; body: operations["saveCollection"]["requestBody"]["content"]["application/json"] }) { return transport<operations["saveCollection"]["responses"][200]["content"]["application/json"]>("PUT", "/collections/{chain}/{policy}", input); },
 collectionDesk(input: RequestOptions & { path: operations["collectionDesk"]["parameters"]["path"]; query?: operations["collectionDesk"]["parameters"]["query"] }) { return transport<operations["collectionDesk"]["responses"][200]["content"]["application/json"]>("GET", "/collections/{chain}/{policy}/desk", input); },
 mintImage(input: RequestOptions & { path: operations["mintImage"]["parameters"]["path"] }) { return transport<operations["mintImage"]["responses"][200]["content"]["application/json"]>("GET", "/collections/{chain}/{policy}/mint-image", input); },
 asset(input: RequestOptions & { path: operations["asset"]["parameters"]["path"] }) { return transport<operations["asset"]["responses"][200]["content"]["application/json"]>("GET", "/assets/{chain}/{unit}", input); },
 owner(input: RequestOptions & { path: operations["owner"]["parameters"]["path"] }) { return transport<operations["owner"]["responses"][200]["content"]["application/json"]>("GET", "/assets/{chain}/{unit}/owner", input); },
 activity(input: RequestOptions & { query?: operations["activity"]["parameters"]["query"] } = {}) { return transport<operations["activity"]["responses"][200]["content"]["application/json"]>("GET", "/activity", input); },
 search(input: RequestOptions & { query?: operations["search"]["parameters"]["query"] } = {}) { return transport<operations["search"]["responses"][200]["content"]["application/json"]>("GET", "/search", input); },
 holdings(input: RequestOptions & { path: operations["holdings"]["parameters"]["path"]; query?: operations["holdings"]["parameters"]["query"] }) { return transport<operations["holdings"]["responses"][200]["content"]["application/json"]>("GET", "/wallet/{chain}/holdings", input); },
 walletListings(input: RequestOptions & { path: operations["walletListings"]["parameters"]["path"]; query?: operations["walletListings"]["parameters"]["query"] }) { return transport<operations["walletListings"]["responses"][200]["content"]["application/json"]>("GET", "/wallet/{chain}/listings", input); },
 adaRate(input: RequestOptions & {  } = {}) { return transport<operations["adaRate"]["responses"][200]["content"]["application/json"]>("GET", "/rates/ada-usd", input); },
 protocol(input: RequestOptions & {  } = {}) { return transport<operations["protocol"]["responses"][200]["content"]["application/json"]>("GET", "/chain/protocol", input); },
 datum(input: RequestOptions & { path: operations["datum"]["parameters"]["path"] }) { return transport<operations["datum"]["responses"][200]["content"]["application/json"]>("GET", "/chain/datum/{hash}", input); },
 script(input: RequestOptions & { path: operations["script"]["parameters"]["path"] }) { return transport<operations["script"]["responses"][200]["content"]["application/json"]>("GET", "/chain/script/{hash}", input); },
 transactionStatus(input: RequestOptions & { path: operations["transactionStatus"]["parameters"]["path"] }) { return transport<operations["transactionStatus"]["responses"][200]["content"]["application/json"]>("GET", "/chain/transactions/{hash}", input); },
 collectionBatch(input: RequestOptions & { body: operations["collectionBatch"]["requestBody"]["content"]["application/json"] }) { return transport<operations["collectionBatch"]["responses"][200]["content"]["application/json"]>("POST", "/collections/batch", input); },
 assetBatch(input: RequestOptions & { body: operations["assetBatch"]["requestBody"]["content"]["application/json"] }) { return transport<operations["assetBatch"]["responses"][200]["content"]["application/json"]>("POST", "/assets/batch", input); },
 resync(input: RequestOptions & { path: operations["resync"]["parameters"]["path"]; body: operations["resync"]["requestBody"]["content"]["application/json"] }) { return transport<operations["resync"]["responses"][200]["content"]["application/json"]>("POST", "/collections/{chain}/{policy}/resync", input); },
 utxos(input: RequestOptions & { body: operations["utxos"]["requestBody"]["content"]["application/json"] }) { return transport<operations["utxos"]["responses"][200]["content"]["application/json"]>("POST", "/chain/utxos", input); },
 evaluate(input: RequestOptions & { body: operations["evaluate"]["requestBody"]["content"]["application/json"] }) { return transport<operations["evaluate"]["responses"][200]["content"]["application/json"]>("POST", "/chain/evaluate", input); },
 validateTransaction(input: RequestOptions & { body: operations["validateTransaction"]["requestBody"]["content"]["application/json"] }) { return transport<operations["validateTransaction"]["responses"][200]["content"]["application/json"]>("POST", "/transactions/validate", input); },
 submitTransaction(input: RequestOptions & { body: operations["submitTransaction"]["requestBody"]["content"]["application/json"] }) { return transport<operations["submitTransaction"]["responses"][200]["content"]["application/json"]>("POST", "/transactions/submit", input); },
 uploadMedia(input: RequestOptions & { headers: operations["uploadMedia"]["parameters"]["header"]; body: FormData }) { return transport<operations["uploadMedia"]["responses"][200]["content"]["application/json"]>("POST", "/media/upload", input); },
 validateRegistry(input: RequestOptions & { body: operations["validateRegistry"]["requestBody"]["content"]["application/json"] }) { return transport<operations["validateRegistry"]["responses"][200]["content"]["application/json"]>("POST", "/registry/validate", input); },
 submitRegistry(input: RequestOptions & { body: operations["submitRegistry"]["requestBody"]["content"]["application/json"] }) { return transport<operations["submitRegistry"]["responses"][200]["content"]["application/json"]>("POST", "/registry/submit", input); },
 chainContext(input: RequestOptions & {  } = {}) { return transport<operations["chainContext"]["responses"][200]["content"]["application/json"]>("GET", "/chain/context", input); },
 recoverTransaction(input: RequestOptions & { path: operations["recoverTransaction"]["parameters"]["path"]; body: operations["recoverTransaction"]["requestBody"]["content"]["application/json"] }) { return transport<operations["recoverTransaction"]["responses"][200]["content"]["application/json"]>("POST", "/chain/transactions/{hash}/recovery", input); },
 sitemapRanges(input: RequestOptions & {  } = {}) { return transport<operations["sitemapRanges"]["responses"][200]["content"]["application/json"]>("GET", "/sitemap/ranges", input); },
 sitemapPage(input: RequestOptions & { query: operations["sitemapPage"]["parameters"]["query"] }) { return transport<operations["sitemapPage"]["responses"][200]["content"]["application/json"]>("GET", "/sitemap/page", input); },
 };
}
