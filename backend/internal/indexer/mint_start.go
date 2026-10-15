package indexer

// Native assets first exist in Mary. Mainnet's last Allegra block is a public
// historical checkpoint, authenticated again by Ogmios before it is used. It
// skips only eras with no mint events, never any token history or a reorg.
// https://docs.cardano.org/about-cardano/evolution/eras-and-phases
// https://ogmios.dev/mini-protocols/local-chain-sync/#points-of-interest
// Test networks started with later eras and retain origin discovery.
func nativeAssetStart(network string) *Block {
	if network != "mainnet" {
		return nil
	}
	return &Block{Height: 5406746, Slot: 23068793, Hash: "69c44ac1dda2ec74646e4223bc804d9126f719b1c245dadc2ad65e8de1b276d7"}
}
