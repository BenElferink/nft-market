use aiken/collection/list
use aiken/crypto.{ScriptHash, VerificationKeyHash}
use cardano/address
use cardano/assets.{AssetName, PolicyId}
use cardano/transaction.{InlineDatum, Input, Output, Transaction}

pub type RegistryDatum {
  policy_id: PolicyId,
  owner: VerificationKeyHash,
  royalty_bps: Int,
  metadata_hash: ByteArray,
  /// Base-address stake key paired with owner. None for an enterprise owner.
  owner_stake: Option<VerificationKeyHash>,
  /// Sorted registry link. Only service-authorized insertion may alter it.
  next_policy: Option<PolicyId>,
}

pub fn bps_ok(royalty_bps: Int) -> Bool {
  royalty_bps >= 0 && royalty_bps <= 10_000
}

pub fn collection_name(collection: PolicyId) -> AssetName {
  collection
}

fn datum_for(output: Output, policy_id: PolicyId) -> Option<RegistryDatum> {
  when output.datum is {
    InlineDatum(raw) ->
      if raw is datum: RegistryDatum {
        if datum.policy_id == policy_id && bps_ok(datum.royalty_bps) {
          Some(datum)
        } else {
          None
        }
      } else {
        None
      }
    _ -> None
  }
}

fn holds_token(
  output: Output,
  registry: ScriptHash,
  collection: PolicyId,
) -> Bool {
  assets.quantity_of(output.value, registry, collection_name(collection)) == 1
}

fn is_registry_output(
  output: Output,
  registry: ScriptHash,
  collection: PolicyId,
) -> Bool {
  when output.address.payment_credential is {
    address.Script(hash) ->
      hash == registry && holds_token(output, registry, collection)
    _ -> False
  }
}

/// The single registry UTxO for this policy. A user-key datum is ignored.
/// Zero matches, two token-bearing matches, or a mint of that token in this
/// transaction all fail closed.
pub fn registry_for(
  self: Transaction,
  registry: ScriptHash,
  collection: PolicyId,
) -> Option<RegistryDatum> {
  if assets.quantity_of(self.mint, registry, collection_name(collection)) != 0 {
    None
  } else {
    let matched = list.filter(
      self.reference_inputs,
      fn(input: Input) {
        is_registry_output(input.output, registry, collection)
      },
    )
    when matched is {
      [input] -> datum_for(input.output, collection)
      _ -> None
    }
  }
}
