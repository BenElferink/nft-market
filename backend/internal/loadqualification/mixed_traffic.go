package loadqualification

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"time"

	"github.com/benelferink/nft-market/backend/internal/api"
	"github.com/benelferink/nft-market/backend/internal/store"
)

type mixedRequest struct {
	kind                string
	spec                fixtureSpec
	wallets             []string
	policies            []string
	index, start, count int
	allowUpdated        bool
}

func (m *mixedFixture) collectionPhases() []phaseSpec {
	collections := phaseSpec{name: "collections-catalog"}
	for i := 0; i < 24; i++ {
		v := mixedRequest{spec: m.spec, wallets: m.wallets}
		var path string
		switch {
		case i < 8:
			v.kind = "collections"
			for j := 0; j < 4; j++ {
				v.policies = append(v.policies, mixedPolicy(i*4+j))
			}
			path = "/collections?limit=4&after=" + fmt.Sprintf("%056x", 99+i*4)
		case i < 16:
			v.kind = "collection"
			v.policies = []string{mixedPolicy((i - 8) * 8)}
			path = "/collections/cardano/" + v.policies[0]
		default:
			v.kind = "collections"
			for j := 0; j < 4; j++ {
				v.policies = append(v.policies, mixedPolicy((i-16)*4+j))
			}
			path = "/collections?limit=4&sort=floor&dir=asc&policy=all&after=" + fmt.Sprintf("%056x", 99+(i-16)*4)
		}
		collections.requests = append(collections.requests, request{path: path, mixed: &v})
	}
	assets := phaseSpec{name: "assets-and-desks"}
	for i := 0; i < 16; i++ {
		index := i
		if i%2 != 0 {
			index = 2048 + i
		}
		v := mixedRequest{kind: "asset", spec: m.spec, wallets: m.wallets, index: index}
		assets.requests = append(assets.requests, request{path: "/assets/cardano/" + m.spec.identity(index, m.wallets).Unit, mixed: &v})
	}
	for i := 0; i < 16; i++ {
		offset := 0
		if i%2 != 0 {
			offset = 60
		}
		v := mixedRequest{kind: "desk", spec: m.spec, wallets: m.wallets, index: i, start: offset, count: 4, policies: []string{mixedPolicy(i)}}
		assets.requests = append(assets.requests, request{path: fmt.Sprintf("/collections/cardano/%s/desk?view=assets&sort=name&dir=asc&limit=4&offset=%d", v.policies[0], offset), mixed: &v})
	}
	return []phaseSpec{collections, assets}
}

type mixedCollectionWire struct {
	Policy string `json:"policyId"`
	Chain  string `json:"chain"`
	Title  string `json:"title"`
	Count  *int64 `json:"nftCount"`
	Assets *int64 `json:"assetCount"`
	Floor  string `json:"floorLovelace"`
	Volume string `json:"volumeLovelace"`
}

func collectionMatches(raw json.RawMessage, policy string) bool {
	var c mixedCollectionWire
	return json.Unmarshal(raw, &c) == nil && c.Policy == policy && c.Chain == "cardano" && c.Title == "Policy 00000000" && c.Count != nil && *c.Count == 64 && c.Assets != nil && *c.Assets == 64 && c.Floor == mixedPrice && c.Volume == mixedVolume
}

func knownItems(raw json.RawMessage, count int) ([]json.RawMessage, bool) {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || items == nil || len(items) != count {
		return nil, false
	}
	return items, true
}

func saleMatches(raw json.RawMessage, req mixedRequest, index int) bool {
	want := req.spec.identity(index, req.wallets)
	var s struct {
		ID     string  `json:"id"`
		Venue  string  `json:"venue"`
		Chain  string  `json:"chain"`
		Policy string  `json:"collectionPolicyId"`
		Price  string  `json:"priceLovelace"`
		Name   string  `json:"name"`
		Image  *string `json:"image"`
		SoldAt string  `json:"soldAt"`
		Asset  struct {
			Unit     string `json:"unit"`
			Policy   string `json:"policyId"`
			Name     string `json:"assetName"`
			Quantity string `json:"quantity"`
		} `json:"asset"`
	}
	return json.Unmarshal(raw, &s) == nil && s.ID == mixedSaleID(index) && s.Venue == want.Venue && s.Chain == "cardano" && s.Policy == want.Policy && s.Price == mixedPrice && s.Name == want.Name && s.Image != nil && *s.Image == "" && s.SoldAt == time.UnixMilli(int64(6000-index)).UTC().Format(time.RFC3339Nano) && s.Asset.Unit == want.Unit && s.Asset.Policy == want.Policy && s.Asset.Name == want.AssetName && s.Asset.Quantity == "1"
}

func eventMatches(raw json.RawMessage, req mixedRequest, index int) bool {
	want := req.spec.identity(index, req.wallets)
	var e struct {
		ID     string `json:"id"`
		Venue  string `json:"venue"`
		Chain  string `json:"chain"`
		Kind   string `json:"kind"`
		Policy string `json:"policyId"`
		Unit   string `json:"unit"`
		Amount string `json:"amountLovelace"`
		Title  string `json:"title"`
		At     *int64 `json:"at"`
		Label  string `json:"label"`
		Ago    string `json:"ago"`
		Href   string `json:"href"`
	}
	return json.Unmarshal(raw, &e) == nil && e.ID == mixedEventID(index) && e.Venue == "aggro" && e.Chain == "cardano" && e.Kind == "list" && e.Policy == want.Policy && e.Unit == want.Unit && e.Amount == mixedPrice && e.Title == want.Name && e.At != nil && *e.At == int64(7000-index) && e.Label != "" && e.Ago != "" && e.Href == "/asset/cardano/"+want.Unit
}

func validateMixedResponse(body []byte, req mixedRequest) (bool, *string, bool) {
	if req.spec.name != MixedFixture || len(req.wallets) != 64 {
		return false, nil, false
	}
	switch req.kind {
	case "collection":
		return len(req.policies) == 1 && collectionMatches(body, req.policies[0]), nil, false
	case "collections":
		items, ok := knownItems(body, len(req.policies))
		if !ok || len(req.policies) != 4 {
			return false, nil, false
		}
		for i, item := range items {
			if !collectionMatches(item, req.policies[i]) {
				return false, nil, false
			}
		}
		return true, nil, false
	case "desk":
		var d struct {
			Collection json.RawMessage `json:"collection"`
			Listings   json.RawMessage `json:"listings"`
			Offers     json.RawMessage `json:"offers"`
			Sales      json.RawMessage `json:"sales"`
			More       *bool           `json:"hasMore"`
			MoreAssets *bool           `json:"hasMoreAssets"`
			MoreOffers *bool           `json:"hasMoreOffers"`
		}
		if json.Unmarshal(body, &d) != nil || len(req.policies) != 1 || !collectionMatches(d.Collection, req.policies[0]) || d.More == nil || *d.More != (req.start == 0) || d.MoreAssets == nil || *d.MoreAssets != (req.start == 0) || d.MoreOffers == nil || *d.MoreOffers {
			return false, nil, false
		}
		items, ok := knownItems(d.Listings, 4)
		if !ok {
			return false, nil, false
		}
		if _, ok = knownItems(d.Offers, 0); !ok {
			return false, nil, false
		}
		if _, ok = knownItems(d.Sales, 0); !ok {
			return false, nil, false
		}
		for j, item := range items {
			if !listingMatches(item, req.spec.identity(req.index+(req.start+j)*64, req.wallets)) {
				return false, nil, false
			}
		}
		return true, nil, false
	case "asset":
		var d struct {
			Catalog struct {
				Listings    json.RawMessage `json:"listings"`
				Offers      json.RawMessage `json:"offers"`
				Sales       json.RawMessage `json:"sales"`
				Collections json.RawMessage `json:"collections"`
			} `json:"catalog"`
			Resolved struct {
				Listing json.RawMessage `json:"listing"`
				Listed  *bool           `json:"listed"`
			} `json:"resolved"`
			Story struct {
				Events   json.RawMessage `json:"events"`
				Headline string          `json:"headline"`
			} `json:"story"`
		}
		if json.Unmarshal(body, &d) != nil || d.Resolved.Listed == nil || !*d.Resolved.Listed || d.Story.Headline == "" {
			return false, nil, false
		}
		want := req.spec.identity(req.index, req.wallets)
		listings, ok := knownItems(d.Catalog.Listings, 1)
		if !ok || !listingMatches(listings[0], want) || !listingMatches(d.Resolved.Listing, want) {
			return false, nil, false
		}
		if _, ok = knownItems(d.Catalog.Offers, 0); !ok {
			return false, nil, false
		}
		collections, ok := knownItems(d.Catalog.Collections, 1)
		if !ok || !collectionMatches(collections[0], want.Policy) {
			return false, nil, false
		}
		n := 0
		if req.index < 128 {
			n = 1
		}
		sales, ok := knownItems(d.Catalog.Sales, n)
		if !ok || (n == 1 && !saleMatches(sales[0], req, req.index)) {
			return false, nil, false
		}
		n = 0
		if req.index < 256 {
			n = 1
		}
		events, ok := knownItems(d.Story.Events, n)
		if !ok || (n == 1 && !eventMatches(events[0], req, req.index)) {
			return false, nil, false
		}
		return true, nil, false
	case "sales", "activity":
		var page struct {
			Items  json.RawMessage `json:"items"`
			Cursor json.RawMessage `json:"nextCursor"`
			More   *bool           `json:"hasMore"`
			AsOf   *int64          `json:"asOf"`
		}
		if json.Unmarshal(body, &page) != nil || len(page.Cursor) == 0 {
			return false, nil, false
		}
		items, ok := knownItems(page.Items, req.count)
		if !ok {
			return false, nil, false
		}
		for j, item := range items {
			valid := saleMatches(item, req, req.start+j)
			if req.kind == "activity" {
				valid = eventMatches(item, req, req.start+j)
			}
			if !valid {
				return false, nil, false
			}
		}
		var cursor *string
		if json.Unmarshal(page.Cursor, &cursor) != nil {
			return false, nil, false
		}
		last := req.start + req.count - 1
		total := 128
		if req.kind == "activity" {
			total = 256
		}
		if req.kind == "sales" && (page.More == nil || *page.More != (last+1 < total) || page.AsOf == nil || *page.AsOf != 10000) {
			return false, nil, false
		}
		if last+1 == total {
			return bytes.Equal(bytes.TrimSpace(page.Cursor), []byte("null")), nil, false
		}
		want, err := mixedHistoryCursor(req.kind, last)
		return err == nil && cursor != nil && *cursor == want, cursor, false
	case "freshness":
		var page struct {
			Items []json.RawMessage `json:"items"`
		}
		if json.Unmarshal(body, &page) != nil || page.Items == nil || len(page.Items) != 1 {
			return false, nil, false
		}
		want := req.spec.identity(req.index, req.wallets)
		if listingMatches(page.Items[0], want) {
			return true, nil, false
		}
		want.Price = mixedUpdatedPrice
		return req.allowUpdated && listingMatches(page.Items[0], want), nil, true
	}
	return false, nil, false
}

func mixedHistoryCursor(kind string, last int) (string, error) {
	if (kind != "sales" && kind != "activity") || last < 0 || (kind == "sales" && last >= 128) || (kind == "activity" && last >= 256) {
		return "", fmt.Errorf("mixed history cursor outside fixture")
	}
	if kind == "activity" {
		c := struct {
			Version int    `json:"v"`
			Chain   string `json:"chain"`
			Venue   string `json:"venue"`
			At      int64  `json:"at"`
			ID      string `json:"id"`
		}{1, "cardano", "aggro", int64(7000 - last), mixedEventID(last)}
		raw, _ := json.Marshal(c)
		encoded := base64.RawURLEncoding.EncodeToString(raw)
		return encoded, store.ValidateActivityCursor(store.ActivityPageOptions{Venue: "aggro", Cursor: encoded, Limit: 8})
	}
	c := struct {
		Version int    `json:"v"`
		Kind    string `json:"kind"`
		Chain   string `json:"chain"`
		Venue   string `json:"venue"`
		Query   string `json:"q"`
		From    int64  `json:"from"`
		To      int64  `json:"to"`
		AsOf    int64  `json:"asOf"`
		At      int64  `json:"at"`
		ID      string `json:"id"`
	}{1, "sales", "cardano", "", "", 5000, 10000, 10000, int64(6000 - last), mixedSaleID(last)}
	raw, _ := json.Marshal(c)
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	from, asOf := int64(5000), int64(10000)
	return encoded, store.ValidateFeedPage("sales", store.FeedPageOptions{Cursor: encoded, From: &from, AsOf: &asOf, Limit: 4})
}

func (t *traffic) mixedSequential(ctx context.Context, s *api.Server, name string, requests int, next func(int, *string) request, after func(int, result) bool) Phase {
	p := Phase{Name: name, Planned: requests, Status: map[int]int{}}
	before := s.PublicReadCacheStats()
	started := time.Now()
	var cursor *string
	values := []float64{}
	keys := map[string]bool{}
	for i := 0; i < requests; i++ {
		if ctx.Err() != nil {
			break
		}
		v := next(i, cursor)
		keys[digestBytes([]byte(v.path))] = true
		r := t.one(ctx, v)
		p.Attempted++
		p.Status[r.status]++
		p.ResponseBytes += r.bytes
		values = append(values, r.ms)
		if !r.valid || !after(i, r) {
			p.Errors++
			break
		}
		cursor = r.cursor
	}
	p.DistinctKeys = len(keys)
	p.P50MS = percentile(values, .5)
	p.P95MS = percentile(values, .95)
	p.ElapsedMS = float64(time.Since(started)) / float64(time.Millisecond)
	p.Cache = cacheDelta(before, s.PublicReadCacheStats())
	return p
}

func (m *mixedFixture) historyPhase(ctx context.Context, t *traffic, s *api.Server, kind string) Phase {
	name, count, limit := "sales-history", 32, 4
	if kind == "activity" {
		name, limit = "activity-history", 8
	}
	return t.mixedSequential(ctx, s, name, count, func(i int, cursor *string) request {
		path := "/sales/page?limit=4&from=5000&asOf=10000"
		if kind == "activity" {
			path = "/activity/page?limit=8&venue=aggro"
		}
		if cursor != nil {
			path += "&cursor=" + url.QueryEscape(*cursor)
		}
		v := mixedRequest{kind: kind, spec: m.spec, wallets: m.wallets, start: i * limit, count: limit}
		return request{path: path, mixed: &v}
	}, func(int, result) bool { return true })
}

func (m *mixedFixture) freshnessPhase(ctx context.Context, t *traffic, s *api.Server, start chan<- struct{}) Phase {
	fresh := map[int]bool{}
	phase := t.mixedSequential(ctx, s, "indexing-retry-freshness", 40, func(i int, _ *string) request {
		index := 8 + i%8
		v := mixedRequest{kind: "freshness", spec: m.spec, wallets: m.wallets, index: index, allowUpdated: i > 0}
		return request{path: feed("LoadAsset" + m.spec.number(index)), credential: 1, mixed: &v}
	}, func(i int, r result) bool {
		if i == 0 {
			m.evidence.Indexing.InitialReadPassed = !r.updated
			close(start)
		}
		if i >= 32 {
			if !r.updated {
				return false
			}
			fresh[i%8] = true
		}
		if i < 39 {
			timer := time.NewTimer(time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return false
			case <-timer.C:
			}
		}
		return true
	})
	m.evidence.Indexing.FreshRows = len(fresh)
	m.evidence.Indexing.FreshReadPassed = phase.Attempted == 40 && phase.Errors == 0 && len(fresh) == 8 && phase.Cache.Bypasses == 40
	return phase
}
