// Generated from backend/console.openapi.json; do not edit.
export interface paths {
    "/api/v1/session": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["getSession"];
        put?: never;
        post: operations["login"];
        delete: operations["logout"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/v1/overview": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["overview"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/v1/infrastructure": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["infrastructure"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/v1/indexers": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["indexers"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/v1/database": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["databaseDiagnostics"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/v1/exporter": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["exporter"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/v1/backups": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["backups"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/v1/sources": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["sources"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/v1/failures": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["failures"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/v1/details/{kind}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["details"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/v1/history": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["history"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/v1/pipeline/children": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["pipelineChildren"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/v1/pipeline/node": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["pipelineNode"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/v1/database/activity": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["databaseActivity"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/v1/database/storage": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get: operations["databaseStorage"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/v1/runtime": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** @description Owner-only bounded SQL evidence. Native cloud evidence is collected only with refresh=platform and at most once per minute; this route has no operational mutation authority. */
        get: operations["getRuntimeDiagnostics"];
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
        /** @enum {string} */
        SourceStatus: "ok" | "partial" | "stale" | "unavailable" | "unsupported" | "historical" | "not-applicable";
        Source: {
            section: string;
            source: string;
            status: components["schemas"]["SourceStatus"];
            sampledAt: string | null;
            lastSuccessAt: string | null;
            intervalSeconds: number;
            reason: string;
            historyCoverage: {
                /** @enum {string} */
                status: "available" | "unavailable";
                /** Format: date-time */
                oldestAt: string | null;
                /** Format: date-time */
                newestAt: string | null;
                points: number;
                retentionSeconds: number;
                cadenceSeconds: number;
            };
        };
        Observation: {
            source: string;
            status: components["schemas"]["SourceStatus"];
            sampledAt: string | null;
            lastSuccessAt: string | null;
            intervalSeconds: number;
            reason: string;
            data: {
                [key: string]: unknown;
            } | null;
        };
        Session: {
            authenticated: boolean;
            /** Format: date-time */
            expiresAt: string;
        };
        APIError: {
            error: string;
        };
        Container: {
            name: string;
            image: string;
            ready: boolean;
            restarts: number;
            reason: string;
            cpuCores: number | null;
            memoryBytes: number | null;
            cpuRequestCores: number | null;
            cpuLimitCores: number | null;
            memoryRequestBytes: number | null;
            memoryLimitBytes: number | null;
            sampledAt: string | null;
            window: string;
        };
        Pod: {
            name: string;
            namespace: string;
            ownerKind: string;
            ownerName: string;
            phase: string;
            ready: boolean;
            restarts: number;
            reason: string;
            containers: components["schemas"]["Container"][];
            nodeName: string;
        };
        Workload: {
            namespace: string;
            kind: string;
            name: string;
            pods: number;
            ready: number;
            cpuCores: number | null;
            memoryBytes: number | null;
            cpuRequestCores: number | null;
            cpuLimitCores: number | null;
            memoryRequestBytes: number | null;
            memoryLimitBytes: number | null;
            /** @description Observed native owner identity; absent or empty in legacy evidence means unknown. */
            uid?: string;
            /** @description Native controller field only; omitted or null is unknown, including legacy snapshots. */
            desiredReplicas?: number | null;
            /** @description Native controller field only; omitted or null is unknown, including legacy snapshots. */
            observedReplicas?: number | null;
            /** @description Native controller field only; omitted or null is unknown, including legacy snapshots. */
            readyReplicas?: number | null;
            /** @description Native controller field only; omitted or null is unknown, including legacy snapshots. */
            updatedReplicas?: number | null;
            /** @description Native controller field only; omitted or null is unknown, including legacy snapshots. */
            generation?: number | null;
            /** @description Native controller field only; omitted or null is unknown, including legacy snapshots. */
            observedGeneration?: number | null;
            /** @description Whether the observed generation matches the identified owner generation; not a workload readiness verdict. */
            generationCurrent?: boolean | null;
        };
        PVC: {
            namespace: string;
            name: string;
            phase: string;
            storageClass: string;
            capacityBytes: number | null;
            requestedBytes: number | null;
        };
        Event: {
            type: string;
            reason: string;
            kind: string;
            name: string;
            count: number;
            lastTimestamp: string | null;
            namespace: string;
        };
        Infrastructure: {
            workloads: components["schemas"]["Workload"][];
            pods: components["schemas"]["Pod"][];
            nodes: {
                [key: string]: unknown;
            }[];
            nodesStatus: string;
            pvcs: components["schemas"]["PVC"][];
            events: components["schemas"]["Event"][];
            eventsOmitted: number;
            /** @description Bounded native Pooler owners; absent/null means unavailable or legacy evidence, not zero ready poolers. */
            poolers?: components["schemas"]["PoolerOwner"][] | null;
            /**
             * @description Coverage across all configured namespaces for the Pooler owner read.
             * @enum {string}
             */
            poolersStatus?: "ok" | "partial" | "unavailable";
        };
        InfrastructureObservation: {
            source: string;
            status: components["schemas"]["SourceStatus"];
            sampledAt: string | null;
            lastSuccessAt: string | null;
            intervalSeconds: number;
            reason: string;
            data: components["schemas"]["Infrastructure"] | null;
        };
        Pipeline: {
            cursors: {
                [key: string]: unknown;
            }[];
            history: {
                [key: string]: unknown;
            }[];
            repair: {
                [key: string]: unknown;
            }[];
            catalog: {
                [key: string]: unknown;
            }[];
            queues: {
                [key: string]: unknown;
            }[];
            shards: {
                [key: string]: unknown;
            }[];
            windows: {
                [key: string]: unknown;
            }[];
            failures: {
                [key: string]: unknown;
            }[];
            tipSlot: number | null;
            tipStatus: string;
            tipReason: string;
            stabilitySlots: number | null;
            stableTargetSlot: number | null;
            chainLagSlots: number | null;
            historyLagSlots: number | null;
            chainSlot: number | null;
            historyAcceptedSlot: number | null;
            historyCoveredSlot: number | null;
            topology?: components["schemas"]["PipelineTopology"];
        };
        PipelineObservation: {
            source: string;
            status: components["schemas"]["SourceStatus"];
            sampledAt: string | null;
            lastSuccessAt: string | null;
            intervalSeconds: number;
            reason: string;
            data: components["schemas"]["Pipeline"] | null;
        };
        Overview: {
            data: {
                pipeline: components["schemas"]["Observation"];
                infrastructure: components["schemas"]["Observation"];
                database: components["schemas"]["Observation"];
                exporter: components["schemas"]["Observation"];
                backups: components["schemas"]["Observation"];
            };
        };
        Sources: {
            data: {
                sources: components["schemas"]["Source"][];
            };
        };
        History: {
            range: string;
            entity: string;
            points: {
                /** Format: date-time */
                sampledAt: string;
                section: string;
                data: {
                    [key: string]: unknown;
                };
            }[];
        };
        DetailPage: {
            items: {
                [key: string]: unknown;
            }[];
            nextCursor: string | null;
            /** Format: date-time */
            sampledAt?: string;
            status?: string;
            truncated?: boolean;
        };
        PipelineRelation: {
            id: string;
            label: string;
            kind: string;
        };
        PipelineNode: {
            id: string;
            kind: string;
            label: string;
            state: string;
            hasChildren: boolean;
            metrics: {
                [key: string]: number | null;
            };
            relations: components["schemas"]["PipelineRelation"][];
            details: {
                [key: string]: unknown;
            };
        };
        PipelinePage: {
            items: components["schemas"]["PipelineNode"][];
            nextCursor: string | null;
        };
        PipelineTopology: {
            stages: components["schemas"]["PipelineNode"][];
            edges: {
                from: string;
                to: string;
                label: string;
            }[];
        };
        DatabaseDiagnostics: {
            database?: string;
            logicalBytes?: number | null;
            connections?: number | null;
            transactionsCommitted?: number | null;
            transactionsRolledBack?: number | null;
            blocksRead?: number | null;
            blocksHit?: number | null;
            deadlocks?: number | null;
            temporaryBytes?: number | null;
            tuplesReturned?: number | null;
            tuplesFetched?: number | null;
            tuplesInserted?: number | null;
            tuplesUpdated?: number | null;
            tuplesDeleted?: number | null;
            blocksReadMs?: number | null;
            blockWriteMs?: number | null;
            statsResetAt?: string | null;
            tables?: components["schemas"]["DatabaseTable"][];
            storage?: components["schemas"]["DatabaseStorageDiagnostics"];
            maintenance?: components["schemas"]["DatabaseMaintenance"];
            durability?: components["schemas"]["DatabaseDurability"];
            capabilities?: components["schemas"]["DatabaseCapabilities"];
        };
        DatabaseActivity: {
            summary: components["schemas"]["DatabaseActivitySummary"];
            sessions: components["schemas"]["DatabaseSession"][];
            locks: components["schemas"]["DatabaseLock"][];
            blockingEdges: components["schemas"]["DatabaseBlockingEdge"][];
            truncated: boolean;
            capability: components["schemas"]["DatabaseCapability"];
        };
        DatabaseStorage: {
            volumes: components["schemas"]["PVC"][];
        };
        DatabaseObservation: {
            source: string;
            status: components["schemas"]["SourceStatus"];
            sampledAt: string | null;
            lastSuccessAt: string | null;
            intervalSeconds: number;
            reason: string;
            data: components["schemas"]["DatabaseDiagnostics"] | null;
        };
        DatabaseActivityObservation: {
            source: string;
            status: components["schemas"]["SourceStatus"];
            sampledAt: string | null;
            lastSuccessAt: string | null;
            intervalSeconds: number;
            reason: string;
            data: components["schemas"]["DatabaseActivity"] | null;
        };
        DatabaseStorageObservation: {
            source: string;
            status: components["schemas"]["SourceStatus"];
            sampledAt: string | null;
            lastSuccessAt: string | null;
            intervalSeconds: number;
            reason: string;
            data: components["schemas"]["DatabaseStorage"] | null;
        };
        DatabaseTable: {
            key?: string;
            schemaname?: string;
            relname?: string;
            totalBytes?: number | null;
            tableBytes?: number | null;
            indexBytes?: number | null;
            toastBytes?: number | null;
            estimatedLiveRows?: number | null;
            estimatedDeadRows?: number | null;
            sequentialScans?: number | null;
            sequentialRowsRead?: number | null;
            indexScans?: number | null;
            indexRowsFetched?: number | null;
            inserts?: number | null;
            updates?: number | null;
            deletes?: number | null;
            hotUpdates?: number | null;
            modifiedSinceAnalyze?: number | null;
            insertsSinceVacuum?: number | null;
            vacuumCount?: number | null;
            autovacuumCount?: number | null;
            analyzeCount?: number | null;
            autoanalyzeCount?: number | null;
            xidAge?: number | null;
            lastVacuum?: string | null;
            lastAutovacuum?: string | null;
            lastAnalyze?: string | null;
            lastAutoanalyze?: string | null;
        };
        DatabaseIndex: {
            key?: string;
            tableKey?: string;
            schemaname?: string;
            relname?: string;
            indexrelname?: string;
            bytes?: number | null;
            scans?: number | null;
            tuplesRead?: number | null;
            tuplesFetched?: number | null;
            valid?: boolean;
            ready?: boolean;
            unique?: boolean;
            primary?: boolean;
        };
        DatabaseRelation: {
            key?: string;
            /** @enum {string} */
            kind?: "table" | "index";
            bytes?: number | null;
            scans?: number | null;
        };
        DatabaseCoverage: {
            tablesTotal?: number | null;
            tablesReturned?: number | null;
            indexesTotal?: number | null;
            indexesReturned?: number | null;
            truncated?: boolean;
        };
        DatabaseStorageDiagnostics: {
            status?: string;
            tables?: components["schemas"]["DatabaseTable"][];
            indexes?: components["schemas"]["DatabaseIndex"][];
            topRelations?: components["schemas"]["DatabaseRelation"][];
            coverage?: components["schemas"]["DatabaseCoverage"];
        };
        DatabaseProgress: {
            pid?: number | null;
            heapBlocksTotal?: number | null;
            heapBlocksScanned?: number | null;
            heapBlocksVacuumed?: number | null;
            indexVacuumCount?: number | null;
            maxDeadTuples?: number | null;
            deadTuples?: number | null;
            sampleBlocksTotal?: number | null;
            sampleBlocksScanned?: number | null;
            extendedStatsTotal?: number | null;
            extendedStatsComputed?: number | null;
            childTablesTotal?: number | null;
            childTablesDone?: number | null;
            backendStart?: string | null;
            key?: string;
            phase?: string;
        };
        DatabaseMaintenance: {
            status?: string;
            tables?: components["schemas"]["DatabaseTable"][];
            vacuumProgress?: components["schemas"]["DatabaseProgress"][];
            analyzeProgress?: components["schemas"]["DatabaseProgress"][];
            databaseXidAge?: number | null;
            autovacuumFreezeMaxAge?: number | null;
            truncated?: boolean;
        };
        DatabaseWAL: {
            records?: number | null;
            fullPageImages?: number | null;
            bytes?: number | null;
            buffersFull?: number | null;
            writes?: number | null;
            syncs?: number | null;
            writeMs?: number | null;
            syncMs?: number | null;
            statsResetAt?: string | null;
        };
        DatabaseArchiver: {
            archivedCount?: number | null;
            failedCount?: number | null;
            lastArchivedAt?: string | null;
            lastFailedAt?: string | null;
            statsResetAt?: string | null;
        };
        DatabaseReplication: {
            pid?: number | null;
            backendStart?: string | null;
            state?: string | null;
            syncState?: string | null;
            sentLsn?: string | null;
            writeLsn?: string | null;
            flushLsn?: string | null;
            replayLsn?: string | null;
            writeLagSeconds?: number | null;
            flushLagSeconds?: number | null;
            replayLagSeconds?: number | null;
        };
        DatabaseReplicationSlot: {
            slotType?: string;
            active?: boolean;
            restartLsn?: string | null;
            confirmedFlushLsn?: string | null;
            walStatus?: string | null;
            safeWalBytes?: number | null;
        };
        DatabaseDurability: {
            status?: string;
            wal?: components["schemas"]["DatabaseWAL"] | null;
            archiver?: components["schemas"]["DatabaseArchiver"] | null;
            replication?: components["schemas"]["DatabaseReplication"][];
            replicationSlots?: components["schemas"]["DatabaseReplicationSlot"][];
            truncated?: boolean;
        };
        DatabaseCapabilities: {
            status?: string;
            activity?: string;
            ioTimingReason?: string;
            walTimingReason?: string;
            statementStatistics?: string;
            trackIoTiming?: boolean | null;
            trackWalIoTiming?: boolean | null;
            archiveMode?: string;
            walLevel?: string;
            inRecovery?: boolean;
            trackActivities?: boolean;
            trackCounts?: boolean;
            autovacuum?: boolean;
        };
        DatabaseActivitySummary: {
            connections?: number | null;
            active?: number | null;
            idle?: number | null;
            idleInTransaction?: number | null;
            waiting?: number | null;
            blocked?: number | null;
            maxConnections?: number | null;
            oldestTransactionAgeSeconds?: number | null;
        };
        DatabaseSession: {
            key?: string;
            pid?: number | null;
            backendStart?: string | null;
            role?: string | null;
            backendType?: string | null;
            state?: string | null;
            waitEventType?: string | null;
            waitEvent?: string | null;
            transactionAgeSeconds?: number | null;
            queryAgeSeconds?: number | null;
            stateAgeSeconds?: number | null;
        };
        DatabaseLock: {
            pid?: number | null;
            backendStart?: string | null;
            lockType?: string;
            mode?: string;
            granted?: boolean;
            relationKey?: string | null;
            waitStartedAt?: string | null;
        };
        DatabaseBlockingEdge: {
            blockedPid?: number | null;
            blockerPid?: number | null;
            waitSeconds?: number | null;
            blockedBackendStart?: string | null;
            blockerBackendStart?: string | null;
            blockerKind?: string;
        };
        DatabaseCapability: {
            status?: string;
            reason?: string;
            trackActivities?: boolean;
        };
        RuntimeSource: {
            source: string;
            status: components["schemas"]["SourceStatus"];
            reason: string;
            /** Format: date-time */
            sampledAt: string | null;
            /** Format: date-time */
            checkedAt: string;
            data: {
                [key: string]: unknown;
            } | null;
        };
        RuntimeDiagnostics: {
            /** @constant */
            schemaVersion: 1;
            /** @enum {string} */
            platform: "legacy" | "cloud-run";
            /** @constant */
            readOnly: true;
            sources: {
                [key: string]: components["schemas"]["RuntimeSource"];
            };
        };
        /** @description Native CNPG Pooler configuration. No observed readiness or resource totals are inferred from names. */
        PoolerOwner: {
            namespace: string;
            name: string;
            uid: string;
            cluster: string;
            generation: number | null;
            desiredInstances: number | null;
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
    getSession: {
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
                    "application/json": components["schemas"]["Session"];
                };
            };
            /** @description Success */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Authentication required */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Success */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
        };
    };
    login: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    password: string;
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
                    "application/json": components["schemas"]["Session"];
                };
            };
            /** @description Success */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Authentication required */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Success */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
        };
    };
    logout: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Session revoked */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Success */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
        };
    };
    overview: {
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
                    "application/json": components["schemas"]["Overview"];
                };
            };
            /** @description Success */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Authentication required */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Success */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
        };
    };
    infrastructure: {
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
                    "application/json": components["schemas"]["InfrastructureObservation"];
                };
            };
            /** @description Success */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Authentication required */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Success */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
        };
    };
    indexers: {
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
                    "application/json": components["schemas"]["PipelineObservation"];
                };
            };
            /** @description Success */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Authentication required */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Success */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
        };
    };
    databaseDiagnostics: {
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
                    "application/json": components["schemas"]["DatabaseObservation"];
                };
            };
            /** @description Success */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Authentication required */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Success */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
        };
    };
    exporter: {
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
                    "application/json": components["schemas"]["Observation"];
                };
            };
            /** @description Success */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Authentication required */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Success */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
        };
    };
    backups: {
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
                    "application/json": components["schemas"]["Observation"];
                };
            };
            /** @description Success */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Authentication required */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Success */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
        };
    };
    sources: {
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
                    "application/json": components["schemas"]["Sources"];
                };
            };
            /** @description Success */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Authentication required */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Success */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
        };
    };
    failures: {
        parameters: {
            query?: {
                cursor?: string;
                entity?: string;
                limit?: number;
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
                    "application/json": components["schemas"]["DetailPage"];
                };
            };
            /** @description Success */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Authentication required */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Success */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
        };
    };
    details: {
        parameters: {
            query?: {
                cursor?: string;
                entity?: string;
                limit?: number;
            };
            header?: never;
            path: {
                kind: "policies" | "venues" | "windows" | "failures" | "resync" | "tables" | "workloads" | "indexes" | "sessions" | "locks";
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
                    "application/json": components["schemas"]["DetailPage"];
                };
            };
            /** @description Success */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Authentication required */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Success */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
        };
    };
    history: {
        parameters: {
            query?: {
                range?: "1h" | "6h" | "24h" | "7d";
                entity?: "pipeline" | "kubernetes" | "database" | "databaseActivity" | "exporter" | "backups";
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
                    "application/json": components["schemas"]["History"];
                };
            };
            /** @description Success */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Authentication required */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Success */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
        };
    };
    pipelineChildren: {
        parameters: {
            query: {
                parent: string;
                cursor?: string;
                state?: string;
                limit?: number;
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
                    "application/json": components["schemas"]["PipelinePage"];
                };
            };
            /** @description Success */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Authentication required */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Success */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
        };
    };
    pipelineNode: {
        parameters: {
            query: {
                id: string;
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
                    "application/json": components["schemas"]["PipelineNode"];
                };
            };
            /** @description Success */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Authentication required */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Success */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
        };
    };
    databaseActivity: {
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
                    "application/json": components["schemas"]["DatabaseActivityObservation"];
                };
            };
            /** @description Success */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Authentication required */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Success */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
        };
    };
    databaseStorage: {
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
                    "application/json": components["schemas"]["DatabaseStorageObservation"];
                };
            };
            /** @description Success */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Authentication required */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Success */
            403: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
            /** @description Success */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIError"];
                };
            };
        };
    };
    getRuntimeDiagnostics: {
        parameters: {
            query?: {
                refresh?: "platform";
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Bounded runtime evidence with explicit source clocks and gaps */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RuntimeDiagnostics"];
                };
            };
            /** @description Owner session required */
            401: {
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
        };
    };
}
