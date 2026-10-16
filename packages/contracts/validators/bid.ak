use aggro/asks.{AskDatum}
use aggro/assets as aggro_assets
use aggro/bids.{
  Accept, Asset, BidDatum, BidKind, BidRedeemer, Cancel, Collection, Reject,
  accept_ok, cancel_ok, reject_ok, value_holds_kind,
}
use aggro/fees
use aggro/royalty
use aggro/settlement
use aiken/collection/list
use aiken/crypto.{ScriptHash, VerificationKeyHash}
use cardano/address
use cardano/assets.{PolicyId}
use cardano/script_context.{ScriptContext}
use cardano/transaction.{InlineDatum, Input, OutputReference, Transaction}

fn signed_by(self: Transaction, pkh: VerificationKeyHash) -> Bool {
  list.has(self.extra_signatories, pkh)
}

fn own_input(self: Transaction, own_ref: OutputReference) -> Input {
  expect Some(input) = list.find(
    self.inputs,
    fn(input: Input) { input.output_reference == own_ref },
  )
  input
}

fn policy_of(kind: BidKind) -> PolicyId {
  when kind is {
    Asset { policy_id, .. } -> policy_id
    Collection { policy_id } -> policy_id
  }
}

fn stake_key(input: Input) -> Option<VerificationKeyHash> {
  when input.output.address.stake_credential is {
    Some(address.Inline(address.VerificationKey(stake))) -> Some(stake)
    _ -> None
  }
}

fn authorizes(
  input: Input,
  kind: BidKind,
  ask_hash: ScriptHash,
  self: Transaction,
) -> Bool {
  if !value_holds_kind(input.output.value, kind) {
    False
  } else {
    when input.output.address.payment_credential is {
      address.VerificationKey(hash) -> signed_by(self, hash)
      address.Script(hash) ->
        if hash != ask_hash {
          False
        } else {
          when input.output.datum is {
            InlineDatum(raw) ->
              if raw is ask: AskDatum {
                signed_by(self, ask.seller)
              } else {
                False
              }
            _ -> False
          }
        }
    }
  }
}

fn sole_name(input: Input, policy: PolicyId) -> Option<ByteArray> {
  let names = list.filter_map(
    assets.flatten(assets.without_lovelace(input.output.value)),
    fn(row) {
      let (row_policy, row_name, qty) = row
      if row_policy == policy {
        Some((row_name, qty))
      } else {
        None
      }
    },
  )
  when names is {
    [(name, 1)] -> Some(name)
    _ -> None
  }
}

/// Owner payment key, asset name, and stake. Collection fills are pinned to
/// the one NFT on the authorizing input.
fn authorized_nft(
  self: Transaction,
  kind: BidKind,
  ask_hash: ScriptHash,
) -> Option<(VerificationKeyHash, ByteArray, Option<VerificationKeyHash>)> {
  let matched = list.filter(
    self.inputs,
    fn(input: Input) { authorizes(input, kind, ask_hash, self) },
  )
  when matched is {
    [input] -> {
      let policy = policy_of(kind)
      when sole_name(input, policy) is {
        None -> None
        Some(name) ->
          when kind is {
            Asset { asset_name, .. } ->
              if name == asset_name {
                Some(owner_parts(input, ask_hash, name))
              } else {
                None
              }
            Collection { .. } ->
              if aggro_assets.nft_name_ok(name) {
                Some(owner_parts(input, ask_hash, name))
              } else {
                None
              }
          }
      }
    }
    _ -> None
  }
}

fn owner_parts(
  input: Input,
  ask_hash: ScriptHash,
  name: ByteArray,
) -> (VerificationKeyHash, ByteArray, Option<VerificationKeyHash>) {
  when input.output.address.payment_credential is {
    address.VerificationKey(hash) -> (hash, name, stake_key(input))
    address.Script(hash) ->
      if hash == ask_hash {
        when input.output.datum is {
          InlineDatum(raw) ->
            if raw is ask: AskDatum {
              (ask.seller, name, ask.stake)
            } else {
              (seller_placeholder(input), name, None)
            }
          _ -> (seller_placeholder(input), name, None)
        }
      } else {
        (seller_placeholder(input), name, None)
      }
  }
}

/// Unreachable when `authorizes` already checked the datum. Keeps the branch total.
fn seller_placeholder(input: Input) -> VerificationKeyHash {
  expect address.VerificationKey(hash) = input.output.address.payment_credential
  hash
}

validator bid(
  service: VerificationKeyHash,
  fee_authorization: VerificationKeyHash,
  ask_hash: ScriptHash,
  registry_hash: ScriptHash,
) {
  spend(
    datum: Option<BidDatum>,
    redeemer: BidRedeemer,
    own_ref: OutputReference,
    self: Transaction,
  ) {
    expect Some(BidDatum { offeror, amount, kind, stake }) = datum
    let spent = own_input(self, own_ref)
    let locked = assets.lovelace_of(spent.output.value)
    let service_ok = fees.service_authorized(self, service, fee_authorization)
    let refunded = settlement.refunded_in_full(
      self.outputs,
      own_ref,
      offeror,
      stake,
      spent.output.value,
    )

    when redeemer is {
      Cancel -> cancel_ok(signed_by(self, offeror), service_ok, refunded)
      Reject ->
        reject_ok(
          kind,
          when authorized_nft(self, kind, ask_hash) is {
            Some(_) -> True
            None -> False
          },
          service_ok,
          refunded,
        )
      Accept ->
        when authorized_nft(self, kind, ask_hash) is {
          None -> False
          Some((owner, asset_name, owner_stake)) -> {
            expect Some(record) = royalty.registry_for(
              self,
              registry_hash,
              policy_of(kind),
            )
            let holder_gets = fees.seller_proceeds(amount, record.royalty_bps)
            let royalty = fees.royalty_amount(amount, record.royalty_bps)
            accept_ok(
              amount,
              locked,
              fees.service_authorized(self, service, fee_authorization),
              settlement.nft_with_tag(
                self.outputs,
                own_ref,
                offeror,
                stake,
                policy_of(kind),
                asset_name,
                1,
              ),
              settlement.paid_with_tag(
                self.outputs,
                own_ref,
                settlement.Owner,
                owner,
                owner_stake,
                holder_gets,
              ) && if royalty > 0 {
                settlement.paid_with_tag(
                  self.outputs,
                  own_ref,
                  settlement.Royalty,
                  record.owner,
                  record.owner_stake,
                  royalty,
                )
              } else {
                True
              },
              True,
            ) && assets.quantity_of(self.mint, policy_of(kind), asset_name) == 0 && list.foldl(
              self.inputs,
              0,
              fn(input, total) {
                total + assets.quantity_of(
                  input.output.value,
                  policy_of(kind),
                  asset_name,
                )
              },
            ) == 1 && fees.sale_ok(amount, record.royalty_bps) && list.is_empty(
              assets.flatten(assets.without_lovelace(spent.output.value)),
            )
          }
        }
    }
  }

  else(_ctx: ScriptContext) {
    False
  }
}
