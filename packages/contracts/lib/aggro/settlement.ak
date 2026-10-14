use aiken/collection/list
use aiken/crypto.{Blake2b_256, Hash, VerificationKeyHash}
use cardano/address
use cardano/assets.{AssetName, PolicyId, Value}
use cardano/transaction.{InlineDatum, Output, OutputReference, Transaction}

/// Which payment this output settles. One output has one role, so a seller
/// payment cannot also count as the royalty.
pub type PayRole {
  Seller
  Royalty
  Refund
  Nft
  Owner
  Service
}

/// Binds an output to the spent outref. A second script input has a different
/// outref, so it cannot reuse this output.
pub type PayTag {
  tx_hash: Hash<Blake2b_256, Transaction>,
  output_index: Int,
  role: PayRole,
}

pub fn expected_address(
  pkh: VerificationKeyHash,
  stake: Option<VerificationKeyHash>,
) -> address.Address {
  let payment = address.from_verification_key(pkh)
  when stake is {
    None -> payment
    Some(stake_key) -> address.with_delegation_key(payment, stake_key)
  }
}

fn tagged(output: Output, own_ref: OutputReference, role: PayRole) -> Bool {
  when output.datum is {
    InlineDatum(raw) ->
      if raw is tag: PayTag {
        tag.tx_hash == own_ref.transaction_id && tag.output_index == own_ref.output_index && tag.role == role
      } else {
        False
      }
    _ -> False
  }
}

fn role_outputs(
  outputs: List<Output>,
  own_ref: OutputReference,
  role: PayRole,
) -> List<Output> {
  list.filter(outputs, fn(output) { tagged(output, own_ref, role) })
}

/// Exactly one output may carry this role for the spent outref. A second tag
/// cannot split assets away from the payment.
pub fn paid_with_tag(
  outputs: List<Output>,
  own_ref: OutputReference,
  role: PayRole,
  pkh: VerificationKeyHash,
  stake: Option<VerificationKeyHash>,
  min_lovelace: Int,
) -> Bool {
  when role_outputs(outputs, own_ref, role) is {
    [output] ->
      output.address == expected_address(pkh, stake) && assets.lovelace_of(
        output.value,
      ) >= min_lovelace
    _ -> False
  }
}

/// The service parameter fixes its payment key; its base-address stake is
/// deployment configuration. Either stake form is controlled by that key.
pub fn service_with_tag(
  outputs: List<Output>,
  own_ref: OutputReference,
  pkh: VerificationKeyHash,
  min_lovelace: Int,
) -> Bool {
  when role_outputs(outputs, own_ref, Service) is {
    [output] ->
      output.address.payment_credential == address.VerificationKey(pkh) && assets.lovelace_of(
        output.value,
      ) >= min_lovelace
    _ -> False
  }
}

pub fn nft_with_tag(
  outputs: List<Output>,
  own_ref: OutputReference,
  buyer: VerificationKeyHash,
  stake: Option<VerificationKeyHash>,
  policy: PolicyId,
  name: AssetName,
  quantity: Int,
) -> Bool {
  when role_outputs(outputs, own_ref, Nft) is {
    [output] ->
      output.address == expected_address(buyer, stake) && assets.quantity_of(
        output.value,
        policy,
        name,
      ) == quantity
    _ -> False
  }
}

/// Native assets on the spent output, other than the listed unit, must sit on
/// the single seller payment. The ask validator adds the locked lovelace to
/// that payment's minimum, so the listing deposit returns to the seller.
pub fn extras_on_seller(
  outputs: List<Output>,
  own_ref: OutputReference,
  input: Value,
  policy: PolicyId,
  name: AssetName,
) -> Bool {
  when role_outputs(outputs, own_ref, Seller) is {
    [output] ->
      list.all(
        assets.flatten(assets.without_lovelace(input)),
        fn(row) {
          let (row_policy, row_name, qty) = row
          if row_policy == policy && row_name == name {
            True
          } else {
            assets.quantity_of(output.value, row_policy, row_name) >= qty
          }
        },
      )
    _ -> False
  }
}

/// Cancel and Reject return the whole bid UTxO, not only the datum amount.
pub fn refunded_in_full(
  outputs: List<Output>,
  own_ref: OutputReference,
  pkh: VerificationKeyHash,
  stake: Option<VerificationKeyHash>,
  input: Value,
) -> Bool {
  when role_outputs(outputs, own_ref, Refund) is {
    [output] ->
      output.address == expected_address(pkh, stake) && assets.lovelace_of(
        output.value,
      ) >= assets.lovelace_of(input) && list.all(
        assets.flatten(assets.without_lovelace(input)),
        fn(row) {
          let (row_policy, row_name, qty) = row
          assets.quantity_of(output.value, row_policy, row_name) >= qty
        },
      )
    _ -> False
  }
}

fn sample_ref() -> OutputReference {
  OutputReference {
    transaction_id: #"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    output_index: 0,
  }
}

fn seller_key() -> VerificationKeyHash {
  #"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
}

test tag_rejects_a_different_outref() {
  let own = sample_ref()
  let other = OutputReference {
    transaction_id: own.transaction_id,
    output_index: 1,
  }
  let output = Output {
    address: expected_address(seller_key(), None),
    value: assets.from_lovelace(50_000_000),
    datum: InlineDatum(
      PayTag { tx_hash: own.transaction_id, output_index: 0, role: Seller },
    ),
    reference_script: None,
  }
  paid_with_tag([output], own, Seller, seller_key(), None, 50_000_000) && !paid_with_tag(
    [output],
    other,
    Seller,
    seller_key(),
    None,
    50_000_000,
  )
}

test seller_tag_is_not_a_royalty_tag() {
  let own = sample_ref()
  let output = Output {
    address: expected_address(seller_key(), None),
    value: assets.from_lovelace(100_000_000),
    datum: InlineDatum(
      PayTag { tx_hash: own.transaction_id, output_index: 0, role: Seller },
    ),
    reference_script: None,
  }
  paid_with_tag([output], own, Seller, seller_key(), None, 80_000_000) && !paid_with_tag(
    [output],
    own,
    Royalty,
    seller_key(),
    None,
    20_000_000,
  )
}

test a_second_seller_tag_cannot_split_the_payment() {
  let own = sample_ref()
  let output = Output {
    address: expected_address(seller_key(), None),
    value: assets.from_lovelace(50_000_000),
    datum: InlineDatum(
      PayTag { tx_hash: own.transaction_id, output_index: 0, role: Seller },
    ),
    reference_script: None,
  }
  paid_with_tag([output], own, Seller, seller_key(), None, 50_000_000) && !paid_with_tag(
    [output, output],
    own,
    Seller,
    seller_key(),
    None,
    50_000_000,
  )
}
