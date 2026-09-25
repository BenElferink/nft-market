use aiken/collection/list
use aiken/crypto.{VerificationKeyHash}
use aggro/bids.{
  Accept, BidDatum, BidKind, BidRedeemer, Cancel, Reject, accept_ok, cancel_ok,
  reject_ok, value_holds_kind,
}
use aggro/fees
use cardano/address.{VerificationKey}
use cardano/script_context.{ScriptContext}
use cardano/transaction.{Input, Output, OutputReference, Transaction}

fn signed_by(self: Transaction, pkh: VerificationKeyHash) -> Bool {
  list.has(self.extra_signatories, pkh)
}

fn inputs_hold(self: Transaction, kind: BidKind) -> Bool {
  list.any(
    self.inputs,
    fn(input: Input) { value_holds_kind(input.output.value, kind) },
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

validator bid(service: VerificationKeyHash) {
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
          inputs_hold(self, kind),
          fees.paid_to_key(self.outputs, service, fees.tx_service_fee),
          fees.paid_to_key(self.outputs, offeror, amount),
        )
      // No seller signature. The NFT input may be a wallet or an Ask UTxO.
      Accept ->
        accept_ok(
          amount,
          fees.paid_to_key(self.outputs, service, fees.sale_service()),
          nft_to_key(self, offeror, kind),
        )
    }
  }

  else(_ctx: ScriptContext) {
    False
  }
}
