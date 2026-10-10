use aiken/collection/list
use aiken/crypto.{ScriptHash, VerificationKeyHash}
use aggro/asks.{AskDatum}
use aggro/bids.{
  Accept, BidDatum, BidKind, BidRedeemer, Cancel, Reject, accept_ok, cancel_ok,
  reject_ok, value_holds_kind,
}
use aggro/fees
use cardano/address.{Script, VerificationKey}
use cardano/script_context.{ScriptContext}
use cardano/transaction.{InlineDatum, Input, Output, OutputReference, Transaction}

fn signed_by(self: Transaction, pkh: VerificationKeyHash) -> Bool {
  list.has(self.extra_signatories, pkh)
}

/// Find a matching NFT input whose owner authorized this transaction.
/// Wallet UTxOs identify the owner by payment key; Aggro Ask UTxOs identify
/// the owner in their datum and require that seller's signature.
fn owner_signed(
  self: Transaction,
  kind: BidKind,
  ask_hash: ScriptHash,
) -> Bool {
  list.any(
    self.inputs,
    fn(input: Input) {
      if !value_holds_kind(input.output.value, kind) {
        False
      } else {
        when input.output.address.payment_credential is {
          VerificationKey(hash) -> signed_by(self, hash)
          Script(hash) ->
            if hash != ask_hash {
              False
            } else {
              when input.output.datum is {
                InlineDatum(raw) -> {
                  expect AskDatum { seller, .. } = raw
                  signed_by(self, seller)
                }
                _ -> False
              }
            }
        }
      }
    },
  )
}

fn nft_to_key(
  self: Transaction,
  pkh: VerificationKeyHash,
  kind: BidKind,
) -> Bool {
  list.any(
    self.outputs,
    fn(output: Output) {
      when output.address.payment_credential is {
        VerificationKey(hash) ->
          hash == pkh && value_holds_kind(output.value, kind)
        _ -> False
      }
    },
  )
}

validator bid(service: VerificationKeyHash, ask_hash: ScriptHash) {
  spend(
    datum: Option<BidDatum>,
    redeemer: BidRedeemer,
    _own_ref: OutputReference,
    self: Transaction,
  ) {
    expect Some(BidDatum { offeror, amount, kind }) = datum

    when redeemer is {
      Cancel ->
        cancel_ok(
          signed_by(self, offeror),
          fees.paid_to_key(self.outputs, service, fees.tx_service_fee),
          fees.paid_to_key(self.outputs, offeror, amount),
        )
      Reject ->
        reject_ok(
          kind,
          owner_signed(self, kind, ask_hash),
          fees.paid_to_key(self.outputs, service, fees.tx_service_fee),
          fees.paid_to_key(self.outputs, offeror, amount),
        )
      Accept ->
        accept_ok(
          amount,
          fees.paid_to_key(self.outputs, service, fees.sale_service()),
          nft_to_key(self, offeror, kind),
          owner_signed(self, kind, ask_hash),
        )
    }
  }

  else(_ctx: ScriptContext) {
    False
  }
}
