use aggro/settlement
use aiken/collection/list
use aiken/crypto.{VerificationKeyHash}
use cardano/address.{VerificationKey, from_verification_key}
use cardano/assets
use cardano/transaction.{
  InlineDatum, NoDatum, Output, OutputReference, Transaction,
}

pub const lovelace_per_ada: Int = 1_000_000

/// Ordinary transaction-wide floor; only the pinned authorization key can waive it.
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
  price > 0 && royalty_bps >= 0 && royalty_bps <= 10_000 && seller_proceeds(
    price,
    royalty_bps,
  ) > 0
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

/// One transaction-wide marker may cover all Aggro spends, while distinct
/// settlement tags keep seller, refund, owner, and royalty payments separate.
pub fn service_paid(
  outputs: List<Output>,
  pkh: VerificationKeyHash,
  _own_ref: OutputReference,
) -> Bool {
  settlement.service_with_tag(outputs, pkh, tx_service_fee)
}

/// Only the separately pinned authorization key can waive the universal floor.
/// The authorizer attests the exact off-chain quote; settlement checks stay independent.
pub fn service_authorized(
  self: Transaction,
  pkh: VerificationKeyHash,
  authorization: VerificationKeyHash,
) -> Bool {
  let authorized = list.has(self.extra_signatories, authorization)
  let markers = list.filter(
    self.outputs,
    fn(output) {
      when output.datum is {
        InlineDatum(raw) -> raw == settlement.service_tag()
        _ -> False
      }
    },
  )
  when markers is {
    [] -> authorized
    [output] ->
      output.address == from_verification_key(pkh) && list.is_empty(
        assets.flatten(assets.without_lovelace(output.value)),
      ) && assets.lovelace_of(output.value) >= if authorized {
        1_000_000
      } else {
        tx_service_fee
      }
    _ -> False
  }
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
  royalty == 4_400_000 && seller == 83_600_000 && seller + royalty == price && sale_service() == tx_service_fee
}

test sale_conservation_200_ada_five_percent() {
  let price = 200_000_000
  seller_proceeds(price, 500) + royalty_amount(price, 500) == price
}

test sale_ok_rejects_when_the_seller_would_get_nothing() {
  sale_ok(200_000_000, 500) && sale_ok(1_000_000, 0) && !sale_ok(0, 0) && !sale_ok(
    100_000_000,
    10_000,
  ) && !sale_ok(50_000_000, -1) && !sale_ok(50_000_000, 10_001)
}

test sale_ok_allows_zero_or_missing_royalty() {
  sale_ok(88_000_000, 0) && sale_ok(200_000_000, 0)
}

test royalty_zero_skips_a_zero_output() {
  royalty_amount(88_000_000, 0) == 0
}

test service_fee_is_unique_and_shared_across_spent_outrefs() {
  let key: VerificationKeyHash = #"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
  let own = OutputReference {
    transaction_id: #"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    output_index: 0,
  }
  let other = OutputReference { ..own, output_index: 1 }
  let tagged = Output {
    address: from_verification_key(key),
    value: assets.from_lovelace(tx_service_fee),
    datum: InlineDatum(settlement.service_tag()),
    reference_script: None,
  }
  let bare = Output { ..tagged, datum: NoDatum }
  service_paid([tagged], key, own) && service_paid([tagged], key, other) && !service_paid(
    [tagged, tagged],
    key,
    own,
  ) && !service_paid([bare], key, own)
}

test service_fee_rejects_legacy_roles_wrong_key_underpayment_and_duplicate_markers() {
  let key: VerificationKeyHash = #"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
  let wrong: VerificationKeyHash = #"cccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
  let own = OutputReference {
    transaction_id: #"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    output_index: 0,
  }
  let tagged = Output {
    address: from_verification_key(key),
    value: assets.from_lovelace(tx_service_fee),
    datum: InlineDatum(settlement.service_tag()),
    reference_script: None,
  }
  let legacy = Output {
    ..tagged,
    datum: InlineDatum(
      settlement.PayTag { spent: own, role: settlement.Service },
    ),
  }
  let underpaid = Output {
    ..tagged,
    value: assets.from_lovelace(tx_service_fee - 1),
  }
  let wrong_output = Output { ..tagged, address: from_verification_key(wrong) }
  !service_paid([legacy], key, own) && !service_paid([underpaid], key, own) && !service_paid(
    [wrong_output],
    key,
    own,
  ) && !service_paid([tagged, wrong_output], key, own)
}
