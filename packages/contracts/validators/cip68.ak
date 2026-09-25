// Out of product scope. Aggro is buy/sell market only - this validator is compiled, not wired.
use aiken/primitive/bytearray
use aiken/collection/list
use aiken/crypto.{VerificationKeyHash}
use aggro/fees
use cardano/assets.{PolicyId}
use cardano/script_context.{ScriptContext}
use cardano/transaction.{OutputReference, Transaction}

pub const prefix_100: ByteArray = #"000643b0"

pub const prefix_222: ByteArray = #"000de140"

pub type Cip68Metadata {
  metadata: ByteArray,
  version: Int,
}

pub type MintRedeemer {
  Mint { names: List<ByteArray> }
  Burn { names: List<ByteArray> }
  Update
}

fn pair_name(prefix: ByteArray, name: ByteArray) -> ByteArray {
  bytearray.concat(prefix, name)
}

validator cip68(admin: VerificationKeyHash, service: VerificationKeyHash) {
  mint(redeemer: MintRedeemer, _policy_id: PolicyId, self: Transaction) {
    list.has(self.extra_signatories, admin) && fees.paid_to_key(
      self.outputs,
      service,
      fees.tx_service_fee,
    ) && when redeemer is {
      Mint { names } -> list.length(names) > 0
      Burn { names } -> list.length(names) > 0
      Update -> True
    }
  }

  spend(
    datum: Option<Cip68Metadata>,
    redeemer: MintRedeemer,
    _own_ref: OutputReference,
    self: Transaction,
  ) {
    expect Some(_) = datum
    list.has(self.extra_signatories, admin) && fees.paid_to_key(
      self.outputs,
      service,
      fees.tx_service_fee,
    ) && when redeemer is {
      Update -> True
      Burn { names } -> list.length(names) > 0
      Mint { .. } -> False
    }
  }

  else(_ctx: ScriptContext) {
    False
  }
}

test prefixes_are_cip67() {
  prefix_100 == #"000643b0" && prefix_222 == #"000de140"
}

test pair_name_user() {
  pair_name(prefix_222, #"4865726f") == #"000de1404865726f"
}
