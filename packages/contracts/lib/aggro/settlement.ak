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

pub fn paid_with_tag(
  outputs: List<Output>,
  own_ref: OutputReference,
  role: PayRole,
  pkh: VerificationKeyHash,
  stake: Option<VerificationKeyHash>,
  min_lovelace: Int,
) -> Bool {
  let expected = expected_address(pkh, stake)
  list.any(
    outputs,
    fn(output) {
      output.address == expected && assets.lovelace_of(output.value) >= min_lovelace && tagged(
        output,
        own_ref,
        role,
      )
    },
  )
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
  let expected = expected_address(buyer, stake)
  list.any(
    outputs,
    fn(output) {
      output.address == expected && tagged(output, own_ref, Nft) && assets.quantity_of(
        output.value,
        policy,
        name,
      ) == quantity
    },
  )
}

/// Native assets on the spent output, other than the listed unit, must sit on
/// the seller payment. Lovelace stays with the sale split.
pub fn extras_on_seller(
  outputs: List<Output>,
  own_ref: OutputReference,
  input: Value,
  policy: PolicyId,
  name: AssetName,
) -> Bool {
  let seller =
    list.find(
      outputs,
      fn(output) { tagged(output, own_ref, Seller) },
    )
  when seller is {
    None -> False
    Some(output) ->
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
  let other =
    OutputReference { transaction_id: own.transaction_id, output_index: 1 }
  let output =
    Output {
      address: expected_address(seller_key(), None),
      value: assets.from_lovelace(50_000_000),
      datum: InlineDatum(
        PayTag {
          tx_hash: own.transaction_id,
          output_index: 0,
          role: Seller,
        },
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
  let output =
    Output {
      address: expected_address(seller_key(), None),
      value: assets.from_lovelace(100_000_000),
      datum: InlineDatum(
        PayTag {
          tx_hash: own.transaction_id,
          output_index: 0,
          role: Seller,
        },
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
