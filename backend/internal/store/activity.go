package store

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
)

func displayADA(raw string) string {
	n, ok := new(big.Int).SetString(raw, 10)
	if !ok {
		return ""
	}
	ada, _ := strconv.ParseFloat(raw, 64)
	ada /= 1000000
	if ada >= 1000 {
		suffix, scale := "k", float64(1000)
		for _, v := range []struct {
			suffix string
			scale  float64
		}{{"m", 1000000}, {"b", 1000000000}, {"t", 1000000000000}} {
			if ada >= v.scale {
				suffix, scale = v.suffix, v.scale
			}
		}
		s := fmt.Sprintf("%.2f", math.Round(ada/scale*100)/100)
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		return "₳" + s + suffix
	}
	whole := new(big.Int).Div(new(big.Int).Set(n), big.NewInt(1000000))
	fraction := new(big.Int).Mod(n, big.NewInt(1000000))
	if fraction.Sign() == 0 {
		return "₳" + whole.String()
	}
	return "₳" + whole.String() + "." + strings.TrimRight(fmt.Sprintf("%06d", fraction.Int64()), "0")
}
func activityLabel(d Document) string {
	price, previous := displayADA(String(d, "amountLovelace")), displayADA(String(d, "previousAmountLovelace"))
	name := String(d, "name")
	if String(d, "priceScope") == "order" {
		name = "order"
	}
	if name == "" {
		name = "asset"
	}
	bid := "bid on " + name
	if d["offerKind"] == "collection" {
		bid = "collection bid"
	}
	switch String(d, "kind") {
	case "list":
		return "Listed " + name + " at " + price
	case "unlist":
		return "Unlisted " + name
	case "update-price":
		if previous != "" {
			return "Updated " + name + " from " + previous + " to " + price
		}
		return "Updated " + name + " to " + price
	case "sale":
		return "Sold " + name + " for " + price
	case "bid":
		if d["offerKind"] == "collection" {
			return "Collection bid " + price
		}
		return "Asset bid " + price
	case "accept":
		if d["targetSourceOrder"] != nil {
			return "Exchanged the original bound native Offering and ADA peer"
		}
		if price == "" {
			return "Accepted " + bid + "; settlement price unavailable"
		}
		return "Accepted " + bid + " for " + price
	case "reject":
		return "Rejected " + bid + " for " + price
	case "cancel":
		return "Undid " + bid + " for " + price
	}
	return ""
}
func ago(ms int64) string {
	delta := float64(max(int64(60000), time.Now().UnixMilli()-ms))
	mins := int64(math.Round(delta / 60000))
	if mins < 60 {
		return fmt.Sprintf("%dm ago", mins)
	}
	hours := int64(math.Round(delta / 3600000))
	if hours < 48 {
		return fmt.Sprintf("%dh ago", hours)
	}
	days := int64(math.Round(delta / 86400000))
	if days < 60 {
		return fmt.Sprintf("%dd ago", days)
	}
	months := max(1, int64(math.Round(float64(days)/30)))
	if months < 24 {
		return fmt.Sprintf("%dmo ago", months)
	}
	return fmt.Sprintf("%dy ago", max(1, int64(math.Round(float64(days)/365))))
}
func presentActivity(rows []Document) []Document {
	hide, accepted := map[string]bool{}, map[string]bool{}
	for _, r := range rows {
		if ids, ok := r["suppressListingIds"].([]any); ok {
			for _, id := range ids {
				if s, ok := id.(string); ok {
					hide[s] = true
				}
			}
		}
		if r["kind"] == "accept" {
			accepted[activitySettlementKey(r)] = true
		}
	}
	out := []Document{}
	seen := map[string]bool{}
	for _, r := range rows {
		if r["kind"] == "list" && hide[String(r, "listingId")] || r["kind"] == "sale" && accepted[activitySettlementKey(r)] || seen[String(r, "id")] {
			continue
		}
		seen[String(r, "id")] = true
		r["ago"] = ago(Number(r, "atMs"))
		r["time"] = r["at"]
		r["at"] = Number(r, "atMs")
		r["title"] = r["name"]
		if String(r, "title") == "" {
			r["title"] = r["assetName"]
		}
		if r["amountLovelace"] == nil && r["priceLovelace"] != nil {
			r["amountLovelace"] = r["priceLovelace"]
		}
		if r["offerKind"] == "collection" {
			r["image"] = r["collectionLogo"]
		}
		r["label"] = activityLabel(r)
		if unit := String(r, "unit"); unit != "" {
			r["href"] = "/asset/cardano/" + unit
		} else if policy := String(r, "policyId"); policy != "" {
			r["href"] = "/collections/cardano/" + policy
		}
		out = append(out, r)
	}
	return out
}

func activitySettlementKey(d Document) string {
	if orderID := String(d, "orderId"); orderID != "" {
		return String(d, "txHash") + ":order:" + orderID
	}
	return String(d, "txHash") + ":unit:" + String(d, "unit")
}

func AssetStory(events []Document, catalog Document, unit string) Document {
	headline := "No recorded market activity yet."
	listings, _ := catalog["listings"].([]Document)
	var listing Document
	for _, l := range listings {
		asset, _ := l["asset"].(map[string]any)
		if String(asset, "unit") == unit {
			listing = l
			break
		}
	}
	ask := ""
	if listing != nil && String(listing, "priceScope") != "order" && String(listing, "seller") != "" && String(listing, "priceLovelace") != "0" {
		ask = displayADA(String(listing, "priceLovelace"))
	}
	var lastSale Document
	relists, bids := 0, 0
	for _, e := range events {
		if e["kind"] == "sale" && String(e, "priceScope") != "order" && lastSale == nil {
			lastSale = e
		}
		if e["kind"] == "bid" {
			bids++
		}
	}
	for _, e := range events {
		if e["kind"] == "list" && lastSale != nil && Number(e, "at") > Number(lastSale, "at") {
			relists++
		}
	}
	bidNote := ""
	if bids > 0 {
		plural := ""
		if bids > 1 {
			plural = "s"
		}
		bidNote = fmt.Sprintf(" with %d open offer%s", bids, plural)
	}
	if lastSale != nil {
		price := displayADA(String(lastSale, "amountLovelace"))
		when := String(lastSale, "ago")
		if relists > 0 && ask != "" {
			times := "once"
			if relists > 1 {
				times = fmt.Sprintf("%d times", relists)
			}
			headline = fmt.Sprintf("Last sold %s for %s. Relisted %s since, with no completed sale on the current %s ask.", when, price, times, ask)
		} else if ask != "" {
			headline = fmt.Sprintf("Last sold %s for %s. Now listed at %s%s.", when, price, ask, bidNote)
		} else {
			headline = fmt.Sprintf("Last sold %s for %s. No live ask.", when, price)
		}
	} else if ask != "" {
		headline = fmt.Sprintf("No recorded sale. Listed at %s%s.", ask, bidNote)
	}
	return Document{"events": events, "headline": headline}
}
