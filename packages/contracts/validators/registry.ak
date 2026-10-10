use aiken/collection/list
use aiken/crypto.{VerificationKeyHash}
use aggro/fees
use aggro/royalty.{RegistryDatum, bps_ok, collection_name}
use cardano/address
use cardano/assets.{PolicyId}
use cardano/assets
use cardano/script_context.{ScriptContext}
use cardano/transaction.{InlineDatum, OutputReference, Transaction}

pub type RegistryRedeemer {
  Update { royalty_bps: Int, metadata_hash: ByteArray }
  Transfer { new_owner: VerificationKeyHash }
  Claim { new_owner: VerificationKeyHash }
}

pub type RegistryMintRedeemer {
  Publish {
    collection: PolicyId,
    royalty_bps: Int,
    metadata_hash: ByteArray,
  }
}

fn signed_by(self: Transaction, pkh: VerificationKeyHash) -> Bool {
  list.has(self.extra_signatories, pkh)
}

fn continuing(
  self: Transaction,
  registry: PolicyId,
  collection: PolicyId,
  next: RegistryDatum,
) -> Bool {
  let matches =
    list.filter(
      self.outputs,
      fn(output) {
        when output.address.payment_credential is {
          address.Script(hash) ->
            hash == registry && assets.quantity_of(
              output.value,
              registry,
              collection_name(collection),
            ) == 1             && when output.datum is {
              InlineDatum(raw) ->
                if raw is datum: RegistryDatum {
                  datum.policy_id == next.policy_id && datum.owner == next.owner && datum.royalty_bps == next.royalty_bps && datum.metadata_hash == next.metadata_hash
                } else {
                  False
                }
              _ -> False
            }
          _ -> False
        }
      },
    )
  list.length(matches) == 1 && list.all(
    self.outputs,
    fn(output) {
      let qty = assets.quantity_of(output.value, registry, collection_name(collection))
      qty == 0 || qty == 1 && when output.address.payment_credential is {
        address.Script(hash) -> hash == registry
        _ -> False
      }
    },
  )
}

validator registry(service: VerificationKeyHash) {
  mint(redeemer: RegistryMintRedeemer, policy_id: PolicyId, self: Transaction) {
    let Publish { collection, royalty_bps, metadata_hash } = redeemer
    let name = collection_name(collection)
        let token_only =
          assets.quantity_of(self.mint, policy_id, name) == 1 && list.length(
            assets.flatten(self.mint),
          ) == 1
        let unseen =
          list.all(
            self.inputs,
            fn(input) { assets.quantity_of(input.output.value, policy_id, name) == 0 },
          ) && list.all(
            self.reference_inputs,
            fn(input) { assets.quantity_of(input.output.value, policy_id, name) == 0 },
          )
        signed_by(self, service) && bps_ok(royalty_bps) && token_only && unseen && continuing(
          self,
          policy_id,
          collection,
          RegistryDatum {
            policy_id: collection,
            owner: service,
            royalty_bps,
            metadata_hash,
          },
        )
  }

  spend(
    datum: Option<RegistryDatum>,
    redeemer: RegistryRedeemer,
    own_ref: OutputReference,
    self: Transaction,
  ) {
    expect Some(current) = datum
    expect bps_ok(current.royalty_bps)
    let service_ok = fees.service_paid(self.outputs, service)
    let registry_hash = policy_of_own(self, own_ref)
    when redeemer is {
      Update { royalty_bps, metadata_hash } ->
        signed_by(self, current.owner) && service_ok && bps_ok(royalty_bps) && continuing(
          self,
          registry_hash,
          current.policy_id,
          RegistryDatum {
            policy_id: current.policy_id,
            owner: current.owner,
            royalty_bps,
            metadata_hash,
          },
        )
      Transfer { new_owner } ->
        signed_by(self, current.owner) && new_owner != current.owner && service_ok && continuing(
          self,
          registry_hash,
          current.policy_id,
          RegistryDatum {
            policy_id: current.policy_id,
            owner: new_owner,
            royalty_bps: current.royalty_bps,
            metadata_hash: current.metadata_hash,
          },
        )
      Claim { new_owner } ->
        current.owner == service && signed_by(self, service) && new_owner != service && service_ok && continuing(
          self,
          registry_hash,
          current.policy_id,
          RegistryDatum {
            policy_id: current.policy_id,
            owner: new_owner,
            royalty_bps: current.royalty_bps,
            metadata_hash: current.metadata_hash,
          },
        )
    }
  }

  else(_ctx: ScriptContext) {
    False
  }
}

fn policy_of_own(self: Transaction, own_ref: OutputReference) -> PolicyId {
  expect Some(input) =
    list.find(self.inputs, fn(input) { input.output_reference == own_ref })
  expect address.Script(hash) = input.output.address.payment_credential
  hash
}
