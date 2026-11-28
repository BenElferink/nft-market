export type AssetMetadataValue = null | boolean | number | string | AssetMetadataValue[] | {
    [key: string]: AssetMetadataValue;
};
export interface paths {
    "/config": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** publicConfig */
        get: operations["publicConfig"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/home": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** home */
        get: operations["home"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/protocol": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Public protocol facts grouped by chain: indexed tip, venue status and liquidity */
        get: operations["protocolOverview"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/listings": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** listings */
        get: operations["listings"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/offers": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** offers */
        get: operations["offers"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/collections": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Browse all NFT collections; query and ordering apply before bounded pagination */
        get: operations["collections"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/collections/{chain}/{policy}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** collection */
        get: operations["collection"];
        /** saveCollection */
        put: operations["saveCollection"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/collections/{chain}/{policy}/desk": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Browse collection assets or offers; query and ordering apply before bounded pagination */
        get: operations["collectionDesk"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/collections/{chain}/{policy}/mint-image": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** mintImage */
        get: operations["mintImage"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/assets/{chain}/{unit}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** asset */
        get: operations["asset"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/assets/{chain}/{unit}/owner": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** owner */
        get: operations["owner"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/activity": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** activity */
        get: operations["activity"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/search": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** search */
        get: operations["search"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/wallet/{chain}/holdings": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** holdings */
        get: operations["holdings"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/wallet/{chain}/listings": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** walletListings */
        get: operations["walletListings"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/rates/ada-usd": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** adaRate */
        get: operations["adaRate"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/chain/protocol": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** protocol */
        get: operations["protocol"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/chain/datum/{hash}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** datum */
        get: operations["datum"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/chain/script/{hash}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** script */
        get: operations["script"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/chain/transactions/{hash}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** transactionStatus */
        get: operations["transactionStatus"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/collections/batch": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** collectionBatch */
        post: operations["collectionBatch"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/assets/batch": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** assetBatch */
        post: operations["assetBatch"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/collections/{chain}/{policy}/resync": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** resync */
        post: operations["resync"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/chain/utxos": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** utxos */
        post: operations["utxos"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/chain/evaluate": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** evaluate */
        post: operations["evaluate"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/transactions/validate": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** validateTransaction */
        post: operations["validateTransaction"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/transactions/submit": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** submitTransaction */
        post: operations["submitTransaction"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/media/upload": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** uploadMedia */
        post: operations["uploadMedia"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/media/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["media"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/registry/validate": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** validateRegistry */
        post: operations["validateRegistry"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/registry/submit": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** submitRegistry */
        post: operations["submitRegistry"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/chain/context": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Verified network clock and bounded live block tip */
        get: operations["chainContext"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/chain/transactions/{hash}/recovery": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        post: operations["recoverTransaction"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/sitemap/ranges": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["sitemapRanges"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/sitemap/page": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["sitemapPage"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/loyalty/challenge": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** loyaltyChallenge */
        post: operations["loyaltyChallenge"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/loyalty/verify": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** loyaltyVerify */
        post: operations["loyaltyVerify"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/loyalty/summary": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** loyaltySummary */
        post: operations["loyaltySummary"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/loyalty/quote": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** loyaltyQuote */
        post: operations["loyaltyQuote"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/loyalty/holder/challenge": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** loyaltyPaymentChallenge */
        post: operations["loyaltyPaymentChallenge"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/loyalty/holder/verify": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** loyaltyPaymentVerify */
        post: operations["loyaltyPaymentVerify"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/ipfs/{content}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Stream IPFS media through the free public gateway
         * @description One browser request. The fixed public Pinata gateway is the only upstream. No credentials, provider fallback or automatic retries. Interactive content is sandboxed. At most 16 upstream transfers and 64 waiting requests per replica; 600 requests/minute per client IP.
         */
        get: {
            parameters: {
                query?: {
                    /** @description Optional display filename; the only supported query parameter. */
                    filename?: string;
                };
                header?: {
                    /** @description Single byte range only. Entire object and response must fit 64 MiB. */
                    Range?: string;
                };
                path: {
                    /** @description CIDv0 or canonical base32 CIDv1 followed by optional slash-separated, percent-encoded filename segments. No encoded separators or traversal. */
                    content: string;
                };
                cookie?: never;
            };
            requestBody?: never;
            responses: {
                /** @description IPFS bytes from the free public Pinata gateway without credentials. Cached for 300 seconds. Provider headers are never exposed. */
                200: {
                    headers: {
                        [name: string]: unknown;
                    };
                    content: {
                        "*/*": string;
                    };
                };
                /** @description Validated partial content */
                206: {
                    headers: {
                        [name: string]: unknown;
                    };
                    content: {
                        "*/*": string;
                    };
                };
                /** @description Invalid CID, encoded path or query */
                400: {
                    headers: {
                        [name: string]: unknown;
                    };
                    content?: never;
                };
                /** @description Origin rejected */
                403: {
                    headers: {
                        [name: string]: unknown;
                    };
                    content?: never;
                };
                /** @description Malformed or unsupported byte range */
                416: {
                    headers: {
                        [name: string]: unknown;
                    };
                    content?: never;
                };
                /** @description Media admission limit; Retry-After supplied */
                429: {
                    headers: {
                        [name: string]: unknown;
                    };
                    content?: never;
                };
                /** @description Both gateways unavailable or invalid upstream content */
                502: {
                    headers: {
                        [name: string]: unknown;
                    };
                    content?: never;
                };
                /** @description Admission service unavailable */
                503: {
                    headers: {
                        [name: string]: unknown;
                    };
                    content?: never;
                };
            };
        };
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        /** Inspect IPFS media without streaming its body */
        head: {
            parameters: {
                query?: {
                    /** @description Optional display filename; the only supported query parameter. */
                    filename?: string;
                };
                header?: {
                    /** @description Single byte range only. Entire object and response must fit 64 MiB. */
                    Range?: string;
                };
                path: {
                    /** @description CIDv0 or canonical base32 CIDv1 followed by optional slash-separated, percent-encoded filename segments. No encoded separators or traversal. */
                    content: string;
                };
                cookie?: never;
            };
            requestBody?: never;
            responses: {
                /** @description IPFS bytes from the free public Pinata gateway without credentials. Cached for 300 seconds. Provider headers are never exposed. */
                200: {
                    headers: {
                        [name: string]: unknown;
                    };
                    content?: never;
                };
                /** @description Validated partial content */
                206: {
                    headers: {
                        [name: string]: unknown;
                    };
                    content?: never;
                };
                /** @description Invalid CID, encoded path or query */
                400: {
                    headers: {
                        [name: string]: unknown;
                    };
                    content?: never;
                };
                /** @description Origin rejected */
                403: {
                    headers: {
                        [name: string]: unknown;
                    };
                    content?: never;
                };
                /** @description Malformed or unsupported byte range */
                416: {
                    headers: {
                        [name: string]: unknown;
                    };
                    content?: never;
                };
                /** @description Media admission limit; Retry-After supplied */
                429: {
                    headers: {
                        [name: string]: unknown;
                    };
                    content?: never;
                };
                /** @description Both gateways unavailable or invalid upstream content */
                502: {
                    headers: {
                        [name: string]: unknown;
                    };
                    content?: never;
                };
                /** @description Admission service unavailable */
                503: {
                    headers: {
                        [name: string]: unknown;
                    };
                    content?: never;
                };
            };
        };
        patch?: never;
        trace?: never;
    };
    "/activity/page": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Paginated market activity */
        get: operations["activityPage"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/listings/page": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Chronological keyset pages of listings */
        get: operations["listingsPage"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/sales/page": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Chronological keyset pages of sales */
        get: operations["salesPage"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/transactions/prepare": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Resolve live foreign order or exact-source listing terms before confirmation */
        post: operations["prepareTransaction"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/listings/{id}/auction-bids": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Find qualified existing bids for an authenticated auction */
        get: operations["auctionBids"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/offers/{id}/activity-escrows": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Find current authenticated existing Activity escrows and their counter */
        get: operations["activityEscrows"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/market/activity-escrows": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Find current authenticated existing Activity escrows without an asset or owner target */
        get: operations["marketActivityEscrows"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/wallet/{chain}/offers": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Indexed existing offers owned by validated payment-address hints */
        get: operations["walletOffers"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
}
export type webhooks = Record<string, never>;
export interface components {
    schemas: {
        UtxoRef: {
            txHash: string;
            index: number;
        };
        AssetRef: {
            policyId: string;
            assetName: string;
            unit: string;
            quantity?: string;
            decimals?: number;
        };
        AssetTrait: {
            trait: string;
            value: string;
        };
        AssetMedia: {
            /** @description Media reference for one file of the NFT. It is a content reference, not necessarily a browser-fetchable URL: IPFS media is stored as ipfs://{cid}[/path][?filename=...] (rows written before #251 may still hold a gateway https URL), other values are https URLs or this API's /media/{id}. Render it through this API: /ipfs/asset/{unit}/{variant} when a unit is known, otherwise /ipfs/{cid}[/path]. */
            src: string;
            mime?: string;
            name?: string;
        };
        Listing: {
            id: string;
            venue: components["schemas"]["Venue"];
            chain?: components["schemas"]["ChainId"];
            utxo: components["schemas"]["UtxoRef"];
            asset: components["schemas"]["AssetRef"];
            name: string;
            /** @description Media reference for the listed NFT. It is a content reference, not necessarily a browser-fetchable URL: IPFS media is stored as ipfs://{cid}[/path][?filename=...] (rows written before #251 may still hold a gateway https URL), other values are https URLs or this API's /media/{id}. Render it through this API: /ipfs/asset/{unit}/{variant} when a unit is known, otherwise /ipfs/{cid}[/path]. */
            image: string;
            files?: components["schemas"]["AssetMedia"][];
            priceLovelace: string;
            seller: string;
            collectionPolicyId: string;
            listedAt?: string;
            description?: string;
            traits?: components["schemas"]["AssetTrait"][];
            /** @description Reviewed script deployment identity. Display metadata is independently checked against live inputs. */
            marketProfile?: string;
            marketAddress?: string;
            marketTerms?: components["schemas"]["MarketTerms"];
            /** @description Authenticated source datum cancellation key. It can be a stake key for Wayup; never grants authority without live revalidation. */
            marketOwnerKey?: string;
            nativePrice?: components["schemas"]["NativePrice"];
            /** @description Exact chosen native payment quantities in the prepared transaction. */
            priceAssets?: components["schemas"]["NativeAssetAmount"][];
            /** @description Authenticated owner recovery only. The zero ADA price is not a sale quote. Buying, cart selection and offers are unavailable for this order form. */
            recoveryOnly?: boolean;
            marketOrder?: components["schemas"]["MarketOrderManifest"];
            /** @description Presentation identity for an asset or policy membership; canonical order identity and source outref remain unchanged. */
            projectionId?: string;
            /** @enum {string} */
            priceScope?: "asset" | "order";
            auction?: components["schemas"]["MarketAuctionState"];
            cnftClose?: components["schemas"]["CNFTCloseState"];
            metadata?: components["schemas"]["AssetMetadata"];
        };
        Offer: {
            id: string;
            venue: components["schemas"]["Venue"];
            chain?: components["schemas"]["ChainId"];
            utxo: components["schemas"]["UtxoRef"];
            /** @enum {string} */
            kind: "asset" | "collection";
            policyId: string;
            assetName?: string;
            amountLovelace: string;
            offeror: string;
            /** @description Reviewed script deployment identity. Display metadata is independently checked against live inputs. */
            marketProfile?: string;
            marketAddress?: string;
            marketTerms?: components["schemas"]["MarketTerms"];
            /** @description Actual native asset proceeds escrowed in the existing offer, separate from amountLovelace. */
            amountAssets?: components["schemas"]["NativeAssetAmount"][];
            /** @description Exact original ask output bound by the existing offering. It must be consumed with the offer to accept. */
            targetListing?: components["schemas"]["UtxoRef"];
            /** @description Authenticated owner cancellation only; this order is not eligible for acceptance. */
            recoveryOnly?: boolean;
            marketOrder?: components["schemas"]["MarketOrderManifest"];
            /** @description Presentation identity for an asset or policy membership; canonical order identity and source outref remain unchanged. */
            projectionId?: string;
            /** @enum {string} */
            priceScope?: "asset" | "order";
            auctionBid?: components["schemas"]["MarketAuctionBid"];
            cnftClose?: components["schemas"]["CNFTCloseState"];
            /** @description Authenticated original protocol peer without a fabricated NFT listing. Required for the Token Riot ADA-only Swappable raw peer form. */
            targetSourceOrder?: components["schemas"]["MarketOrderManifest"];
        };
        CollectionRecord: {
            policyId: string;
            chain?: components["schemas"]["ChainId"];
            title: string;
            titleOwnerSet?: boolean;
            mediaOwnerSet?: boolean;
            description: string;
            /** @description Collection logo reference. It is a content reference, not necessarily a browser-fetchable URL: IPFS media is stored as ipfs://{cid}[/path][?filename=...] (rows written before #251 may still hold a gateway https URL), other values are https URLs or this API's /media/{id}. Render it through this API: /ipfs/asset/{unit}/{variant} when a unit is known, otherwise /ipfs/{cid}[/path]. */
            logo: string;
            /** @description Collection banner reference. It is a content reference, not necessarily a browser-fetchable URL: IPFS media is stored as ipfs://{cid}[/path][?filename=...] (rows written before #251 may still hold a gateway https URL), other values are https URLs or this API's /media/{id}. Render it through this API: /ipfs/asset/{unit}/{variant} when a unit is known, otherwise /ipfs/{cid}[/path]. */
            banner: string;
            /** @description Unit of the newest ordinary NFT of this policy whose image is the logo, for IPFS logos only. Serve the logo through /ipfs/asset/{unit}/{variant}. Absent when the logo is not IPFS media or no NFT carries it. */
            logoUnit?: string;
            /** @description Unit of the newest ordinary NFT of this policy whose image is the banner, for IPFS banners only. Serve the banner through /ipfs/asset/{unit}/{variant}. Absent when the banner is not IPFS media or no NFT carries it. */
            bannerUnit?: string;
            socials: {
                twitter?: string;
                discord?: string;
                website?: string;
            };
            ownerStakeKey?: string;
            ownerAddress: string;
            royaltyBps?: number;
            floorLovelace?: string;
            bestBidLovelace?: string;
            assetCount?: number;
            nftCount?: number;
            onChainAssetCount?: number;
            metadataStandard?: components["schemas"]["MetadataStandard"];
            firstMintAt?: string;
            lastMintAt?: string;
            assetsComplete?: boolean;
            catalogEpoch?: number;
            lastSyncedAt?: string;
            /** @enum {string} */
            syncStatus?: "queued" | "processing";
            catalogEtag?: string;
            catalogCursorSlot?: number;
            /** @description Whether the verified native policy is permanently unable to mint. Absent when unknown. Open does not imply possession of signing keys or that all other conditions are currently met. */
            policyLocked?: boolean;
            volumeLovelace?: string;
            catalogRetryableErrors?: number;
            catalogGapParked?: boolean;
            revision?: number;
            /** @description Media reference of the latest minted NFT (the newest NFT with an image; for a policy with no imaged NFT, its newest imaged asset, which has no latestMintUnit); prefer latestMintUnit. It is a content reference, not necessarily a browser-fetchable URL: IPFS media is stored as ipfs://{cid}[/path][?filename=...] (rows written before #251 may still hold a gateway https URL), other values are https URLs or this API's /media/{id}. Render it through this API: /ipfs/asset/{unit}/{variant} when a unit is known, otherwise /ipfs/{cid}[/path]. */
            latestMintImage?: string;
            /** @description Unit of the latest minted NFT with an image, excluding CIP-68 reference tokens. Serve it through /ipfs/asset/{unit}/{variant}. Absent when the collection has no such mint. */
            latestMintUnit?: string;
            /**
             * Format: date-time
             * @description UTC instant when the verified native policy becomes permanently unable to mint, if it has a finite expiry.
             */
            policyExpiresAt?: string;
            /**
             * Format: date-time
             * @description UTC time of the latest native-policy evidence check. A timestamp alone does not imply the policy was classified.
             */
            policyCheckedAt?: string;
        };
        Sale: {
            id: string;
            venue: components["schemas"]["Venue"];
            chain?: components["schemas"]["ChainId"];
            asset: components["schemas"]["AssetRef"];
            name: string;
            /** @description Media reference for the sold NFT. It is a content reference, not necessarily a browser-fetchable URL: IPFS media is stored as ipfs://{cid}[/path][?filename=...] (rows written before #251 may still hold a gateway https URL), other values are https URLs or this API's /media/{id}. Render it through this API: /ipfs/asset/{unit}/{variant} when a unit is known, otherwise /ipfs/{cid}[/path]. */
            image: string;
            priceLovelace: string;
            soldAt: string;
            collectionPolicyId: string;
            /** @description Authenticated native consideration in raw ledger units, separate from ADA amounts and never converted to ADA volume. */
            priceAssets?: components["schemas"]["NativeAssetAmount"][];
            orderId?: string;
            members?: components["schemas"]["NativeAssetAmount"][];
            /**
             * @description An order price is a bundle total, never an allocated per-asset price.
             * @enum {string}
             */
            priceScope?: "asset" | "order";
            /** @description Presentation identity for an asset or policy membership; canonical order identity and source outref remain unchanged. */
            projectionId?: string;
        };
        Socials: components["schemas"]["CollectionRecord"]["socials"];
        /** @enum {string} */
        PayoutSide: "debit" | "credit" | "info";
        Payout: {
            address: string;
            lovelace: string;
            label?: string;
            side?: components["schemas"]["PayoutSide"];
            /** @description Exact native asset quantities, in raw ledger units, transferred in this payout. These are never ADA amounts. */
            assets?: components["schemas"]["NativeAssetAmount"][];
        };
        /** @enum {string} */
        TxIntentKind: "list" | "unlist" | "buy" | "offer" | "cancel-offer" | "accept-offer" | "reject-offer" | "migrate" | "registry-update" | "update-price" | "settle-auction" | "redeem-activity";
        TxBuildTarget: {
            /** @enum {string} */
            kind: "collection";
            policyId: string;
        } | {
            /** @enum {string} */
            kind: "asset";
            policyId: string;
            assetName: string;
        };
        TxBuildListItem: {
            unit: string;
            priceLovelace: string;
            quantity?: string;
            name?: string;
            /** @description Exact confirmed wallet output to consume for a separately reviewed single-NFT Aggro listing. Cannot be batched with another listing. */
            sourceUtxo?: components["schemas"]["UtxoRef"];
            /** @description Royalty ceiling returned by exact-source listing preparation. Must still equal the current registry at build and validation. */
            maxRoyaltyBps?: string;
        };
        TxBuildSpec: {
            /** @enum {string} */
            action: "list";
            items: components["schemas"]["TxBuildListItem"][];
        } | {
            /** @enum {string} */
            action: "buy";
            listings: components["schemas"]["Listing"][];
            /** @description Explicit payment token selection for a native wildcard-priced source. Independently checked against its live datum. */
            selectedPaymentUnit?: string;
            selectedPayments?: components["schemas"]["MarketPaymentSelection"][];
            selectedReceives?: components["schemas"]["NativeAssetAmount"][];
        } | {
            /** @enum {string} */
            action: "unlist";
            listings: components["schemas"]["Listing"][];
            /**
             * @description Explicit original DirectSale timeout or emergency exit; never an order creation.
             * @enum {string}
             */
            cnftAction?: "close" | "emergency-close";
        } | {
            /** @enum {string} */
            action: "update-price";
            listing: components["schemas"]["Listing"];
            newPriceLovelace: string;
        } | {
            /** @enum {string} */
            action: "offer";
            amountLovelace: string;
            target: components["schemas"]["TxBuildTarget"];
            offeror?: string;
        } | {
            /** @enum {string} */
            action: "cancel-offer";
            offer: components["schemas"]["Offer"];
            /**
             * @description Explicit original DirectSale timeout or emergency exit; never an order creation.
             * @enum {string}
             */
            cnftAction?: "close" | "emergency-close";
            /** @description Explicit same-owner existing cancellation group:2 JPG V2 ADA-only offers, or2..16 CNFT Escrows. Required offer equals the first source; original datums and complete refunds are independently verified. */
            offers?: components["schemas"]["Offer"][];
            /** @description Exact native JPG V2 source returned with one same-owner existing ADA offer under grouped C0. No Listing or NFT is invented; service-free full-source recovery only. */
            jpgCancelSource?: components["schemas"]["MarketOrderManifest"];
        } | {
            /** @enum {string} */
            action: "accept-offer";
            offer: components["schemas"]["Offer"];
            listing?: components["schemas"]["Listing"];
            assetUnit?: string;
            selectedPayments?: components["schemas"]["MarketPaymentSelection"][];
            selectedReceives?: components["schemas"]["NativeAssetAmount"][];
            /** @description Explicit original protocol source for a supported bound offer without an NFT Listing. Mutually exclusive with listing and assetUnit. */
            sourceOrder?: components["schemas"]["MarketOrderManifest"];
        } | {
            /** @enum {string} */
            action: "reject-offer";
            offer: components["schemas"]["Offer"];
            listing?: components["schemas"]["Listing"];
        } | {
            /** @enum {string} */
            action: "migrate";
            listing: components["schemas"]["Listing"];
            items?: components["schemas"]["TxBuildListItem"][];
            /** @description Source-bound original Value allocation to explicitly priced new Aggro asks and owner refund. Returned by preparation and independently reconstructed during validation. */
            migrationOrder?: components["schemas"]["MarketOrderManifest"];
        } | {
            /** @enum {string} */
            action: "settle-auction";
            auction: components["schemas"]["Listing"];
            /** @enum {string} */
            auctionAction: "collect-bids" | "close" | "emergency-close";
            bids?: components["schemas"]["Offer"][];
        } | {
            /** @enum {string} */
            action: "redeem-activity";
            escrows: components["schemas"]["Offer"][];
            exchangeCounter?: components["schemas"]["CNFTExchangeCounter"];
        };
        TxIntent: {
            kind: components["schemas"]["TxIntentKind"];
            venue: string;
            description: string;
            chain?: components["schemas"]["ChainId"];
            aggroService: boolean;
            payouts: components["schemas"]["Payout"][];
            notes: string[];
            build?: components["schemas"]["TxBuildSpec"];
            feeQuote?: components["schemas"]["FeeQuote"];
        };
        /** @enum {string} */
        ChainId: "cardano" | "midnight";
        /** @enum {string} */
        Venue: "aggro" | "jpg-v2" | "jpg-v3" | "wayup" | "flipr" | "jamonbread" | "crashr" | "tokhun" | "cnftio" | "genesishouse" | "tokenriot" | "spacebudz";
        /** @enum {string} */
        MetadataStandard: "cip-25" | "cip-68";
        Activity: {
            id: string;
            label: string;
            venue: components["schemas"]["Venue"];
            chain?: components["schemas"]["ChainId"];
            href?: string;
            ago: string;
            at: number;
            /** @enum {string} */
            kind: "list" | "unlist" | "update-price" | "sale" | "bid" | "accept" | "reject" | "cancel" | "update-auction" | "redeem-activity";
            policyId?: string;
            /** @description Media reference for the NFT the event concerns. It is a content reference, not necessarily a browser-fetchable URL: IPFS media is stored as ipfs://{cid}[/path][?filename=...] (rows written before #251 may still hold a gateway https URL), other values are https URLs or this API's /media/{id}. Render it through this API: /ipfs/asset/{unit}/{variant} when a unit is known, otherwise /ipfs/{cid}[/path]. */
            image?: string;
            unit?: string;
            title?: string;
            /** @description Collection logo reference (same forms as CollectionRecord.logo). Prefer collectionLogoUnit. */
            collectionLogo?: string;
            /** @description Unit for the collection logo (see CollectionRecord.logoUnit). Serve the logo through /ipfs/asset/{unit}/{variant}. Absent when the logo is not IPFS media or no NFT carries it. */
            collectionLogoUnit?: string;
            collectionTitle?: string;
            /** @enum {string} */
            offerKind?: "asset" | "collection";
            amountLovelace?: string;
            previousAmountLovelace?: string;
            /** @description Authenticated native consideration in raw ledger units, separate from ADA amounts and never converted to ADA volume. */
            amountAssets?: components["schemas"]["NativeAssetAmount"][];
            /** @description Native listing terms, including a policy wildcard before the buyer chooses an exact payment token. */
            nativePrice?: components["schemas"]["NativePrice"];
            orderId?: string;
            marketOrder?: components["schemas"]["MarketOrderManifest"];
            /** @enum {string} */
            priceScope?: "asset" | "order";
            members?: components["schemas"]["NativeAssetAmount"][];
            /** @description Original coupled protocol peer retained for a raw exchange; does not create sale or NFT membership. */
            targetSourceOrder?: components["schemas"]["MarketOrderManifest"];
        };
        RankedCollection: {
            collection: components["schemas"]["CollectionRecord"];
            salesCount: number;
            volumeLovelace: string;
        };
        Catalog: {
            listings: components["schemas"]["Listing"][];
            offers: components["schemas"]["Offer"][];
            collections: components["schemas"]["CollectionRecord"][];
            sales: components["schemas"]["Sale"][];
            loadError?: string;
            listingCount?: number;
            offerCount?: number;
            collectionCount?: number;
            collectionBidCount?: number;
            offerTvlLovelace?: string;
            volume24hLovelace?: string;
            topSold?: {
                0?: components["schemas"]["Sale"][];
                1: components["schemas"]["Sale"][];
                7: components["schemas"]["Sale"][];
                30: components["schemas"]["Sale"][];
                90: components["schemas"]["Sale"][];
            };
            topCollections?: {
                0?: components["schemas"]["RankedCollection"][];
                1: components["schemas"]["RankedCollection"][];
                7: components["schemas"]["RankedCollection"][];
                30: components["schemas"]["RankedCollection"][];
                90: components["schemas"]["RankedCollection"][];
            };
            /** @description Unix milliseconds of the most recent recorded sale; absent when none. */
            lastSaleAt?: number;
        };
        CollectionDesk: {
            collection: components["schemas"]["CollectionRecord"] | null;
            listings: components["schemas"]["Listing"][];
            offers: components["schemas"]["Offer"][];
            sales: components["schemas"]["Sale"][];
            /** @description Media reference of the latest minted NFT (the newest NFT with an image; for a policy with no imaged NFT, its newest imaged asset, which has no latestMintUnit); prefer latestMintUnit. It is a content reference, not necessarily a browser-fetchable URL: IPFS media is stored as ipfs://{cid}[/path][?filename=...] (rows written before #251 may still hold a gateway https URL), other values are https URLs or this API's /media/{id}. Render it through this API: /ipfs/asset/{unit}/{variant} when a unit is known, otherwise /ipfs/{cid}[/path]. */
            latestMintImage: string;
            /** @description Unit of the latest minted NFT with an image, excluding CIP-68 reference tokens. Serve it through /ipfs/asset/{unit}/{variant}. Absent when the collection has no such mint. */
            latestMintUnit?: string;
            hasMore: boolean;
            hasMoreAssets?: boolean;
            hasMoreOffers?: boolean;
            /** @description Opaque cursor of the next asset page, present exactly when a browse response (any of view, q, sort, dir, venue, traits or cursor given) has hasMoreAssets true. Pass it back as `cursor` with view=assets and the same filters. Pages are keyset pages: a listing created or ended between pages can show twice or be skipped. */
            nextAssetCursor?: string;
            /** @description Whole-collection facets for view=all; independent of current query. */
            facets?: {
                trait: string;
                values: string[];
            }[];
        };
        AssetPage: {
            catalog: components["schemas"]["Catalog"];
            resolved: {
                listing: components["schemas"]["Listing"];
                listed: boolean;
            } | null;
            story: {
                events: components["schemas"]["Activity"][];
                headline: string;
            };
        };
        Owner: {
            address: string | null;
            stakeAddress: string | null;
            /**
             * @description Present only when the live owner could not be read right now; address and stakeAddress are then null. Retry later.
             * @enum {string}
             */
            reason?: "unavailable";
        };
        WalletHoldings: {
            assets: components["schemas"]["WalletHolding"][];
            addresses: string[];
            stakeAddress: string | null;
            reason?: string;
            error?: string;
        };
        SearchResult: {
            /** @enum {string} */
            kind: "asset" | "collection";
            title: string;
            hint: string;
            href: string;
            unit?: string;
        };
        Script: {
            cbor: string;
            hash?: string;
            address?: string;
            /** @enum {string} */
            language: "Native" | "PlutusV1" | "PlutusV2" | "PlutusV3";
        };
        ContractRelease: {
            id: string;
            /** @enum {string} */
            network: "mainnet" | "preprod" | "preview";
            seed: string;
            blueprintSha256: string;
            serviceAddress: string;
            scripts: {
                ask: components["schemas"]["ReleaseScript"];
                bid: components["schemas"]["ReleaseScript"];
                registry: components["schemas"]["ReleaseScript"];
            };
            feeAuthorizationKeyHash?: string;
            /** @enum {string} */
            serviceFeeVersion?: "holder-v1";
        };
        PublicConfig: {
            /** @enum {string} */
            network: "mainnet" | "preprod" | "preview";
            networkMagic: number;
            storefrontOrigin: string;
            apiOrigin: string;
            release: components["schemas"]["ContractRelease"] | null;
            tradingAvailable: boolean;
            benefits?: components["schemas"]["HolderBenefitsConfiguration"];
        };
        UTxO: {
            address: string;
            lovelace: string;
            assets: {
                unit: string;
                quantity: string;
            }[];
            datum?: string | null;
            datumHash?: string;
            /** @enum {string} */
            datumType?: "inline" | "hash" | "";
            referenceScript?: components["schemas"]["Script"];
            createdSlot?: number;
            txHash: string;
            index: number;
        };
        Protocol: {
            minFeeA: number;
            minFeeB: number;
            maxTxSize: number;
            maxValSize: number;
            priceMem: number;
            priceStep: number;
            collateralPercentage: number;
            maxCollateralInputs: number;
            minFeeRefScriptCostPerByte: number;
            keyDeposit: string;
            poolDeposit: string;
            drepDeposit: string;
            govActionDeposit: string;
            maxTxExMem: string;
            maxTxExSteps: string;
            coinsPerUtxoByte: string;
            costModels: {
                [key: string]: {
                    [key: string]: number;
                };
            };
        };
        Evaluation: {
            /** @enum {string} */
            tag: "spend" | "mint" | "cert" | "reward" | "vote" | "propose";
            index: number;
            memory: string;
            cpu: string;
        };
        Wallet: {
            changeAddress: string;
            addresses?: string[];
            stakeAddress?: string | null;
            holderHints?: components["schemas"]["HolderHint"][];
            holderOptOut?: boolean;
        };
        TransactionRequest: {
            cbor: string;
            intent: components["schemas"]["TxIntent"];
            wallet: components["schemas"]["Wallet"];
            bodyHash?: string;
            witnesses?: string;
            feeQuoteId?: string;
        };
        Confirmation: {
            serviceLovelace: string;
            sellerLovelace: string;
            royaltyLovelace: string;
            nftDepositLovelace: string;
            askLovelace: string;
            bidLovelace: string;
            venueFeeLovelace?: string;
            escrowContributionLovelace?: string;
        };
        Validation: {
            bodyHash: string;
            confirmation: components["schemas"]["Confirmation"];
            expiresAtSlot: string;
            requiredKeys: string[];
        };
        Proof: {
            signature: string;
            key: string;
            timestamp: number;
        };
        CollectionSettings: {
            signature: string;
            key: string;
            timestamp: number;
            revision: number;
            title: string;
            description: string;
            ownerStakeKey: string;
            ownerAddress: string;
            royaltyBps: number;
            /** @description Collection logo reference; send back the stored value unchanged or an approved /media/{id} URL. It is a content reference, not necessarily a browser-fetchable URL: IPFS media is stored as ipfs://{cid}[/path][?filename=...] (rows written before #251 may still hold a gateway https URL), other values are https URLs or this API's /media/{id}. Render it through this API: /ipfs/asset/{unit}/{variant} when a unit is known, otherwise /ipfs/{cid}[/path]. */
            logo: string;
            /** @description Collection banner reference; send back the stored value unchanged or an approved /media/{id} URL. It is a content reference, not necessarily a browser-fetchable URL: IPFS media is stored as ipfs://{cid}[/path][?filename=...] (rows written before #251 may still hold a gateway https URL), other values are https URLs or this API's /media/{id}. Render it through this API: /ipfs/asset/{unit}/{variant} when a unit is known, otherwise /ipfs/{cid}[/path]. */
            banner: string;
            twitter: string;
            discord: string;
            website: string;
        };
        Error: {
            error: string;
        };
        WalletHolding: {
            policyId: string;
            assetName: string;
            unit: string;
            quantity?: string;
            decimals?: number;
            name: string;
            /** @description Media reference for the held NFT. It is a content reference, not necessarily a browser-fetchable URL: IPFS media is stored as ipfs://{cid}[/path][?filename=...] (rows written before #251 may still hold a gateway https URL), other values are https URLs or this API's /media/{id}. Render it through this API: /ipfs/asset/{unit}/{variant} when a unit is known, otherwise /ipfs/{cid}[/path]. */
            image?: string;
        };
        ReleaseScript: {
            cbor: string;
            hash: string;
            address: string;
            /** @enum {string} */
            language: "PlutusV3";
        };
        RegistryOperation: {
            /** @constant */
            action: "initialize";
        } | {
            /** @constant */
            action: "publish";
            policyId: string;
            royaltyBps: string;
            metadataHash: string;
            predecessor: components["schemas"]["UtxoRef"];
        } | {
            /** @constant */
            action: "update";
            policyId: string;
            royaltyBps: string;
            metadataHash: string;
        } | {
            /** @enum {string} */
            action: "transfer" | "claim";
            policyId: string;
            newOwnerAddress: string;
        };
        RegistryRequest: {
            cbor: string;
            wallet: components["schemas"]["Wallet"];
            bodyHash?: string;
            witnesses?: string;
            operation: components["schemas"]["RegistryOperation"];
            feeQuoteId?: string;
        };
        FeeQuote: {
            id: string;
            programId: string;
            network: string;
            releaseId: string;
            changeAddress: string;
            action: string;
            serviceLovelace: string;
            expiresAt: string;
            expiresAtSlot: string;
            assetCount: number;
            confirmedCount: number;
            tier: number;
            identityVerified: boolean;
            holderDiscountLovelace?: string;
            holderCategories?: string[];
            holderEvidence?: components["schemas"]["HolderEvidence"][];
            benefitsConfigVersion?: string;
            verificationPoint?: components["schemas"]["HolderVerificationPoint"] | null;
            /** @enum {string} */
            holderEligibility?: "eligible" | "not-held" | "proof-required" | "unavailable" | "opted-out" | "unverified";
            baseServiceLovelace?: string;
            feeAuthorizationKeyHash?: string;
        };
        LoyaltyChallenge: {
            challengeId: string;
            message: string;
            address: string;
            expiresAt: string;
        };
        LoyaltySession: {
            sessionToken: string;
            expiresAt: string;
        };
        LoyaltySummary: {
            network: string;
            programId: string;
            currentFeeLovelace: string;
            currentBatchFeeLovelace: string;
            health: string;
            stableThroughSlot: string;
            stableThroughHash: string;
            confirmedCount: number;
            pendingCount: number;
            tier: number;
            remainingToNextTier: number;
            identityVerified: boolean;
            nextTier: number | null;
            nextFeeLovelace: string | null;
            nextBatchFeeLovelace: string | null;
            holderDiscountLovelace?: string;
            holderCategories?: string[];
            holderEvidence?: components["schemas"]["HolderEvidence"][];
            benefitsConfigVersion?: string;
            verificationPoint?: components["schemas"]["HolderVerificationPoint"] | null;
            /** @enum {string} */
            holderEligibility?: "eligible" | "not-held" | "proof-required" | "unavailable" | "opted-out" | "unverified";
            baseFeeLovelace?: string;
            baseBatchFeeLovelace?: string;
            holderBatchDiscountLovelace?: string;
            benefitCategories?: components["schemas"]["BenefitCategory"][];
            tiers?: components["schemas"]["LoyaltyTier"][];
        };
        HolderHint: {
            outRef: components["schemas"]["UtxoRef"];
            unit: string;
        };
        HolderEvidence: {
            categoryId: string;
            policyId: string;
            unit: string;
            outRef: components["schemas"]["UtxoRef"];
            holderPaymentKey: string;
            holderAddress: string;
        };
        HolderVerificationPoint: {
            slot: string;
            hash: string;
        };
        LoyaltyPaymentControl: {
            receiptId: string;
            holdingAddress: string;
            activeChangeAddress: string;
            expiresAt: string;
        };
        LoyaltyTier: {
            tier: number;
            minimumConfirmedCount: number;
            singleLovelace: string;
            batchLovelace: string;
        };
        BenefitCategory: {
            id: string;
            policyId: string;
            title: string;
            eligibility: string;
            collection?: components["schemas"]["CollectionRecord"];
            listing?: components["schemas"]["Listing"];
            /** @enum {string} */
            listingAvailability?: "available" | "none" | "unavailable";
        };
        HolderBenefitCategoryConfig: {
            id: string;
            policyId: string;
            title: string;
            nativeScript: string;
            mintCutoffSlot: number;
            singleDiscountLovelace: string;
            batchDiscountLovelace: string;
        };
        HolderBenefitsConfiguration: {
            network: string;
            version: string;
            categories: components["schemas"]["HolderBenefitCategoryConfig"][];
        };
        ActivityPage: {
            items: components["schemas"]["Activity"][];
            nextCursor: string | null;
        };
        ListingPage: {
            items: components["schemas"]["Listing"][];
            nextCursor: string | null;
            hasMore: boolean;
            asOf: number;
        };
        SalePage: {
            items: components["schemas"]["Sale"][];
            nextCursor: string | null;
            hasMore: boolean;
            asOf: number;
        };
        MarketTerms: {
            payouts: components["schemas"]["Payout"][];
            sellerLovelace: string;
            royaltyLovelace: string;
            venueFeeLovelace: string;
            depositLovelace: string;
            escrowLovelace: string;
            nftDepositLovelace: string;
        };
        PrepareTransactionInput: {
            intent: components["schemas"]["TxIntent"];
            wallet: components["schemas"]["Wallet"];
        };
        NativeAssetAmount: {
            unit: string;
            quantity: string;
        };
        /** @description Native token price in raw ledger units. Not an ADA valuation. Wildcards require an explicit selected payment token under the policy. */
        NativePrice: {
            policyId: string;
            assetName: string;
            quantity: string;
            anyToken: boolean;
        };
        MarketOrderValue: {
            /** @description Exact unsigned raw ledger quantity, bounded independently to uint64. */
            lovelace: string;
            assets?: components["schemas"]["NativeAssetAmount"][];
        };
        MarketOrderSource: {
            ref: components["schemas"]["UtxoRef"];
            address: string;
            /** @description Hash of the original authenticated datum bytes; inline datums retain their original encoding. */
            datumHash: string;
            value: components["schemas"]["MarketOrderValue"];
        };
        MarketPolicyAmount: {
            policyId: string;
            quantity: string;
        };
        MarketOrderObligation: {
            payoutIndex: number;
            address: string;
            exact: components["schemas"]["MarketOrderValue"];
            wildcards?: components["schemas"]["MarketPolicyAmount"][];
        };
        MarketSourceAllocation: {
            /** @enum {string} */
            role: "taker" | "maker" | "protocol" | "continuation" | "burn";
            address?: string;
            value: components["schemas"]["MarketOrderValue"];
        };
        /** @description One authenticated order per source outref. Asset views are memberships; the economic price belongs to the complete order. Preparation and private validation independently reconstruct this manifest from live evidence. */
        MarketOrderManifest: {
            /** @enum {integer} */
            version: 1;
            orderId: string;
            /** @enum {string} */
            network: "mainnet" | "preprod" | "preview";
            profile: string;
            source: components["schemas"]["MarketOrderSource"];
            makerAuthority: string;
            refundAddress: string;
            offered: components["schemas"]["NativeAssetAmount"][];
            obligations: components["schemas"]["MarketOrderObligation"][];
            sourceAllocations?: components["schemas"]["MarketSourceAllocation"][];
            /** @description Explicit ordinary wallet native assets that supplement advertised delivery. Original source allocations still partition the complete source; taker allocations plus this funding equal Offered. Protocol validators independently bind each deficit and active wallet. */
            walletFunding?: {
                address: string;
                value: components["schemas"]["MarketOrderValue"];
            }[];
        };
        MarketPaymentSelection: {
            payoutIndex: number;
            policyId: string;
            assets: components["schemas"]["NativeAssetAmount"][];
        };
        MarketAuctionState: {
            deadlineMs: string;
            batcherDeadlineMs: string;
            reserveLovelace: string;
            highest?: {
                ownerKeyHash: string;
                amountLovelace: string;
                bidTimeMs: string;
            };
            emergencyKeyHash?: string;
            advertisedValue: components["schemas"]["MarketOrderValue"];
        };
        MarketAuctionBid: {
            unlockingValidatorHash: string;
            witnessPolicy: string;
            validFromMs: string;
            validToMs: string;
            wantedValue: components["schemas"]["MarketOrderValue"];
        };
        CNFTCloseState: {
            /** @description Original CloseInfo POSIX milliseconds. */
            timeout?: string;
            emergencyKey?: string;
            requiredValue: components["schemas"]["MarketOrderValue"];
        };
        MarketOrderPayment: {
            payoutIndex: number;
            address: string;
            value: components["schemas"]["MarketOrderValue"];
        };
        /** @description Authenticated original Exchanger counter plus exact selected burn, owner rewards and continuing value. Read-only inventory has zero burn; preparation reconstructs selection-dependent fields. */
        CNFTExchangeCounter: {
            source: components["schemas"]["MarketOrderSource"];
            count: string;
            rewardRate: string;
            burnQuantity: string;
            nextCount: string;
            activityUnit: string;
            rewardUnit: string;
            continuationValue: components["schemas"]["MarketOrderValue"];
            rewards: components["schemas"]["MarketOrderPayment"][];
        };
        /** @description A JSON-safe selected asset metadata value. Numbers retain their exact JSON representation on the wire; JavaScript consumers must consider numeric precision. Original chain CBOR remains authoritative. */
        AssetMetadataValue: AssetMetadataValue;
        /** @description Normalized selected asset-level CIP-25 or CIP-68 semantic tree, bounded at ingestion to 100000 serialized bytes and 32 container levels. Custom maps, arrays, scalars and nulls remain typed. Publisher keys never override asset identity, ownership, supply or market fields. Absent when normalized metadata is unavailable. */
        AssetMetadata: {
            [key: string]: components["schemas"]["AssetMetadataValue"];
        };
        AssetMetadataArray: components["schemas"]["AssetMetadataValue"][];
        ProtocolSales: {
            count: number;
            volumeLovelace: string;
        };
        ProtocolLiquidity: {
            listingCount: number;
            sales: {
                "1d": components["schemas"]["ProtocolSales"];
                "7d": components["schemas"]["ProtocolSales"];
                "30d": components["schemas"]["ProtocolSales"];
            };
        };
        ProtocolProfile: {
            id: string;
            role: string;
            paymentHash: string;
            actions: string[];
        };
        ProtocolVenue: {
            venue: components["schemas"]["Venue"];
            /**
             * @description disabled: no executable order profile on the configured network. pending: executable profile (or aggro) but trading is not available or could not be read. active: executable profile (or aggro) and trading is available.
             * @enum {string}
             */
            status: "active" | "pending" | "disabled";
            actions: string[];
            profiles: components["schemas"]["ProtocolProfile"][];
            liquidity: null | components["schemas"]["ProtocolLiquidity"];
        };
        ProtocolTipSample: {
            /** Format: date-time */
            at: string;
            observedSlot: string | null;
            coveredSlot: string | null;
            stableTargetSlot: string | null;
            distanceSlots: string | null;
        };
        ProtocolTip: {
            /** @enum {string} */
            status: "ok" | "stale" | "unavailable";
            observedSlot: string | null;
            observedAt: string | null;
            stableTargetSlot: string | null;
            coveredSlot: string | null;
            distanceSlots: string | null;
            stabilitySlots: number;
            /** @description Chain-tip samples taken at most every 5 minutes over the last 24 hours, oldest first. Empty when none were recorded. */
            history: components["schemas"]["ProtocolTipSample"][];
        };
        ProtocolChain: {
            chain: components["schemas"]["ChainId"];
            /** @enum {string} */
            network: "mainnet" | "preprod" | "preview";
            tip: components["schemas"]["ProtocolTip"];
            venues: components["schemas"]["ProtocolVenue"][];
        };
        ProtocolOverview: {
            generatedAt: string;
            chains: components["schemas"]["ProtocolChain"][];
        };
    };
    responses: never;
    parameters: never;
    requestBodies: never;
    headers: never;
    pathItems: never;
}
export type $defs = Record<string, never>;
export interface operations {
    publicConfig: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PublicConfig"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    home: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Catalog"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    protocolOverview: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ProtocolOverview"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    listings: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Listing"][];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    offers: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Offer"][];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    collections: {
        parameters: {
            query?: {
                limit?: number;
                after?: string;
                q?: string;
                policy?: "all" | "locked" | "open";
                sort?: "volume" | "floor" | "title";
                dir?: "asc" | "desc";
                offset?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CollectionRecord"][];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    collection: {
        parameters: {
            query?: {
                ownership?: "live";
            };
            header?: never;
            path: {
                chain: string;
                policy: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CollectionRecord"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    saveCollection: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                chain: string;
                policy: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CollectionSettings"];
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CollectionRecord"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    collectionDesk: {
        parameters: {
            query?: {
                limit?: number;
                /** @description With any browse parameter (view, q, sort, dir, venue, traits or cursor), at most 10000; it pages offers, and assets for clients without cursors. */
                offset?: number;
                /** @description Opaque nextAssetCursor of the previous asset page. Requires view=assets and the same sort, dir, q, venue and traits; excludes offset. */
                cursor?: string;
                q?: string;
                sort?: "price" | "name";
                dir?: "asc" | "desc";
                venue?: "aggro" | "jpg-v2" | "jpg-v3" | "wayup" | "flipr" | "jamonbread" | "crashr" | "tokhun" | "cnftio" | "genesishouse" | "tokenriot" | "spacebudz";
                view?: "all" | "assets" | "offers";
                traits?: string;
            };
            header?: never;
            path: {
                chain: string;
                policy: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CollectionDesk"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    mintImage: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                chain: string;
                policy: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        /** @description Media reference of the latest mint: the image of the asset named by unit (the newest NFT with an image). For a policy with no imaged NFT it is the newest imaged asset's image and unit is absent. */
                        image: string;
                        /** @description Unit of the latest minted ordinary NFT with an image (the same asset as CollectionRecord.latestMintUnit). Serve it through /ipfs/asset/{unit}/{variant}. Absent when there is no such mint. */
                        unit?: string;
                    };
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    asset: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                chain: string;
                unit: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AssetPage"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    owner: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                chain: string;
                unit: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Owner"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    activity: {
        parameters: {
            query?: {
                policy?: string;
                unit?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Activity"][];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    search: {
        parameters: {
            query?: {
                q?: string;
                kind?: "collection" | "asset";
                limit?: number;
                offset?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    /** @description Set to asset when the asset half of the search exceeded its time budget and its hits were dropped. */
                    "X-Search-Partial"?: "assets";
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SearchResult"][];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    holdings: {
        parameters: {
            query?: {
                /** @description A network-matched key stake address, or a validated key-payment address. Payment lookup includes its same-key enterprise projection and returns no invented stake identity. */
                address?: string;
            };
            header?: never;
            path: {
                chain: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WalletHoldings"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    walletListings: {
        parameters: {
            query?: {
                address?: string;
                /** @description Optional public discovery hints: at most 200 network-matched key-payment addresses. Enterprise projections and payment owner keys are derived by the server; these hints grant no signing authority. */
                paymentAddresses?: string[];
            };
            header?: never;
            path: {
                chain: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Listing"][];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    adaRate: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        usdPerAda: number | null;
                    };
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    protocol: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Protocol"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    datum: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                hash: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        cbor: string;
                    };
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    script: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                hash: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Script"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    transactionStatus: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                hash: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        confirmed: boolean;
                        txHash: string;
                        slot: number;
                    };
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    collectionBatch: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    policyIds: string[];
                };
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        collections: components["schemas"]["CollectionRecord"][];
                    };
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    assetBatch: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    assets: {
                        chain: components["schemas"]["ChainId"];
                        unit: string;
                    }[];
                };
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        listings: components["schemas"]["Listing"][];
                        collections: components["schemas"]["CollectionRecord"][];
                    };
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    resync: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                chain: string;
                policy: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["Proof"];
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        queued: boolean;
                    };
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    utxos: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    address?: string;
                    unit?: string;
                    refs?: components["schemas"]["UtxoRef"][];
                    /** @description One batched authoritative ledger lookup for all wallet payment addresses. Mutually exclusive with address, unit and refs. */
                    addresses?: string[];
                };
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UTxO"][];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    evaluate: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    cbor: string;
                };
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Evaluation"][];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    validateTransaction: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["TransactionRequest"];
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Validation"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    submitTransaction: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["TransactionRequest"];
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        txHash: string;
                        /** @description Signed body may have reached the node; recover by this exact hash without requesting a replacement signature. */
                        pending?: boolean;
                    };
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    uploadMedia: {
        parameters: {
            query?: never;
            header: {
                "X-Upload-Chain": string;
                "X-Upload-Policy": string;
                "X-Upload-Kind": string;
                "X-Upload-Hash": string;
                "X-Upload-Timestamp": string;
                "X-Upload-Signature": string;
                "X-Upload-Key": string;
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "multipart/form-data": {
                    /** Format: binary */
                    file: string;
                };
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        id: string;
                        url: string;
                    };
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    media: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Approved immutable image generation */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "image/png": string;
                };
            };
            /** @description Unknown media ID */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Storage failure */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
        };
    };
    validateRegistry: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["RegistryRequest"];
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Validation"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    submitRegistry: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["RegistryRequest"];
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        txHash: string;
                        /** @description Signed body may have reached the node; recover by this exact hash without requesting a replacement signature. */
                        pending?: boolean;
                    };
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    chainContext: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        network: string;
                        slot: string;
                        blockSlot: string;
                        unixTimeMs: string;
                    };
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    recoverTransaction: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                hash: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    cbor: string;
                };
            };
        };
        responses: {
            /** @description Whether the signed body expired with all spending inputs still unspent at one acquired ledger snapshot. False or errors do not prove non-settlement. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        txHash: string;
                        expiredUnspent: boolean;
                    };
                };
            };
        };
    };
    sitemapRanges: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Bounded canonical catalog sitemap data. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        ranges: {
                            after: string;
                            through: string;
                        }[];
                    };
                };
            };
            /** @description Invalid key range */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Catalog unavailable or safe bounds exceeded */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
        };
    };
    sitemapPage: {
        parameters: {
            query: {
                after: string;
                through: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Bounded canonical catalog sitemap data. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        entries: {
                            key: string;
                        }[];
                    };
                };
            };
            /** @description Invalid key range */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Catalog unavailable or safe bounds exceeded */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
        };
    };
    loyaltyChallenge: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    wallet: components["schemas"]["Wallet"];
                };
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LoyaltyChallenge"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    loyaltyVerify: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    challengeId: string;
                    signature: string;
                    key: string;
                };
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LoyaltySession"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    loyaltySummary: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    wallet: components["schemas"]["Wallet"];
                    sessionToken?: string;
                };
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LoyaltySummary"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    loyaltyQuote: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    wallet: components["schemas"]["Wallet"];
                    sessionToken?: string;
                    intent?: components["schemas"]["TxIntent"];
                    operation?: components["schemas"]["RegistryOperation"];
                };
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["FeeQuote"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    loyaltyPaymentChallenge: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    wallet: components["schemas"]["Wallet"];
                    sessionToken: string;
                    address: string;
                };
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LoyaltyChallenge"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    loyaltyPaymentVerify: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    challengeId: string;
                    signature: string;
                    key: string;
                };
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LoyaltyPaymentControl"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    activityPage: {
        parameters: {
            query?: {
                chain?: components["schemas"]["ChainId"];
                /** @description JPG v2 and v3 are grouped. */
                venue?: components["schemas"]["Venue"];
                /** @description Opaque continuation position bound to the chain and venue filter scope. */
                cursor?: string;
                limit?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Newest-first activity with global listing and accepted-sale suppression applied before pagination. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ActivityPage"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    listingsPage: {
        parameters: {
            query?: {
                chain?: components["schemas"]["ChainId"];
                venue?: components["schemas"]["Venue"];
                q?: string;
                limit?: number;
                cursor?: string;
                /** @description Inclusive epoch milliseconds; continuation must retain the original filter scope. */
                from?: number;
                /** @description Inclusive epoch milliseconds; continuation must retain the original filter scope. */
                to?: number;
                /** @description Inclusive epoch milliseconds; continuation must retain the original filter scope. */
                asOf?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A bounded page; no total count is computed. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ListingPage"];
                };
            };
            /** @description Invalid or incompatible feed scope or cursor. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    salesPage: {
        parameters: {
            query?: {
                chain?: components["schemas"]["ChainId"];
                venue?: components["schemas"]["Venue"];
                q?: string;
                limit?: number;
                cursor?: string;
                /** @description Inclusive epoch milliseconds; continuation must retain the original filter scope. */
                from?: number;
                /** @description Inclusive epoch milliseconds; continuation must retain the original filter scope. */
                to?: number;
                /** @description Inclusive epoch milliseconds; continuation must retain the original filter scope. */
                asOf?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A bounded page; no total count is computed. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SalePage"];
                };
            };
            /** @description Invalid or incompatible feed scope or cursor. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    prepareTransaction: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PrepareTransactionInput"];
            };
        };
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TxIntent"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    auctionBids: {
        parameters: {
            query?: {
                cursor?: string;
            };
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Bounded qualified existing bids; more candidates require another explicit read. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        bids: components["schemas"]["Offer"][];
                        hasMore: boolean;
                        nextCursor?: string;
                    };
                };
            };
        };
    };
    activityEscrows: {
        parameters: {
            query?: {
                cursor?: string;
            };
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Bounded current escrow inventory; continue explicitly using the returned cursor. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        escrows: components["schemas"]["Offer"][];
                        counter: components["schemas"]["CNFTExchangeCounter"];
                        hasMore: boolean;
                        nextCursor?: string;
                    };
                };
            };
        };
    };
    marketActivityEscrows: {
        parameters: {
            query?: {
                cursor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Bounded current escrow inventory; continue explicitly using the returned cursor. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        escrows: components["schemas"]["Offer"][];
                        counter: components["schemas"]["CNFTExchangeCounter"];
                        hasMore: boolean;
                        nextCursor?: string;
                    };
                };
            };
        };
    };
    walletOffers: {
        parameters: {
            query?: {
                address?: string;
                /** @description Optional public discovery hints: at most 200 network-matched key-payment addresses. Enterprise projections and payment owner keys are derived by the server; these hints grant no signing authority. */
                paymentAddresses?: string[];
            };
            header?: never;
            path: {
                chain: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Success */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Offer"][];
                };
            };
            /** @description Rejected or temporarily unavailable */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description Rejected or temporarily unavailable */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
}
