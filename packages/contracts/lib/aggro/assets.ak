use aiken/primitive/bytearray
use cardano/assets.{PolicyId}

/// CIP-68 reference and fungible labels cannot satisfy NFT offers even when
/// their current output happens to contain a single token.
pub fn nft_name_ok(name: ByteArray) -> Bool {
  !bytearray.starts_with(name, #"000643b0") && !bytearray.starts_with(
    name,
    #"0014df10",
  ) && !bytearray.starts_with(name, #"001bc280")
}

test nft_names_exclude_reference_and_fungible_labels() {
  nft_name_ok(#"000de14001") && nft_name_ok(#"416c706861") && !nft_name_ok(
    #"000643b001",
  ) && !nft_name_ok(#"0014df1001") && !nft_name_ok(#"001bc28001")
}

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
  let nft = assets.from_lovelace(2_000_000)
    |> assets.add(sample_policy(), alpha_name(), 1)
  let token = assets.from_lovelace(2_000_000)
    |> assets.add(sample_policy(), alpha_name(), 50)
  let burned = assets.from_lovelace(2_000_000)
  ask_qty_ok(assets.quantity_of(nft, sample_policy(), alpha_name())) && ask_qty_ok(
    assets.quantity_of(token, sample_policy(), alpha_name()),
  ) && !ask_qty_ok(assets.quantity_of(burned, sample_policy(), alpha_name())) && bid_fill_qty_ok(
    assets.quantity_of(nft, sample_policy(), alpha_name()),
  ) && !bid_fill_qty_ok(
    assets.quantity_of(token, sample_policy(), alpha_name()),
  )
}
