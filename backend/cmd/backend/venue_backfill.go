package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"math/big"
	"strconv"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/registry"
)

const venueBackfillOperation = "venue-history-backfill"

type venueBackfillOptions struct {
	Venue                    string
	MinSales, MaxSales       int64
	MinLovelace, MaxLovelace string
	// Resume re-arms a halted run from its last committed page and counts.
	Resume bool
}

// venue-history-backfill spacebudz --min-sales N --max-sales N --min-ada N --max-ada N
// arms the bounded re-read (#338). The broker's discovery worker then pages
// through it, resumable, and activates the gated watch set only when the
// observed Buy/Sell candidates fall inside these bounds.
func parseVenueBackfillArguments(args []string) (venueBackfillOptions, error) {
	var opt venueBackfillOptions
	usage := errors.New(venueBackfillOperation + " requires spacebudz [--resume] --min-sales N --max-sales N --min-ada N --max-ada N")
	if len(args) < 1 || args[0] != "spacebudz" {
		return opt, usage
	}
	opt.Venue = args[0]
	fs := flag.NewFlagSet(venueBackfillOperation, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Int64Var(&opt.MinSales, "min-sales", -1, "")
	fs.Int64Var(&opt.MaxSales, "max-sales", -1, "")
	minADA := fs.Int64("min-ada", -1, "")
	maxADA := fs.Int64("max-ada", -1, "")
	fs.BoolVar(&opt.Resume, "resume", false, "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 || opt.MinSales < 1 || opt.MaxSales < opt.MinSales || opt.MaxSales > 1000000 || *minADA < 1 || *maxADA < *minADA || *maxADA > 45000000000 {
		return opt, usage
	}
	ada := big.NewInt(1000000)
	opt.MinLovelace = new(big.Int).Mul(big.NewInt(*minADA), ada).String()
	opt.MaxLovelace = new(big.Int).Mul(big.NewInt(*maxADA), ada).String()
	return opt, nil
}

func venueBackfillOperator(ctx context.Context, c config.Config, db *store.DB, args []string) (store.Document, error) {
	opt, err := parseVenueBackfillArguments(args)
	if err != nil {
		return nil, err
	}
	e := &indexer.Engine{DB: db, Provider: provider.New(c)}
	if err := json.Unmarshal(registry.Venues, &e.Venues); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(registry.GatedVenues, &e.Gated); err != nil {
		return nil, err
	}
	if err := indexer.ValidateGated(e.Gated); err != nil {
		return nil, err
	}
	arm := e.ArmVenueBackfill
	if opt.Resume {
		arm = e.ResumeVenueBackfill
	}
	armed, err := arm(ctx, indexer.VenueBackfill{Venue: opt.Venue, Stage: 1, Resume: indexer.SpaceBudzBackfillStart, MinSales: opt.MinSales, MaxSales: opt.MaxSales, MinLovelace: opt.MinLovelace, MaxLovelace: opt.MaxLovelace})
	if err != nil {
		return nil, err
	}
	return store.Document{"armed": true, "resumed": opt.Resume, "resumedFromJob": armed.ResumedFrom, "resumedJobError": armed.ResumedError, "salesSoFar": armed.Sales, "salesLovelaceSoFar": armed.SalesLovelace, "venue": armed.Venue, "stage": armed.Stage, "fromSlot": armed.Resume.Slot, "fromHeight": armed.Resume.Height, "toSlot": armed.Target.Slot, "toHeight": armed.Target.Height, "blocks": strconv.FormatInt(armed.Target.Height-armed.Resume.Height, 10), "salesBounds": []int64{armed.MinSales, armed.MaxSales}, "lovelaceBounds": []string{armed.MinLovelace, armed.MaxLovelace}, "tradingEnabled": false}, nil
}
