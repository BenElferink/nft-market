package cardano

type MarketAuctionHighest struct {
	OwnerKeyHash   string `json:"ownerKeyHash"`
	AmountLovelace string `json:"amountLovelace"`
	BidTimeMS      string `json:"bidTimeMs"`
}
type MarketAuctionState struct {
	DeadlineMS        string                `json:"deadlineMs"`
	BatcherDeadlineMS string                `json:"batcherDeadlineMs"`
	ReserveLovelace   string                `json:"reserveLovelace"`
	Highest           *MarketAuctionHighest `json:"highest,omitempty"`
	EmergencyKeyHash  string                `json:"emergencyKeyHash,omitempty"`
	AdvertisedValue   MarketOrderValue      `json:"advertisedValue"`
}
type MarketAuctionBid struct {
	UnlockingValidatorHash string           `json:"unlockingValidatorHash"`
	WitnessPolicy          string           `json:"witnessPolicy"`
	ValidFromMS            string           `json:"validFromMs"`
	ValidToMS              string           `json:"validToMs"`
	WantedValue            MarketOrderValue `json:"wantedValue"`
}
