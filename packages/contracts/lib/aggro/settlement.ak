use aiken/builtin
use aiken/collection/list
use aiken/crypto.{VerificationKeyHash}
use cardano/address
use cardano/assets.{AssetName, PolicyId, Value}
use cardano/transaction.{InlineDatum, Output, OutputReference}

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
  spent: OutputReference,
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

fn role_outputs(
  outputs: List<Output>,
  own_ref: OutputReference,
  role: PayRole,
) -> List<Output> {
  // Build the expected complete datum once for this role, outside the scan.
  let tag: Data = PayTag { spent: own_ref, role }
  list.filter(
    outputs,
    fn(output) {
      when output.datum is {
        InlineDatum(raw) -> raw == tag
        _ -> False
      }
    },
  )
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
/// One transaction-wide service marker is distinct from every spent-input tag.
/// It is constructor 2 with no fields and must occur exactly once.
pub fn service_tag() -> Data {
  builtin.constr_data(2, [])
}

pub fn service_with_tag(
  outputs: List<Output>,
  pkh: VerificationKeyHash,
  min_lovelace: Int,
) -> Bool {
  let tag = service_tag()
  when
    list.filter(
      outputs,
      fn(output) {
        when output.datum is {
          InlineDatum(raw) -> raw == tag
          _ -> False
        }
      },
    )
  is {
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

type SaleOutputs {
  seller: List<Output>,
  royalty: List<Output>,
  nft: List<Output>,
  service: List<Output>,
}

/// Classify this input's outputs once. Each required role must remain unique;
/// collecting rather than taking the first match rejects split/duplicate tags.
pub fn sale_with_tags(
  outputs: List<Output>,
  own_ref: OutputReference,
  seller: VerificationKeyHash,
  seller_stake: Option<VerificationKeyHash>,
  seller_minimum: Int,
  royalty_owner: VerificationKeyHash,
  royalty_stake: Option<VerificationKeyHash>,
  royalty_minimum: Int,
  buyer: VerificationKeyHash,
  buyer_stake: Option<VerificationKeyHash>,
  policy: PolicyId,
  name: AssetName,
  quantity: Int,
  input: Value,
  service: VerificationKeyHash,
  service_minimum: Int,
) -> Bool {
  let expected_ref: Data = own_ref
  let service_marker = service_tag()
  let selected = list.foldl(
    outputs,
    SaleOutputs { seller: [], royalty: [], nft: [], service: [] },
    fn(output, result) {
      when output.datum is {
        InlineDatum(raw) ->
          if raw == service_marker {
            SaleOutputs { ..result, service: [output, ..result.service] }
          } else {
            builtin.choose_data(
              raw,
              {
                let Pair(constructor, fields) = builtin.un_constr_data(raw)
                if constructor == 0 {
                  when fields is {
                    [reference, ..rest] ->
                      if reference == expected_ref {
                        when rest is {
                          [role] ->
                            builtin.choose_data(
                              role,
                              {
                                let Pair(role_index, role_fields) = builtin.un_constr_data(
                                  role,
                                )
                                if list.is_empty(role_fields) {
                                  when role_index is {
                                    0 ->
                                      SaleOutputs {
                                        ..result,
                                        seller: [output, ..result.seller],
                                      }
                                    1 ->
                                      SaleOutputs {
                                        ..result,
                                        royalty: [output, ..result.royalty],
                                      }
                                    3 ->
                                      SaleOutputs {
                                        ..result,
                                        nft: [output, ..result.nft],
                                      }
                                    _ -> result
                                  }
                                } else {
                                  result
                                }
                              },
                              result,
                              result,
                              result,
                              result,
                            )
                          _ -> result
                        }
                      } else {
                        result
                      }
                    _ -> result
                  }
                } else {
                  result
                }
              },
              result,
              result,
              result,
              result,
            )
          }
        _ -> result
      }
    },
  )
  let service_ok = when selected.service is {
    [] -> service_minimum == 0
    [fee] ->
      fee.address == address.from_verification_key(service) && assets.lovelace_of(
        fee.value,
      ) >= if service_minimum == 0 {
        1_000_000
      } else {
        service_minimum
      }
    _ -> False
  }
  when (selected.seller, selected.nft) is {
    ([paid], [delivered]) -> and {
        paid.address == expected_address(seller, seller_stake),
        assets.lovelace_of(paid.value) >= seller_minimum,
        delivered.address == expected_address(buyer, buyer_stake),
        assets.quantity_of(delivered.value, policy, name) == quantity,
        service_ok,
        if royalty_minimum > 0 {
          when selected.royalty is {
            [royalty] ->
              royalty.address == expected_address(royalty_owner, royalty_stake) && assets.lovelace_of(
                royalty.value,
              ) >= royalty_minimum
            _ -> False
          }
        } else {
          True
        },
        list.all(
          assets.flatten(assets.without_lovelace(input)),
          fn(row) {
            let (row_policy, row_name, qty) = row
            row_policy == policy && row_name == name || assets.quantity_of(
              paid.value,
              row_policy,
              row_name,
            ) >= qty
          },
        ),
      }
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
    datum: InlineDatum(PayTag { spent: own, role: Seller }),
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
    datum: InlineDatum(PayTag { spent: own, role: Seller }),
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
    datum: InlineDatum(PayTag { spent: own, role: Seller }),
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
