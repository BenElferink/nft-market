use aiken/collection/list
use aiken/crypto.{VerificationKeyHash}
use cardano/address.{VerificationKey, from_verification_key}
use cardano/assets
use cardano/transaction.{InlineDatum, NoDatum, Output}

pub const lovelace_per_ada: Int = 1_000_000

/// On-chain minimum for the whole transaction. One service output of at least
/// this amount satisfies every Aggro script in the tx. Bulk txs pay more
/// off-chain; that extra is not split per script.
pub const tx_service_fee: Int = 2_000_000

pub fn royalty_amount(price: Int, royalty_bps: Int) -> Int {
  price * royalty_bps / 10_000
}

/// ADA paid to the service address on a sale: the 2 ADA on-chain minimum.
pub fn sale_service() -> Int {
  tx_service_fee
}

pub fn seller_proceeds(price: Int, royalty_bps: Int) -> Int {
  price - royalty_amount(price, royalty_bps)
}

/// Buy is only valid when the seller still receives a positive ADA output.
pub fn sale_ok(price: Int, royalty_bps: Int) -> Bool {
  price > 0
    && royalty_bps >= 0
    && royalty_bps <= 10_000
    && seller_proceeds(price, royalty_bps) > 0
}

pub fn paid_to_key(
  outputs: List<Output>,
  pkh: VerificationKeyHash,
  min_lovelace: Int,
) -> Bool {
  list.any(
    outputs,
    fn(output) {
      when output.address.payment_credential is {
        VerificationKey(hash) ->
          hash == pkh && ( output.value |> assets.lovelace_of ) >= min_lovelace
        _ -> False
      }
    },
  )
}

/// The protocol fee is an untagged output. A seller or royalty payment to the
/// same key cannot stand in for it.
pub fn service_paid(outputs: List<Output>, pkh: VerificationKeyHash) -> Bool {
  list.any(
    outputs,
    fn(output) {
      when output.address.payment_credential is {
        VerificationKey(hash) ->
          when output.datum is {
            NoDatum ->
              hash == pkh && assets.lovelace_of(output.value) >= tx_service_fee
            _ -> False
          }
        _ -> False
      }
    },
  )
}

test sale_service_is_two_ada() {
  sale_service() == 2_000_000
}

test seller_proceeds_are_price_minus_royalty() {
  seller_proceeds(200_000_000, 0) == 200_000_000
}

test royalty_five_percent() {
  royalty_amount(100_000_000, 500) == 5_000_000
}

test alpha_88_ada_five_percent_split() {
  let price = 88_000_000
  let royalty = royalty_amount(price, 500)
  let seller = seller_proceeds(price, 500)
  royalty == 4_400_000
    && seller == 83_600_000
    && seller + royalty == price
    && sale_service() == tx_service_fee
}

test sale_conservation_200_ada_five_percent() {
  let price = 200_000_000
  seller_proceeds(price, 500) + royalty_amount(price, 500) == price
}

test sale_ok_rejects_when_the_seller_would_get_nothing() {
  sale_ok(200_000_000, 500)
    && sale_ok(1_000_000, 0)
    && !sale_ok(0, 0)
    && !sale_ok(100_000_000, 10_000)
    && !sale_ok(50_000_000, -1)
    && !sale_ok(50_000_000, 10_001)
}

test sale_ok_allows_zero_or_missing_royalty() {
  sale_ok(88_000_000, 0) && sale_ok(200_000_000, 0)
}

test royalty_zero_skips_a_zero_output() {
  royalty_amount(88_000_000, 0) == 0
}

test service_fee_requires_an_untagged_output() {
  let key: VerificationKeyHash =
    #"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
  let bare =
    Output {
      address: from_verification_key(key),
      value: assets.from_lovelace(tx_service_fee),
      datum: NoDatum,
      reference_script: None,
    }
  let tagged =
    Output {
      address: from_verification_key(key),
      value: assets.from_lovelace(tx_service_fee),
      datum: InlineDatum(0),
      reference_script: None,
    }
  service_paid([bare], key) && !service_paid([tagged], key) && service_paid(
    [bare, tagged],
    key,
  )
}
