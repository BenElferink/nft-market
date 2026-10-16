use aggro/fees
use aggro/royalty.{RegistryDatum, bps_ok, collection_name}
use aiken/collection/list
use aiken/crypto.{VerificationKeyHash}
use aiken/primitive/bytearray
use cardano/address
use cardano/assets.{PolicyId}
use cardano/script_context.{ScriptContext}
use cardano/transaction.{
  InlineDatum, Input, Output, OutputReference, Transaction,
}

/// Unique root of a sorted linked list of collection policies. Each collection
/// record carries the next link, so publication never grows an inline history.
pub type ThreadDatum {
  next_policy: Option<PolicyId>,
}

pub const thread_name = #"414747524f5f5245474953545259"

pub type RegistryRedeemer {
  Update { royalty_bps: Int, metadata_hash: ByteArray }
  Transfer {
    new_owner: VerificationKeyHash,
    new_owner_stake: Option<VerificationKeyHash>,
  }
  Claim {
    new_owner: VerificationKeyHash,
    new_owner_stake: Option<VerificationKeyHash>,
  }
  Append { collection: PolicyId }
}

pub type RegistryMintRedeemer {
  Initialize
  Publish {
    collection: PolicyId,
    royalty_bps: Int,
    metadata_hash: ByteArray,
    owner_stake: Option<VerificationKeyHash>,
  }
}

fn signed_by(self: Transaction, pkh: VerificationKeyHash) -> Bool {
  list.has(self.extra_signatories, pkh)
}

fn own_input(self: Transaction, own_ref: OutputReference) -> Input {
  expect Some(input) = list.find(
    self.inputs,
    fn(input) { input.output_reference == own_ref },
  )
  input
}

fn registry_of(input: Input) -> PolicyId {
  expect address.Script(hash) = input.output.address.payment_credential
  hash
}

fn input_quantity(self: Transaction, registry: PolicyId, name: ByteArray) -> Int {
  list.foldl(
    self.inputs,
    0,
    fn(input, total) {
      total + assets.quantity_of(input.output.value, registry, name)
    },
  )
}

fn output_quantity(
  self: Transaction,
  registry: PolicyId,
  name: ByteArray,
) -> Int {
  list.foldl(
    self.outputs,
    0,
    fn(output, total) {
      total + assets.quantity_of(output.value, registry, name)
    },
  )
}

fn mint_only(self: Transaction, registry: PolicyId, name: ByteArray) -> Bool {
  list.filter(
    assets.flatten(self.mint),
    fn(row) {
      let (policy, _, _) = row
      policy == registry
    },
  ) == [(registry, name, 1)]
}

fn at_registry(output: Output, registry: PolicyId) -> Bool {
  output.address == address.from_script(registry)
}

fn continuing_record(
  self: Transaction,
  registry: PolicyId,
  next: RegistryDatum,
) -> Bool {
  let name = collection_name(next.policy_id)
  list.length(
    list.filter(
      self.outputs,
      fn(output) {
        at_registry(output, registry) && assets.quantity_of(
          output.value,
          registry,
          name,
        ) == 1 && when output.datum is {
          InlineDatum(raw) ->
            if raw is record: RegistryDatum {
              record == next
            } else {
              False
            }
          _ -> False
        }
      },
    ),
  ) == 1 && output_quantity(self, registry, name) == 1
}

fn stake_ok(stake: Option<VerificationKeyHash>) -> Bool {
  when stake is {
    None -> True
    Some(key) -> bytearray.length(key) == 28
  }
}

fn link_ok(next: Option<PolicyId>) -> Bool {
  when next is {
    None -> True
    Some(policy) -> bytearray.length(policy) == 28
  }
}

fn before_next(collection: PolicyId, next: Option<PolicyId>) -> Bool {
  when next is {
    None -> True
    Some(upper) -> bytearray.compare(collection, upper) == Less
  }
}

/// Only a token-authenticated root or record can be an insertion predecessor.
/// Strict lower/upper bounds make re-publishing an existing policy impossible.
fn predecessor_next(
  input: Input,
  registry: PolicyId,
  collection: PolicyId,
) -> Option<Option<PolicyId>> {
  if !at_registry(input.output, registry) {
    None
  } else {
    when input.output.datum is {
      InlineDatum(raw) ->
        if raw is root: ThreadDatum {
          if assets.quantity_of(input.output.value, registry, thread_name) == 1 && link_ok(
            root.next_policy,
          ) && before_next(collection, root.next_policy) {
            Some(root.next_policy)
          } else {
            None
          }
        } else if raw is record: RegistryDatum {
          if assets.quantity_of(
            input.output.value,
            registry,
            collection_name(record.policy_id),
          ) == 1 && bytearray.length(record.policy_id) == 28 && link_ok(
            record.next_policy,
          ) && bytearray.compare(record.policy_id, collection) == Less && before_next(
            collection,
            record.next_policy,
          ) {
            Some(record.next_policy)
          } else {
            None
          }
        } else {
          None
        }
      _ -> None
    }
  }
}

/// The predecessor's entire value, address and ownership/royalty fields remain
/// unchanged. Service may update the next link without controlling its owner.
fn continues_predecessor(
  self: Transaction,
  predecessor: Input,
  collection: PolicyId,
) -> Bool {
  expect InlineDatum(raw) = predecessor.output.datum
  let next_data: Data = if raw is _: ThreadDatum {
    let data: Data = ThreadDatum { next_policy: Some(collection) }
    data
  } else {
    expect record: RegistryDatum = raw
    let data: Data = RegistryDatum { ..record, next_policy: Some(collection) }
    data
  }
  let next = Output { ..predecessor.output, datum: InlineDatum(next_data) }
  list.length(list.filter(self.outputs, fn(output) { output == next })) == 1
}

validator registry(
  service: VerificationKeyHash,
  fee_authorization: VerificationKeyHash,
  seed: OutputReference,
) {
  mint(redeemer: RegistryMintRedeemer, policy_id: PolicyId, self: Transaction) {
    expect signed_by(self, service)
    when redeemer is {
      Initialize ->
        list.any(self.inputs, fn(input) { input.output_reference == seed }) && mint_only(
          self,
          policy_id,
          thread_name,
        ) && output_quantity(self, policy_id, thread_name) == 1 && list.length(
          list.filter(
            self.outputs,
            fn(output) {
              at_registry(output, policy_id) && assets.quantity_of(
                output.value,
                policy_id,
                thread_name,
              ) == 1 && when output.datum is {
                InlineDatum(raw) ->
                  if raw is root: ThreadDatum {
                    root.next_policy == None
                  } else {
                    False
                  }
                _ -> False
              }
            },
          ),
        ) == 1
      Publish { collection, royalty_bps, metadata_hash, owner_stake } -> {
        expect bytearray.length(collection) == 28
        expect bps_ok(royalty_bps)
        expect bytearray.length(metadata_hash) == 32
        expect stake_ok(owner_stake)
        let candidates = list.filter_map(
          self.inputs,
          fn(input) {
            when predecessor_next(input, policy_id, collection) is {
              Some(next) -> Some((input, next))
              None -> None
            }
          },
        )
        when candidates is {
          [(predecessor, next_policy)] ->
            mint_only(self, policy_id, collection_name(collection)) && continues_predecessor(
              self,
              predecessor,
              collection,
            ) && continuing_record(
              self,
              policy_id,
              RegistryDatum {
                policy_id: collection,
                owner: service,
                royalty_bps,
                metadata_hash,
                owner_stake,
                next_policy,
              },
            )
          _ -> False
        }
      }
    }
  }

  spend(
    datum: Option<Data>,
    redeemer: RegistryRedeemer,
    own_ref: OutputReference,
    self: Transaction,
  ) {
    expect Some(raw) = datum
    let spent = own_input(self, own_ref)
    let registry = registry_of(spent)
    expect at_registry(spent.output, registry)
    let service_ok = fees.service_authorized(self, service, fee_authorization)
    when redeemer is {
      Append { collection } -> {
        let name = if raw is _: ThreadDatum {
          thread_name
        } else {
          expect record: RegistryDatum = raw
          collection_name(record.policy_id)
        }
        signed_by(self, service) && service_ok && assets.quantity_of(
          spent.output.value,
          registry,
          name,
        ) == 1 && input_quantity(self, registry, name) == 1 && assets.quantity_of(
          self.mint,
          registry,
          name,
        ) == 0 && output_quantity(self, registry, name) == 1 && predecessor_next(
          spent,
          registry,
          collection,
        ) != None && mint_only(self, registry, collection_name(collection)) && continues_predecessor(
          self,
          spent,
          collection,
        )
      }
      _ -> {
        expect current: RegistryDatum = raw
        let name = collection_name(current.policy_id)
        expect bps_ok(current.royalty_bps)
        expect
          bytearray.length(current.policy_id) == 28 && bytearray.length(
            current.owner,
          ) == 28 && bytearray.length(current.metadata_hash) == 32 && stake_ok(
            current.owner_stake,
          ) && link_ok(current.next_policy)
        expect assets.quantity_of(spent.output.value, registry, name) == 1
        expect input_quantity(self, registry, name) == 1
        expect assets.quantity_of(self.mint, registry, name) == 0
        let next = when redeemer is {
          Update { royalty_bps, metadata_hash } -> {
            expect
              signed_by(self, current.owner) && bps_ok(royalty_bps) && bytearray.length(
                metadata_hash,
              ) == 32
            RegistryDatum { ..current, royalty_bps, metadata_hash }
          }
          Transfer { new_owner, new_owner_stake } -> {
            expect
              signed_by(self, current.owner) && new_owner != current.owner && bytearray.length(
                new_owner,
              ) == 28 && stake_ok(new_owner_stake)
            RegistryDatum {
              ..current,
              owner: new_owner,
              owner_stake: new_owner_stake,
            }
          }
          Claim { new_owner, new_owner_stake } -> {
            expect
              current.owner == service && signed_by(self, service) && new_owner != service && bytearray.length(
                new_owner,
              ) == 28 && stake_ok(new_owner_stake)
            RegistryDatum {
              ..current,
              owner: new_owner,
              owner_stake: new_owner_stake,
            }
          }
          Append { .. } -> fail
        }
        service_ok && continuing_record(self, registry, next)
      }
    }
  }

  else(_ctx: ScriptContext) {
    False
  }
}
