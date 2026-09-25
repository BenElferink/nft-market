use aiken/collection/list
use aiken/crypto.{VerificationKeyHash}
use aggro/fees
use cardano/assets.{PolicyId}
use cardano/script_context.{ScriptContext}
use cardano/transaction.{OutputReference, Transaction}

pub type RegistryDatum {
  policy_id: PolicyId,
  owner: VerificationKeyHash,
  royalty_bps: Int,
  metadata_hash: ByteArray,
}

pub type RegistryRedeemer {
  Update
  Transfer { new_owner: VerificationKeyHash }
  Claim
}

validator registry(default_owner: VerificationKeyHash, service: VerificationKeyHash) {
  spend(
    datum: Option<RegistryDatum>,
    redeemer: RegistryRedeemer,
    _own_ref: OutputReference,
    self: Transaction,
  ) {
    expect Some(RegistryDatum { owner, royalty_bps, .. }) = datum
    expect royalty_bps >= 0 && royalty_bps <= 10_000

    let service_ok =
      fees.paid_to_key(self.outputs, service, fees.tx_service_fee)

    when redeemer is {
      Update -> list.has(self.extra_signatories, owner) && service_ok
      Transfer { new_owner } ->
        list.has(self.extra_signatories, owner) && new_owner != owner && service_ok
      Claim ->
        list.has(self.extra_signatories, default_owner) && service_ok
    }
  }

  else(_ctx: ScriptContext) {
    False
  }
}
