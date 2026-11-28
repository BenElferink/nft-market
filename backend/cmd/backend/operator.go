package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/broker"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/serviceauth"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// sanitizeUpgradeError hides every driver and catalog message. Only a stable
// refusal code from the baseline package may be shown.
func sanitizeUpgradeError(err error) error {
	var refusal *baseline.Refusal
	if errors.As(err, &refusal) {
		return errors.New("fixed owner upgrade refused: " + refusal.Code)
	}
	return errors.New("fixed owner upgrade refused")
}

// assetsDeskIndexInstall builds the desk's keyset index (#267). It is not a
// fixed upgrade: the build needs longer than the fixed window allows.
const assetsDeskIndexInstall = "install-assets-desk-name-index-v1"

// assetImageIndexInstall builds the latest-mint media index (#257), the same
// way and for the same reason.
const assetImageIndexInstall = "install-asset-latest-image-index-v1"

// apiLoginCapacityRaise raises the API login's connection cap (#373).
const apiLoginCapacityRaise = "raise-api-login-capacity-v1"

// concurrentIndexInstalls are the owner commands that build one optional index
// with CREATE INDEX CONCURRENTLY under the long bound.
var concurrentIndexInstalls = map[string]struct {
	index   string
	install func(context.Context, *pgx.Conn) (bool, error)
}{
	assetsDeskIndexInstall: {baseline.AssetsDeskNameIndex, baseline.InstallAssetsDeskNameIndex},
	assetImageIndexInstall: {baseline.AssetLatestImageIndex, baseline.InstallAssetLatestImageIndex},
}

// fixedUpgrade names the fixed owner commands. Each takes no arguments and is the
// only path that may use DATABASE_OWNER_URL_FILE.
func fixedUpgrade(name string) bool {
	switch name {
	case "upgrade-provider-recovery-v1", "install-metadata-datum-index-v1", "install-collection-trait-facets-v1", "install-provider-flexible-plan-v1", "upgrade-retire-console-v1", "check-retire-console-v1", "provision-retired-console-group-v1", "upgrade-utxorpc-reclaim-v1", "revert-utxorpc-reclaim-v1":
		return true
	}
	return false
}

// Operator access is temporary database-owner authority. Runtime services never
// receive it; every mutation still uses the durable maintenance fence. This
// command has no signer or submission operation.
func runOperator(ctx context.Context, c config.Config, args []string) (result error) {
	if len(args) == 0 || c.Activation.MarketIsLive {
		return errors.New("operator requires a named operation with trading disabled")
	}
	if fixedUpgrade(args[0]) {
		defer func() {
			if result != nil {
				result = sanitizeUpgradeError(result)
			}
		}()
	} else if os.Getenv("DATABASE_OWNER_URL_FILE") != "" {
		return errors.New("owner URL file is reserved for the fixed upgrade command")
	}
	switch args[0] {
	case "upgrade-provider-recovery-v1", "install-metadata-datum-index-v1", "install-collection-trait-facets-v1", "install-provider-flexible-plan-v1", "upgrade-retire-console-v1", "check-retire-console-v1", "provision-retired-console-group-v1", "upgrade-utxorpc-reclaim-v1", "revert-utxorpc-reclaim-v1":
		if len(args) != 1 {
			return errors.New("fixed owner upgrade accepts no arguments")
		}
		var err error
		c.DatabaseURL, err = upgradeOwnerURL(c)
		if err != nil {
			return err
		}

	case "maintenance-status":
		if len(args) != 1 {
			return errors.New("maintenance-status accepts no arguments")
		}
	case "maintenance-recover":
		if len(args) != 5 {
			return errors.New("maintenance-recover requires KIND OWNER TOKEN RECEIPT_SHA256")
		}
	case "chain-check":
		if len(args) != 1 {
			return errors.New("chain-check accepts no arguments")
		}
	case "replay-check":
		if len(args) != 2 {
			return errors.New("replay-check requires a minimum coverage slot")
		}
	case "queue-kick":
		if len(args) != 2 || args[1] != "chain" && args[1] != "market" {
			return errors.New("queue-kick requires chain or market")
		}
	case "loyalty-activate", "loyalty-rewind":
		if _, err := parseLoyaltyArguments(args[1:]); err != nil {
			return err
		}
	case "media-ref-backfill":
		if _, err := parseMediaRefArguments(args[1:]); err != nil {
			return err
		}
	case "collection-title-refresh":
		if _, err := parseTitleRefreshArguments(args[1:]); err != nil {
			return err
		}
	case traitFacetsBackfill:
		if _, err := parseTraitFacetsArguments(args[1:]); err != nil {
			return err
		}
	case venueBackfillOperation:
		if _, err := parseVenueBackfillArguments(args[1:]); err != nil {
			return err
		}
	case assetsDeskIndexInstall, assetImageIndexInstall, apiLoginCapacityRaise:
		if len(args) != 1 {
			return errors.New(args[0] + " accepts no arguments")
		}
	case "datum-accept-unavailable":
		if len(args) < 2 || len(args) > 3 || len(args) == 3 && args[2] != "--apply" {
			return errors.New("datum-accept-unavailable requires MANIFEST.json [--apply]")
		}
	default:
		return errors.New("unsupported operator operation")
	}
	limit := 5 * time.Minute
	if args[0] == "media-ref-backfill" || args[0] == "collection-title-refresh" || args[0] == traitFacetsBackfill {
		// A bulk rewrite is batched and resumable; a rerun continues where an
		// expired bound stopped.
		limit = 6 * time.Hour
	}
	if _, ok := concurrentIndexInstalls[args[0]]; ok {
		// A concurrent build over every asset row outlasts the fixed-upgrade
		// window; it holds no lock that blocks reads or writes meanwhile.
		limit = 2 * time.Hour
	}
	if fixedUpgrade(args[0]) {
		deadline, err := upgradeDeadline(time.Now())
		if err != nil {
			return err
		}
		// Reserve four seconds for the transaction rollback and pool drain.
		limit = min(56*time.Second, time.Until(deadline))
	}
	operation, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	open := store.OpenOwnerOperator
	if args[0] == "provision-retired-console-group-v1" {
		// An empty restore target has no baseline identity yet.
		open = store.OpenOwnerBootstrap
	}
	db, err := open(operation, c)
	if err != nil {
		return err
	}
	defer func() {
		closeCtx, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		result = errors.Join(result, db.CloseContext(closeCtx))
	}()
	write := func(value any) error { return json.NewEncoder(os.Stdout).Encode(value) }
	if fixedUpgrade(args[0]) {
		conn, err := db.Pool.Acquire(operation)
		if err != nil {
			return err
		}
		defer conn.Release()
		if _, err := upgradeDeadline(time.Now()); err != nil {
			return err
		}
		value, err := runFixedUpgrade(operation, args[0], conn.Conn())
		if err != nil {
			return err
		}
		return write(value)
	}
	if build, ok := concurrentIndexInstalls[args[0]]; ok {
		conn, err := db.Pool.Acquire(operation)
		if err != nil {
			return err
		}
		defer conn.Release()
		applied, err := build.install(operation, conn.Conn())
		if err != nil {
			return err
		}
		return write(store.Document{"index": build.index, "applied": applied, "baseIdentity": baseline.Identity, "tradingEnabled": false})
	}
	if args[0] == apiLoginCapacityRaise {
		conn, err := db.Pool.Acquire(operation)
		if err != nil {
			return err
		}
		defer conn.Release()
		applied, err := baseline.RaiseAPILoginCapacity(operation, conn.Conn())
		if err != nil {
			return err
		}
		return write(store.Document{"login": "aggro_render_api_login", "connectionLimit": baseline.APILoginRaisedLimit, "applied": applied, "baseIdentity": baseline.Identity, "tradingEnabled": false})
	}
	if args[0] == "maintenance-status" {
		fence, err := maintenance.ReadFence(operation, db.Pool)
		if err != nil {
			return err
		}
		return write(fence)
	}
	if args[0] == "maintenance-recover" {
		token, err := strconv.ParseInt(args[3], 10, 64)
		if err != nil || token < 1 {
			return errors.New("invalid maintenance recovery token")
		}
		guard, err := maintenance.Lock(operation, db.Pool)
		if err != nil {
			return err
		}
		defer guard.Close()
		fence := maintenance.Fence{Kind: args[1], Owner: args[2], Token: token}
		if err := guard.Recover(operation, fence, args[4]); err != nil {
			return err
		}
		return write(store.Document{"recovered": true, "kind": fence.Kind, "owner": fence.Owner, "token": fence.Token})
	}
	if args[0] == "queue-kick" {
		var changed bool
		if err := db.Pool.QueryRow(operation, `SELECT operations.operator_queue_kick($1)`, args[1]).Scan(&changed); err != nil {
			return err
		}
		return write(store.Document{"queued": changed})
	}
	if args[0] == venueBackfillOperation {
		value, err := venueBackfillOperator(operation, c, db, args[1:])
		if err != nil {
			return err
		}
		return write(value)
	}
	if args[0] == "media-ref-backfill" {
		value, err := mediaRefOperator(operation, db, args[1:])
		if err != nil {
			return err
		}
		return write(value)
	}
	if args[0] == "collection-title-refresh" {
		value, err := titleRefreshOperator(operation, db, args[1:], os.Stdout, os.Stderr)
		if err != nil {
			return err
		}
		return write(value)
	}
	if args[0] == traitFacetsBackfill {
		value, err := traitFacetsOperator(operation, db, args[1:], os.Stderr)
		if value != nil {
			// Also on an incomplete run: the result names what is left.
			err = errors.Join(err, write(value))
		}
		return err
	}
	remote, err := broker.NewClient(os.Getenv("BROKER_ORIGIN"), renderCredentials(serviceauth.API))
	if err != nil {
		return err
	}
	defer remote.Close()
	p := provider.New(c)
	p.Remote, p.Workload = remote, "operator"
	engine, err := renderEngine(db, p)
	if err != nil {
		return err
	}
	defer engine.Close()
	switch args[0] {
	case "datum-accept-unavailable":
		file, err := os.Open(args[1])
		if err != nil {
			return errors.New("accepted datum manifest unavailable")
		}
		defer file.Close()
		raw, err := io.ReadAll(io.LimitReader(file, (4<<20)+1))
		if err != nil {
			return err
		}
		manifest, err := indexer.ParseAcceptedDatumManifest(raw)
		if err != nil {
			return err
		}
		if manifest.Network != c.Public.Network {
			return errors.New("accepted manifest network mismatch")
		}
		settings, err := config.LoadArchive(c.Public.Network)
		if err != nil {
			return err
		}
		archive, closeArchive, err := store.OpenEvidenceArchive(operation, db, settings)
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, closeArchive()) }()
		engine.Evidence = archive
		var value map[string]any
		if len(args) == 3 {
			err = maintenance.Run(operation, db.Pool, "repair", args[0], func(work context.Context) error {
				var err error
				value, err = engine.AcceptUnavailableDatums(work, raw, true)
				return err
			})
		} else {
			value, err = engine.AcceptUnavailableDatums(operation, raw, false)
		}
		if err != nil {
			return err
		}
		return write(value)
	case "chain-check":
		if err := p.Verify(operation, engine.ProofAddresses()); err != nil {
			return err
		}
		protocol, err := p.Protocol(operation)
		if err != nil {
			return err
		}
		tip, err := p.Tip(operation)
		if err != nil {
			return err
		}
		return write(store.Document{"network": c.Public.Network, "networkMagic": c.Public.NetworkMagic, "verifiedTipSlot": tip, "maxTxSize": protocol.MaxTxSize, "coinsPerUtxoByte": protocol.CoinsPerUtxoByte})
	case "replay-check":
		floor, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil || floor < 1 {
			return errors.New("invalid replay coverage slot")
		}
		value, err := engine.ReplayCheck(operation, floor)
		if err != nil {
			return err
		}
		return write(value)
	case "loyalty-activate", "loyalty-rewind":
		var value store.Document
		err := maintenance.Run(operation, db.Pool, "repair", args[0], func(work context.Context) error {
			var err error
			value, err = activateLoyalty(work, db, engine, args[1:], args[0] == "loyalty-rewind")
			return err
		})
		if err != nil {
			return err
		}
		return write(value)
	}
	return errors.New("unsupported operator operation")
}

// runFixedUpgrade performs one fixed owner command and returns its sanitized
// result. It is separate from owner connection admission so its output is testable.
func runFixedUpgrade(ctx context.Context, name string, conn *pgx.Conn) (store.Document, error) {
	switch name {
	case "install-metadata-datum-index-v1":
		applied, err := baseline.InstallMetadataDatumIndex(ctx, conn)
		if err != nil {
			return nil, err
		}
		return store.Document{"index": "chain_history_datum_metadata_page", "applied": applied, "baseIdentity": baseline.Identity, "tradingEnabled": false}, nil
	case "install-provider-flexible-plan-v1":
		applied, err := baseline.ApplyProviderFlexiblePlan(ctx, conn)
		if err != nil {
			return nil, err
		}
		return store.Document{"upgrade": baseline.ProviderFlexiblePlanUpgrade, "applied": applied, "baseIdentity": baseline.Identity, "tradingEnabled": false}, nil
	case "install-collection-trait-facets-v1":
		applied, err := baseline.ApplyCollectionTraitFacets(ctx, conn)
		if err != nil {
			return nil, err
		}
		return store.Document{"upgrade": baseline.CollectionTraitFacetsUpgrade, "applied": applied, "baseIdentity": baseline.Identity, "tradingEnabled": false}, nil
	case "upgrade-retire-console-v1", "check-retire-console-v1":
		commit := name == "upgrade-retire-console-v1"
		applied, err := baseline.ApplyConsoleRetirement(ctx, conn, commit)
		if err != nil {
			return nil, err
		}
		value := store.Document{"upgrade": baseline.ConsoleRetirementUpgrade, "artifactSHA256": baseline.ConsoleRetirementSHA256(), "committed": commit && applied, "baseIdentity": baseline.Identity, "tradingEnabled": false}
		if commit {
			value["applied"] = applied
		} else {
			value["wouldApply"] = applied
		}
		return value, nil
	case "provision-retired-console-group-v1":
		created, err := baseline.ProvisionRetiredConsoleGroup(ctx, conn)
		if err != nil {
			return nil, err
		}
		return store.Document{"group": "aggro_render_console", "created": created, "tradingEnabled": false}, nil
	case "upgrade-utxorpc-reclaim-v1":
		applied, err := baseline.ApplyUTxORPCReclaim(ctx, conn)
		if err != nil {
			return nil, err
		}
		return store.Document{"upgrade": baseline.UTxORPCReclaimUpgrade, "artifactSHA256": baseline.UTxORPCReclaimSHA256(), "applied": applied, "baseIdentity": baseline.Identity, "tradingEnabled": false}, nil
	case "revert-utxorpc-reclaim-v1":
		reverted, err := baseline.RevertUTxORPCReclaim(ctx, conn)
		if err != nil {
			return nil, err
		}
		return store.Document{"upgrade": baseline.UTxORPCReclaimUpgrade, "reverted": reverted, "baseIdentity": baseline.Identity, "tradingEnabled": false}, nil
	case "upgrade-provider-recovery-v1":
		applied, err := baseline.ApplyProviderRecoveryUpgrade(ctx, conn)
		if err != nil {
			return nil, err
		}
		return store.Document{"upgrade": baseline.ProviderRecoveryUpgrade, "artifactSHA256": baseline.ProviderRecoveryUpgradeSHA256(), "applied": applied, "baseIdentity": baseline.Identity, "tradingEnabled": false}, nil
	}
	return nil, errors.New("unsupported operator operation")
}
