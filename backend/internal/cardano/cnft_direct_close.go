package cardano

// CNFTCloseStateForOrder projects original CloseInfo only. Admission rechecks
// the exact source program, original datum and transaction branch.
func CNFTCloseStateForOrder(order *CNFTOrder) *CNFTCloseState {
	if order == nil || order.Direct == nil || order.Direct.Close == nil {
		return nil
	}
	d := order.Direct.Close
	state := &CNFTCloseState{EmergencyKey: d.EmergencyKey, RequiredValue: cnftAuctionWireValue(d.Value)}
	if d.Timeout != nil {
		state.Timeout = d.Timeout.String()
	}
	return state
}
