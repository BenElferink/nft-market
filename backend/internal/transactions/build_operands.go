package transactions

import "errors"

// Every optional operand belongs to a specific reviewed operation. Reject
// unrelated fields before dispatch so no adapter can silently ignore intent.
func validateBuildOperands(b *Build) error {
	if b == nil {
		return errors.New("missing market operation")
	}
	if b.Action == "migrate" && (b.Listing == nil || len(b.Listings) > 0 || b.Offer != nil) {
		return errors.New("migration requires exactly one source listing without offer or batch operands")
	}
	if b.JPGCancelSource != nil && (b.Action != "cancel-offer" || b.Offer == nil || b.Offer.Venue != "jpg-v2" || b.Offer.MarketProfile != "jpg-v2-swap" || b.JPGCancelSource.Profile != "jpg-v2-swap" || b.Listing != nil || len(b.Listings) > 0 || len(b.Offers) > 0 || b.SourceOrder != nil || b.CNFTAction != "") {
		return errors.New("JPG owner cancellation source requires one exact existing offer without other source operands")
	}
	if b.SourceOrder != nil && (b.Action != "accept-offer" || b.Offer == nil || b.Offer.Venue != "tokenriot" || b.Listing != nil || len(b.Listings) > 0 || b.AssetUnit != "" || len(b.SelectedPayments) > 0 || b.SelectedReceives != nil) {
		return errors.New("raw protocol peer requires an explicit Token Riot bound offer with no NFT or partial selection")
	}
	if b.Action == "redeem-activity" {
		return cnftExchangeBuild(b)
	}
	if len(b.Escrows) > 0 || b.ExchangeCounter != nil {
		return errors.New("Activity escrow operands require explicit redemption")
	}
	if len(b.Offers) > 0 && (b.Action != "cancel-offer" || b.Offer == nil || b.Listing != nil || len(b.Listings) > 0 || b.CNFTAction != "" || len(b.Offers) < 2 || len(b.Offers) > 16 || b.Offers[0].UTxO != b.Offer.UTxO) {
		return errors.New("CNFT escrow cancellation batch has unrelated or invalid operands")
	}
	if b.CNFTAction != "" && (b.CNFTAction != "close" && b.CNFTAction != "emergency-close" || b.Action != "unlist" && b.Action != "cancel-offer") {
		return errors.New("CNFT close operands require an explicit source exit")
	}
	if b.Action != "settle-auction" && (b.Auction != nil || b.AuctionAction != "" || len(b.Bids) > 0) {
		return errors.New("auction operands require auction settlement")
	}
	if b.MigrationOrder != nil && (b.Action != "migrate" || len(b.Items) == 0) {
		return errors.New("migration allocation requires explicit new Aggro listings")
	}
	if len(b.Items) > 0 && b.Action != "list" && b.Action != "migrate" {
		return errors.New("listing items do not belong to this operation")
	}
	if (len(b.SelectedPayments) > 0 || b.SelectedReceives != nil) && b.Action != "buy" && b.Action != "accept-offer" {
		return errors.New("Value selections require a trade operation")
	}
	if b.SelectedPaymentUnit != "" && b.Action != "buy" {
		return errors.New("payment token selection requires a purchase")
	}
	if b.AssetUnit != "" && b.Action != "accept-offer" && b.Action != "reject-offer" {
		return errors.New("offer target selection requires acceptance or rejection")
	}
	if b.NewPrice != "" && b.Action != "update-price" {
		return errors.New("new price requires a price update")
	}
	if (b.Amount != "" || b.Target != nil || b.Offeror != "") && b.Action != "offer" {
		return errors.New("new offer operands require Aggro offer creation")
	}
	return nil
}
