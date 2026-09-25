use cardano/assets.{PolicyId}
use cardano/assets

/// Cardano native-asset kinds from quantity: 1 NFT, >1 token, 0 burned.
pub fn is_nft(quantity: Int) -> Bool {
  quantity == 1
}

pub fn is_token(quantity: Int) -> Bool {
  quantity > 1
}

pub fn is_burned(quantity: Int) -> Bool {
  quantity <= 0
}

/// Asks may lock an NFT or a fungible token. Burned qty 0 cannot sell.
pub fn ask_qty_ok(quantity: Int) -> Bool {
  quantity > 0
}

/// Aggro bids fill only with an NFT (qty 1). Tokens cannot fill a bid.
pub fn bid_fill_qty_ok(quantity: Int) -> Bool {
  is_nft(quantity)
}

fn sample_policy() -> PolicyId {
  #"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
}

fn alpha_name() -> ByteArray {
  #"416c706861"
}

test quantity_1_is_nft_greater_is_token_zero_is_burned() {
  is_nft(1) && is_token(50) && is_burned(0) && is_burned(-1) && !is_nft(0) && !is_token(
    1,
  )
}

test ask_allows_nft_and_token_but_not_burned() {
  ask_qty_ok(1) && ask_qty_ok(1000) && !ask_qty_ok(0)
}

test bid_fill_requires_an_nft() {
  bid_fill_qty_ok(1) && !bid_fill_qty_ok(2) && !bid_fill_qty_ok(0)
}

test value_quantity_matches_kind() {
  let nft =
    assets.from_lovelace(2_000_000)
      |> assets.add(sample_policy(), alpha_name(), 1)
  let token =
    assets.from_lovelace(2_000_000)
      |> assets.add(sample_policy(), alpha_name(), 50)
  let burned = assets.from_lovelace(2_000_000)
  ask_qty_ok(assets.quantity_of(nft, sample_policy(), alpha_name()))
    && ask_qty_ok(assets.quantity_of(token, sample_policy(), alpha_name()))
    && !ask_qty_ok(assets.quantity_of(burned, sample_policy(), alpha_name()))
    && bid_fill_qty_ok(assets.quantity_of(nft, sample_policy(), alpha_name()))
    && !bid_fill_qty_ok(assets.quantity_of(token, sample_policy(), alpha_name()))
}
