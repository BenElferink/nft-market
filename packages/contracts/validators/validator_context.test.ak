use aggro/asks.{AskDatum}
use aggro/bids.{Asset, BidDatum}
use aggro/royalty.{RegistryDatum}
use aggro/settlement.{PayRole, PayTag}
use aiken/builtin
use aiken/collection/list
use aiken/primitive/bytearray
use ask
use bid
use cardano/address
use cardano/assets
use cardano/transaction.{
  InlineDatum, Input, NoDatum, Output, OutputReference, Transaction,
}
use registry

const service = #"11111111111111111111111111111111111111111111111111111111"

const fee_authorization =
  #"abcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefab"

const seller = #"22222222222222222222222222222222222222222222222222222222"

const buyer = #"33333333333333333333333333333333333333333333333333333333"

const owner = #"44444444444444444444444444444444444444444444444444444444"

const owner_stake = #"55555555555555555555555555555555555555555555555555555555"

const seller_stake = #"66666666666666666666666666666666666666666666666666666666"

const ask_hash = #"77777777777777777777777777777777777777777777777777777777"

const registry_hash =
  #"88888888888888888888888888888888888888888888888888888888"

const bid_hash = #"99999999999999999999999999999999999999999999999999999999"

const policy = #"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

const name = #"416c706861"

fn outref(index: Int) -> OutputReference {
  OutputReference {
    transaction_id: #"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    output_index: index,
  }
}

fn ask_datum() -> AskDatum {
  AskDatum {
    seller,
    policy_id: policy,
    asset_name: name,
    price: 100_000_000,
    stake: Some(seller_stake),
    continuation: None,
    max_royalty_bps: 500,
  }
}

fn ask_input() -> Input {
  Input {
    output_reference: outref(0),
    output: Output {
      address: address.from_script(ask_hash)
        |> address.with_delegation_key(seller_stake),
      value: assets.from_lovelace(2_000_000) |> assets.add(policy, name, 1),
      datum: InlineDatum(ask_datum()),
      reference_script: None,
    },
  }
}

fn registry_record() -> RegistryDatum {
  RegistryDatum {
    policy_id: policy,
    owner,
    royalty_bps: 500,
    metadata_hash: #"0000000000000000000000000000000000000000000000000000000000000000",
    owner_stake: Some(owner_stake),
    next_policy: None,
  }
}

fn registry_ref() -> Input {
  Input {
    output_reference: outref(8),
    output: Output {
      address: address.from_script(registry_hash),
      value: assets.from_lovelace(2_000_000)
        |> assets.add(registry_hash, policy, 1),
      datum: InlineDatum(registry_record()),
      reference_script: None,
    },
  }
}

fn payment(
  ref: OutputReference,
  role: PayRole,
  key: ByteArray,
  stake: Option<ByteArray>,
  lovelace: Int,
) -> Output {
  Output {
    address: settlement.expected_address(key, stake),
    value: assets.from_lovelace(lovelace),
    datum: InlineDatum(PayTag { spent: ref, role }),
    reference_script: None,
  }
}

fn service_output(_ref: OutputReference) -> Output {
  Output {
    address: address.from_verification_key(service),
    value: assets.from_lovelace(2_000_000),
    datum: InlineDatum(settlement.service_tag()),
    reference_script: None,
  }
}

fn buyer_output(ref: OutputReference) -> Output {
  let paid = payment(ref, settlement.Nft, buyer, None, 2_000_000)
  Output { ..paid, value: assets.add(paid.value, policy, name, 1) }
}

fn buy_tx() -> Transaction {
  Transaction {
    ..transaction.placeholder,
    inputs: [ask_input()],
    reference_inputs: [registry_ref()],
    extra_signatories: [buyer],
    outputs: [
      payment(
        outref(0),
        settlement.Seller,
        seller,
        Some(seller_stake),
        97_000_000,
      ),
      payment(
        outref(0),
        settlement.Royalty,
        owner,
        Some(owner_stake),
        5_000_000,
      ),
      buyer_output(outref(0)),
      service_output(outref(0)),
    ],
  }
}

fn spend_ask(tx: Transaction) -> Bool {
  ask.ask.spend(
    service,
    fee_authorization,
    registry_hash,
    Some(ask_datum()),
    ask.Buy { buyer, buyer_stake: None },
    outref(0),
    tx,
  )
}

test ask_buy_pays_five_percent_to_stored_base_address() {
  spend_ask(buy_tx())
}

test ask_buy_cannot_raise_the_seller_authorized_royalty() {
  let record = RegistryDatum { ..registry_record(), royalty_bps: 1000 }
  let reference = registry_ref()
  let tx = buy_tx()
  !spend_ask(
    Transaction {
      ..tx,
      reference_inputs: [
        Input {
          ..reference,
          output: Output { ..reference.output, datum: InlineDatum(record) },
        },
      ],
      outputs: [
        payment(
          outref(0),
          settlement.Seller,
          seller,
          Some(seller_stake),
          92_000_000,
        ),
        payment(
          outref(0),
          settlement.Royalty,
          owner,
          Some(owner_stake),
          10_000_000,
        ),
        buyer_output(outref(0)),
        service_output(outref(0)),
      ],
    },
  )
}

test registry_royalty_has_a_twenty_five_percent_cap() {
  royalty.bps_ok(2500) && !royalty.bps_ok(2501) && !royalty.bps_ok(-1)
}

test ask_buy_missing_royalty_is_rejected() {
  let tx = buy_tx()
  let outputs = list.filter(
    tx.outputs,
    fn(output) {
      output.address != settlement.expected_address(owner, Some(owner_stake))
    },
  )
  !spend_ask(Transaction { ..tx, outputs })
}

test ask_buy_wrong_royalty_stake_is_rejected() {
  let tx = buy_tx()
  let outputs = list.map(
    tx.outputs,
    fn(output) {
      if output.address == settlement.expected_address(owner, Some(owner_stake)) {
        Output { ..output, address: address.from_verification_key(owner) }
      } else {
        output
      }
    },
  )
  !spend_ask(Transaction { ..tx, outputs })
}

test ask_buy_wrong_signer_is_rejected() {
  !spend_ask(Transaction { ..buy_tx(), extra_signatories: [seller] })
}

test ask_buy_reused_payment_outref_is_rejected() {
  let tx = buy_tx()
  let outputs = [
    payment(
      outref(1),
      settlement.Seller,
      seller,
      Some(seller_stake),
      97_000_000,
    ),
    ..list.drop(tx.outputs, 1)
  ]
  !spend_ask(Transaction { ..tx, outputs })
}

test ask_buy_same_transaction_asset_mint_is_rejected() {
  !spend_ask(
    Transaction { ..buy_tx(), mint: assets.from_asset(policy, name, 1) },
  )
}

test ask_buy_an_extra_input_of_the_same_unit_is_rejected() {
  let extra = Input { ..ask_input(), output_reference: outref(7) }
  let tx = buy_tx()
  !spend_ask(Transaction { ..tx, inputs: [extra, ..tx.inputs] })
}

test ask_buy_no_service_fee_is_rejected() {
  let tx = buy_tx()
  !spend_ask(Transaction { ..tx, outputs: list.take(tx.outputs, 3) })
}

test ask_buy_untrusted_registry_reference_fails() fail {
  let fake = registry_ref()
  let fake = Input {
    ..fake,
    output: Output {
      ..fake.output,
      address: address.from_verification_key(owner),
    },
  }
  spend_ask(Transaction { ..buy_tx(), reference_inputs: [fake] })
}

fn update_tx() -> Transaction {
  let spent = ask_input()
  let datum = AskDatum {
    ..ask_datum(),
    price: 110_000_000,
    continuation: Some(outref(0)),
  }
  Transaction {
    ..transaction.placeholder,
    inputs: [spent],
    extra_signatories: [seller],
    outputs: [
      Output { ..spent.output, datum: InlineDatum(datum) },
      service_output(outref(0)),
    ],
  }
}

fn update_ask(ref: OutputReference, tx: Transaction) -> Bool {
  ask.ask.spend(
    service,
    fee_authorization,
    registry_hash,
    Some(ask_datum()),
    ask.Update { new_price: 110_000_000 },
    ref,
    tx,
  )
}

test ask_update_preserves_value_stake_and_binds_own_ref() {
  update_ask(outref(0), update_tx())
}

test ask_update_cannot_change_royalty_ceiling() {
  let tx = update_tx()
  let spent = ask_input()
  let next = AskDatum {
    ..ask_datum(),
    price: 110_000_000,
    continuation: Some(outref(0)),
    max_royalty_bps: 1000,
  }
  !update_ask(
    outref(0),
    Transaction {
      ..tx,
      outputs: [
        Output { ..spent.output, datum: InlineDatum(next) },
        service_output(outref(0)),
      ],
    },
  )
}

test identical_ask_updates_cannot_share_a_continuation() {
  let tx = update_tx()
  let second = Input { ..ask_input(), output_reference: outref(1) }
  let tx = Transaction {
    ..tx,
    inputs: [ask_input(), second],
    outputs: tx.outputs,
  }
  update_ask(outref(0), tx) && !update_ask(outref(1), tx)
}

test ask_update_cannot_change_address_stake() {
  let tx = update_tx()
  let outputs = list.map(
    tx.outputs,
    fn(output) {
      if output.address.payment_credential == address.Script(ask_hash) {
        Output {
          ..output,
          address: address.from_script(ask_hash)
            |> address.with_delegation_key(owner_stake),
        }
      } else {
        output
      }
    },
  )
  !update_ask(outref(0), Transaction { ..tx, outputs })
}

test two_ask_spends_share_exactly_one_service_output() {
  let first = ask_input()
  let second = Input { ..first, output_reference: outref(1) }
  let tx = Transaction {
    ..transaction.placeholder,
    inputs: [first, second],
    extra_signatories: [seller],
    outputs: [service_output(outref(0))],
  }
  ask.ask.spend(
    service,
    fee_authorization,
    registry_hash,
    Some(ask_datum()),
    ask.Cancel,
    outref(0),
    tx,
  ) && ask.ask.spend(
    service,
    fee_authorization,
    registry_hash,
    Some(ask_datum()),
    ask.Cancel,
    outref(1),
    tx,
  ) && !ask.ask.spend(
    service,
    fee_authorization,
    registry_hash,
    Some(ask_datum()),
    ask.Cancel,
    outref(1),
    Transaction { ..tx, outputs: [service_output(outref(1)), ..tx.outputs] },
  )
}

fn bid_datum() -> BidDatum {
  BidDatum {
    offeror: buyer,
    amount: 100_000_000,
    kind: Asset { policy_id: policy, asset_name: name },
    stake: None,
  }
}

fn holder_input() -> Input {
  Input {
    output_reference: outref(2),
    output: Output {
      ..ask_input().output,
      address: settlement.expected_address(seller, Some(seller_stake)),
      datum: NoDatum,
    },
  }
}

fn bid_input() -> Input {
  Input {
    output_reference: outref(1),
    output: Output {
      address: address.from_script(bid_hash),
      value: assets.from_lovelace(100_000_000),
      datum: InlineDatum(bid_datum()),
      reference_script: None,
    },
  }
}

fn accept_tx() -> Transaction {
  Transaction {
    ..transaction.placeholder,
    inputs: [bid_input(), holder_input()],
    reference_inputs: [registry_ref()],
    extra_signatories: [seller],
    outputs: [
      payment(
        outref(1),
        settlement.Owner,
        seller,
        Some(seller_stake),
        95_000_000,
      ),
      payment(
        outref(1),
        settlement.Royalty,
        owner,
        Some(owner_stake),
        5_000_000,
      ),
      buyer_output(outref(1)),
      service_output(outref(1)),
    ],
  }
}

fn accept_bid(tx: Transaction) -> Bool {
  bid.bid.spend(
    service,
    fee_authorization,
    ask_hash,
    registry_hash,
    Some(bid_datum()),
    bids.Accept,
    outref(1),
    tx,
  )
}

test bid_accept_pays_signing_holder_and_stored_royalty_stake() {
  accept_bid(accept_tx())
}

fn collection_accepts_name(asset_name: ByteArray) -> Bool {
  let datum = BidDatum {
    ..bid_datum(),
    kind: bids.Collection { policy_id: policy },
  }
  let original = bid_input()
  let holder = holder_input()
  let nft = buyer_output(outref(1))
  let tx = Transaction {
    ..accept_tx(),
    inputs: [
      Input {
        ..original,
        output: Output { ..original.output, datum: InlineDatum(datum) },
      },
      Input {
        ..holder,
        output: Output {
          ..holder.output,
          value: assets.from_lovelace(2_000_000)
            |> assets.add(policy, asset_name, 1),
        },
      },
    ],
    outputs: [
      payment(
        outref(1),
        settlement.Owner,
        seller,
        Some(seller_stake),
        95_000_000,
      ),
      payment(
        outref(1),
        settlement.Royalty,
        owner,
        Some(owner_stake),
        5_000_000,
      ),
      Output {
        ..nft,
        value: assets.from_lovelace(2_000_000)
          |> assets.add(policy, asset_name, 1),
      },
      service_output(outref(1)),
    ],
  }
  bid.bid.spend(
    service,
    fee_authorization,
    ask_hash,
    registry_hash,
    Some(datum),
    bids.Accept,
    outref(1),
    tx,
  )
}

test collection_bid_rejects_reference_and_fungible_labels_directly() {
  collection_accepts_name(#"000de14001") && collection_accepts_name(name) && !collection_accepts_name(
    #"000643b001",
  ) && !collection_accepts_name(#"0014df1001") && !collection_accepts_name(
    #"001bc28001",
  )
}

/// A typed-context profiling probe, including fixture construction.
/// This is not a substitute for compiled transaction ledger evaluation.
fn cart_execution(count: Int) -> Bool {
  let indices = list.range(0, count - 1)
  let base = ask_input()
  let inputs = list.map(
    indices,
    fn(i) {
      let datum = AskDatum {
        ..ask_datum(),
        asset_name: bytearray.from_int_big_endian(i, 1),
      }
      Input {
        output_reference: outref(i),
        output: Output {
          ..base.output,
          value: assets.from_lovelace(2_000_000)
            |> assets.add(policy, datum.asset_name, 1),
          datum: InlineDatum(datum),
        },
      }
    },
  )
  let outputs = list.flat_map(
    indices,
    fn(i) {
      let nft = buyer_output(outref(i))
      [
        payment(
          outref(i),
          settlement.Seller,
          seller,
          Some(seller_stake),
          97_000_000,
        ),
        payment(
          outref(i),
          settlement.Royalty,
          owner,
          Some(owner_stake),
          5_000_000,
        ),
        Output {
          ..nft,
          value: assets.from_lovelace(2_000_000)
            |> assets.add(policy, bytearray.from_int_big_endian(i, 1), 1),
        },
      ]
    },
  )
  let tx = Transaction {
    ..buy_tx(),
    inputs,
    outputs: [service_output(outref(0)), ..outputs],
  }
  list.all(
    indices,
    fn(i) {
      ask.ask.spend(
        service,
        fee_authorization,
        registry_hash,
        Some(
          AskDatum {
            ..ask_datum(),
            asset_name: bytearray.from_int_big_endian(i, 1),
          },
        ),
        ask.Buy { buyer, buyer_stake: None },
        outref(i),
        tx,
      )
    },
  )
}

test bid_accept_wrong_holder_signer_is_rejected() {
  !accept_bid(Transaction { ..accept_tx(), extra_signatories: [buyer] })
}

test bid_accept_missing_royalty_is_rejected() {
  let tx = accept_tx()
  !accept_bid(
    Transaction {
      ..tx,
      outputs: list.filter(
        tx.outputs,
        fn(output) {
          output.address != settlement.expected_address(
            owner,
            Some(owner_stake),
          )
        },
      ),
    },
  )
}

test bid_accept_same_transaction_nft_mint_is_rejected() {
  !accept_bid(
    Transaction { ..accept_tx(), mint: assets.from_asset(policy, name, 1) },
  )
}

test bid_accept_mixed_same_policy_assets_is_rejected() {
  let holder = holder_input()
  let holder = Input {
    ..holder,
    output: Output {
      ..holder.output,
      value: assets.add(holder.output.value, policy, #"42", 2),
    },
  }
  !accept_bid(Transaction { ..accept_tx(), inputs: [bid_input(), holder] })
}

test bid_accept_extra_same_unit_input_is_rejected() {
  let tx = accept_tx()
  let extra = Input {
    output_reference: outref(7),
    output: Output {
      ..holder_input().output,
      address: address.from_verification_key(buyer),
    },
  }
  !accept_bid(Transaction { ..tx, inputs: [extra, ..tx.inputs] })
}

fn root_input(next: Option<ByteArray>) -> Input {
  Input {
    output_reference: outref(3),
    output: Output {
      address: address.from_script(registry_hash),
      value: assets.from_lovelace(3_000_000)
        |> assets.add(registry_hash, registry.thread_name, 1),
      datum: InlineDatum(registry.ThreadDatum { next_policy: next }),
      reference_script: None,
    },
  }
}

fn publish_tx(next: Option<ByteArray>) -> Transaction {
  let root = root_input(next)
  let published = RegistryDatum {
    ..registry_record(),
    owner: service,
    next_policy: next,
  }
  let node = Output { ..registry_ref().output, datum: InlineDatum(published) }
  Transaction {
    ..transaction.placeholder,
    inputs: [root],
    extra_signatories: [service],
    mint: assets.from_asset(registry_hash, policy, 1),
    outputs: [
      Output {
        ..root.output,
        datum: InlineDatum(registry.ThreadDatum { next_policy: Some(policy) }),
      },
      node,
      service_output(outref(3)),
    ],
  }
}

fn publish(tx: Transaction) -> Bool {
  registry.registry.mint(
    service,
    fee_authorization,
    outref(9),
    registry.Publish {
      collection: policy,
      royalty_bps: 500,
      metadata_hash: #"0000000000000000000000000000000000000000000000000000000000000000",
      owner_stake: Some(owner_stake),
    },
    registry_hash,
    tx,
  )
}

fn append_root(next: Option<ByteArray>, tx: Transaction) -> Bool {
  let datum: Data = registry.ThreadDatum { next_policy: next }
  registry.registry.spend(
    service,
    fee_authorization,
    outref(9),
    Some(datum),
    registry.Append { collection: policy },
    outref(3),
    tx,
  )
}

test registry_publish_consumes_root_and_updates_sorted_link() {
  publish(publish_tx(None)) && append_root(None, publish_tx(None))
}

test registry_second_publish_cannot_skip_the_root_or_predecessor() {
  !publish(Transaction { ..publish_tx(None), inputs: [] })
}

test registry_duplicate_at_existing_link_is_rejected() {
  !publish(publish_tx(Some(policy)))
}

test registry_out_of_order_insertion_is_rejected() {
  !publish(
    publish_tx(
      Some(#"99999999999999999999999999999999999999999999999999999999"),
    ),
  )
}

test registry_publish_cannot_change_predecessor_value() {
  let tx = publish_tx(None)
  let outputs = list.map(
    tx.outputs,
    fn(output) {
      if assets.quantity_of(output.value, registry_hash, registry.thread_name) == 1 {
        Output {
          ..output,
          value: assets.from_asset(registry_hash, registry.thread_name, 1),
        }
      } else {
        output
      }
    },
  )
  !publish(Transaction { ..tx, outputs })
}

test registry_append_requires_service_fee_for_its_own_ref() {
  let tx = publish_tx(None)
  !append_root(None, Transaction { ..tx, outputs: list.take(tx.outputs, 2) })
}

fn update_registry_tx() -> Transaction {
  let record = registry_ref()
  let current = registry_record()
  Transaction {
    ..transaction.placeholder,
    inputs: [record],
    extra_signatories: [owner],
    outputs: [
      Output {
        ..record.output,
        datum: InlineDatum(
          RegistryDatum {
            ..current,
            royalty_bps: 750,
            metadata_hash: #"0101010101010101010101010101010101010101010101010101010101010101",
          },
        ),
      },
      service_output(record.output_reference),
    ],
  }
}

fn update_registry(tx: Transaction) -> Bool {
  let datum: Data = registry_record()
  registry.registry.spend(
    service,
    fee_authorization,
    outref(9),
    Some(datum),
    registry.Update {
      royalty_bps: 750,
      metadata_hash: #"0101010101010101010101010101010101010101010101010101010101010101",
    },
    outref(8),
    tx,
  )
}

test registry_update_retains_token_owner_stake_and_next_link() {
  update_registry(update_registry_tx())
}

test registry_update_input_without_token_fails() fail {
  let fake = registry_ref()
  let fake = Input {
    ..fake,
    output: Output { ..fake.output, value: assets.from_lovelace(2_000_000) },
  }
  update_registry(Transaction { ..update_registry_tx(), inputs: [fake] })
}

test registry_update_same_transaction_mint_fails() fail {
  update_registry(
    Transaction {
      ..update_registry_tx(),
      mint: assets.from_asset(registry_hash, policy, 1),
    },
  )
}

test registry_update_duplicate_token_output_is_rejected() {
  let tx = update_registry_tx()
  !update_registry(
    Transaction { ..tx, outputs: [registry_ref().output, ..tx.outputs] },
  )
}

test registry_update_cannot_rewrite_sorted_link() {
  let tx = update_registry_tx()
  let changed = RegistryDatum {
    ..registry_record(),
    royalty_bps: 750,
    metadata_hash: #"0101010101010101010101010101010101010101010101010101010101010101",
    next_policy: Some(policy),
  }
  !update_registry(
    Transaction {
      ..tx,
      outputs: [
        Output { ..registry_ref().output, datum: InlineDatum(changed) },
        service_output(outref(8)),
      ],
    },
  )
}

test registry_initialize_requires_exact_seed() {
  let seed = Input {
    output_reference: outref(9),
    output: Output {
      address: address.from_verification_key(service),
      value: assets.from_lovelace(5_000_000),
      datum: NoDatum,
      reference_script: None,
    },
  }
  let tx = Transaction {
    ..transaction.placeholder,
    inputs: [seed],
    extra_signatories: [service],
    mint: assets.from_asset(registry_hash, registry.thread_name, 1),
    outputs: [root_input(None).output],
  }
  registry.registry.mint(
    service,
    fee_authorization,
    outref(9),
    registry.Initialize,
    registry_hash,
    tx,
  ) && !registry.registry.mint(
    service,
    fee_authorization,
    outref(7),
    registry.Initialize,
    registry_hash,
    tx,
  )
}

test registry_initialize_cannot_mint_collection_token_too() {
  let seed = Input {
    output_reference: outref(9),
    output: root_input(None).output,
  }
  let tx = Transaction {
    ..transaction.placeholder,
    inputs: [seed],
    extra_signatories: [service],
    mint: assets.from_asset(registry_hash, registry.thread_name, 1)
      |> assets.add(registry_hash, policy, 1),
    outputs: [root_input(None).output],
  }
  !registry.registry.mint(
    service,
    fee_authorization,
    outref(9),
    registry.Initialize,
    registry_hash,
    tx,
  )
}

fn middle_publish_tx() -> Transaction {
  let lower = #"99999999999999999999999999999999999999999999999999999999"
  let upper = #"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
  let previous = RegistryDatum {
    ..registry_record(),
    policy_id: lower,
    next_policy: Some(upper),
  }
  let predecessor = Input {
    output_reference: outref(4),
    output: Output {
      ..registry_ref().output,
      value: assets.from_lovelace(2_000_000)
        |> assets.add(registry_hash, lower, 1),
      datum: InlineDatum(previous),
    },
  }
  let tx = publish_tx(Some(upper))
  Transaction {
    ..tx,
    inputs: [predecessor],
    outputs: [
      Output {
        ..predecessor.output,
        datum: InlineDatum(
          RegistryDatum { ..previous, next_policy: Some(policy) },
        ),
      },
      Output {
        ..registry_ref().output,
        datum: InlineDatum(
          RegistryDatum {
            ..registry_record(),
            owner: service,
            next_policy: Some(upper),
          },
        ),
      },
      service_output(outref(4)),
    ],
  }
}

fn append_middle(tx: Transaction) -> Bool {
  let current: Data = RegistryDatum {
    ..registry_record(),
    policy_id: #"99999999999999999999999999999999999999999999999999999999",
    next_policy: Some(
      #"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
    ),
  }
  registry.registry.spend(
    service,
    fee_authorization,
    outref(9),
    Some(current),
    registry.Append { collection: policy },
    outref(4),
    tx,
  )
}

test registry_can_insert_between_two_owned_collection_nodes() {
  let tx = middle_publish_tx()
  publish(tx) && append_middle(tx)
}

test registry_pointer_insert_cannot_change_predecessor_owner_or_royalty() {
  let tx = middle_publish_tx()
  let changed = RegistryDatum {
    ..registry_record(),
    policy_id: #"99999999999999999999999999999999999999999999999999999999",
    owner: service,
    royalty_bps: 0,
    next_policy: Some(policy),
  }
  let outputs = list.map(
    tx.outputs,
    fn(output) {
      if assets.quantity_of(
        output.value,
        registry_hash,
        #"99999999999999999999999999999999999999999999999999999999",
      ) == 1 {
        Output { ..output, datum: InlineDatum(changed) }
      } else {
        output
      }
    },
  )
  !publish(Transaction { ..tx, outputs }) && !append_middle(
    Transaction { ..tx, outputs },
  )
}

test registry_new_node_cannot_drop_successor_link() {
  let tx = middle_publish_tx()
  let outputs = list.map(
    tx.outputs,
    fn(output) {
      if assets.quantity_of(output.value, registry_hash, policy) == 1 {
        Output {
          ..output,
          datum: InlineDatum(
            RegistryDatum {
              ..registry_record(),
              owner: service,
              next_policy: None,
            },
          ),
        }
      } else {
        output
      }
    },
  )
  !publish(Transaction { ..tx, outputs })
}

test registry_royalty_update_wrong_signer_fails() fail {
  update_registry(
    Transaction { ..update_registry_tx(), extra_signatories: [service] },
  )
}

test registry_transfer_persists_new_owner_base_address() {
  let current = registry_record()
  let next = RegistryDatum {
    ..current,
    owner: buyer,
    owner_stake: Some(seller_stake),
  }
  let datum: Data = current
  let tx = Transaction {
    ..update_registry_tx(),
    outputs: [
      Output { ..registry_ref().output, datum: InlineDatum(next) },
      service_output(outref(8)),
    ],
  }
  registry.registry.spend(
    service,
    fee_authorization,
    outref(9),
    Some(datum),
    registry.Transfer { new_owner: buyer, new_owner_stake: Some(seller_stake) },
    outref(8),
    tx,
  )
}

test registry_claim_requires_service_owner_and_signature() {
  let current = RegistryDatum { ..registry_record(), owner: service }
  let next = RegistryDatum {
    ..current,
    owner: buyer,
    owner_stake: Some(seller_stake),
  }
  let datum: Data = current
  let tx = Transaction {
    ..update_registry_tx(),
    extra_signatories: [service],
    inputs: [
      Input {
        ..registry_ref(),
        output: Output { ..registry_ref().output, datum: InlineDatum(current) },
      },
    ],
    outputs: [
      Output { ..registry_ref().output, datum: InlineDatum(next) },
      service_output(outref(8)),
    ],
  }
  registry.registry.spend(
    service,
    fee_authorization,
    outref(9),
    Some(datum),
    registry.Claim { new_owner: buyer, new_owner_stake: Some(seller_stake) },
    outref(8),
    tx,
  )
}

test registry_claim_cannot_replace_an_existing_owner() fail {
  let datum: Data = registry_record()
  registry.registry.spend(
    service,
    fee_authorization,
    outref(9),
    Some(datum),
    registry.Claim { new_owner: buyer, new_owner_stake: None },
    outref(8),
    Transaction { ..update_registry_tx(), extra_signatories: [service] },
  )
}

fn refund_tx() -> Transaction {
  Transaction {
    ..transaction.placeholder,
    inputs: [bid_input(), holder_input()],
    extra_signatories: [buyer, seller],
    outputs: [
      payment(outref(1), settlement.Refund, buyer, None, 100_000_000),
      service_output(outref(1)),
    ],
  }
}

test bid_cancel_refunds_the_entire_lock_to_signing_offeror() {
  bid.bid.spend(
    service,
    fee_authorization,
    ask_hash,
    registry_hash,
    Some(bid_datum()),
    bids.Cancel,
    outref(1),
    refund_tx(),
  )
}

test bid_cancel_rejects_wrong_offeror_signer() {
  !bid.bid.spend(
    service,
    fee_authorization,
    ask_hash,
    registry_hash,
    Some(bid_datum()),
    bids.Cancel,
    outref(1),
    Transaction { ..refund_tx(), extra_signatories: [seller] },
  )
}

test bid_cancel_cannot_reuse_another_bids_refund_tag() {
  let tx = Transaction {
    ..refund_tx(),
    outputs: [
      payment(outref(0), settlement.Refund, buyer, None, 100_000_000),
      service_output(outref(1)),
    ],
  }
  !bid.bid.spend(
    service,
    fee_authorization,
    ask_hash,
    registry_hash,
    Some(bid_datum()),
    bids.Cancel,
    outref(1),
    tx,
  )
}

test bid_reject_requires_signed_holder_and_full_refund() {
  bid.bid.spend(
    service,
    fee_authorization,
    ask_hash,
    registry_hash,
    Some(bid_datum()),
    bids.Reject,
    outref(1),
    refund_tx(),
  ) && !bid.bid.spend(
    service,
    fee_authorization,
    ask_hash,
    registry_hash,
    Some(bid_datum()),
    bids.Reject,
    outref(1),
    Transaction { ..refund_tx(), extra_signatories: [buyer] },
  )
}

test bid_reject_cannot_refund_less_than_the_lock() {
  let tx = Transaction {
    ..refund_tx(),
    outputs: [
      payment(outref(1), settlement.Refund, buyer, None, 99_000_000),
      service_output(outref(1)),
    ],
  }
  !bid.bid.spend(
    service,
    fee_authorization,
    ask_hash,
    registry_hash,
    Some(bid_datum()),
    bids.Reject,
    outref(1),
    tx,
  )
}

test ask_cancel_requires_seller_signature_and_own_service_fee() {
  let tx = Transaction {
    ..transaction.placeholder,
    inputs: [ask_input()],
    extra_signatories: [seller],
    outputs: [service_output(outref(0))],
  }
  ask.ask.spend(
    service,
    fee_authorization,
    registry_hash,
    Some(ask_datum()),
    ask.Cancel,
    outref(0),
    tx,
  ) && !ask.ask.spend(
    service,
    fee_authorization,
    registry_hash,
    Some(ask_datum()),
    ask.Cancel,
    outref(0),
    Transaction { ..tx, extra_signatories: [buyer] },
  )
}

test ask_buy_rejects_base_service_address() {
  let tx = buy_tx()
  let outputs = list.map(
    tx.outputs,
    fn(output) {
      if output.address.payment_credential == address.VerificationKey(service) {
        Output {
          ..output,
          address: address.from_verification_key(service)
            |> address.with_delegation_key(owner_stake),
        }
      } else {
        output
      }
    },
  )
  !spend_ask(Transaction { ..tx, outputs })
}

test registry_publish_invalid_metadata_hash_fails() fail {
  registry.registry.mint(
    service,
    fee_authorization,
    outref(9),
    registry.Publish {
      collection: policy,
      royalty_bps: 500,
      metadata_hash: #"",
      owner_stake: None,
    },
    registry_hash,
    publish_tx(None),
  )
}

test registry_publish_invalid_owner_stake_fails() fail {
  registry.registry.mint(
    service,
    fee_authorization,
    outref(9),
    registry.Publish {
      collection: policy,
      royalty_bps: 500,
      metadata_hash: #"0000000000000000000000000000000000000000000000000000000000000000",
      owner_stake: Some(#"01"),
    },
    registry_hash,
    publish_tx(None),
  )
}

test registry_transfer_invalid_new_owner_fails() fail {
  let datum: Data = registry_record()
  registry.registry.spend(
    service,
    fee_authorization,
    outref(9),
    Some(datum),
    registry.Transfer { new_owner: #"01", new_owner_stake: None },
    outref(8),
    update_registry_tx(),
  )
}

test registry_noncanonical_script_address_cannot_be_published() {
  let tx = publish_tx(None)
  let outputs = list.map(
    tx.outputs,
    fn(output) {
      if assets.quantity_of(output.value, registry_hash, policy) == 1 {
        Output {
          ..output,
          address: address.from_script(registry_hash)
            |> address.with_delegation_key(owner_stake),
        }
      } else {
        output
      }
    },
  )
  !publish(Transaction { ..tx, outputs })
}

// The ten-item diagnostic intentionally records the unsupported cost.
test ten_item_cart_execution_budget() {
  cart_execution(10)
}

test ask_buy_rejects_each_duplicated_required_payment_role() {
  let tx = buy_tx()
  list.all(
    tx.outputs,
    fn(output) {
      !spend_ask(Transaction { ..tx, outputs: [output, ..tx.outputs] })
    },
  )
}

fn buy_with_seller_datum(raw: Data) -> Bool {
  let tx = buy_tx()
  expect [paid, ..rest] = tx.outputs
  spend_ask(
    Transaction {
      ..tx,
      outputs: [Output { ..paid, datum: InlineDatum(raw) }, ..rest],
    },
  )
}

test ask_buy_malformed_tags_cannot_replace_a_payment() {
  let reference: Data = outref(0)
  let seller_role: Data = settlement.Seller
  let zero: Data = 0
  let invalid: List<Data> = [
    zero,
    builtin.b_data(#"00"),
    builtin.list_data([]),
    builtin.constr_data(0, []),
    builtin.constr_data(0, [reference]),
    builtin.constr_data(0, [reference, seller_role, zero]),
    builtin.constr_data(1, [reference, seller_role]),
    builtin.constr_data(0, [zero, seller_role]),
    builtin.constr_data(0, [reference, zero]),
    builtin.constr_data(0, [reference, builtin.constr_data(0, [zero])]),
    builtin.constr_data(0, [reference, builtin.constr_data(6, [])]),
  ]
  list.all(invalid, fn(raw) { !buy_with_seller_datum(raw) })
}

test ask_buy_ignores_unrelated_malformed_datum() {
  let tx = buy_tx()
  let unrelated = Output {
    address: address.from_verification_key(buyer),
    value: assets.from_lovelace(2_000_000),
    datum: InlineDatum(builtin.constr_data(0, [builtin.i_data(0)])),
    reference_script: None,
  }
  spend_ask(Transaction { ..tx, outputs: [unrelated, ..tx.outputs] })
}

fn without_service(tx: Transaction) -> Transaction {
  Transaction {
    ..tx,
    outputs: list.filter(
      tx.outputs,
      fn(output) {
        when output.datum is {
          InlineDatum(raw) -> raw != settlement.service_tag()
          _ -> True
        }
      },
    ),
  }
}

test holder_waiver_requires_dedicated_signer_and_preserves_settlement() {
  let waived = without_service(buy_tx())
  let authorized = Transaction {
    ..waived,
    extra_signatories: [buyer, fee_authorization],
  }
  !spend_ask(waived) && spend_ask(authorized) && !spend_ask(
    Transaction { ..authorized, extra_signatories: [fee_authorization] },
  ) && !spend_ask(
    Transaction {
      ..authorized,
      outputs: list.filter(
        authorized.outputs,
        fn(output) {
          output.address.payment_credential != address.VerificationKey(seller)
        },
      ),
    },
  )
}

test holder_one_ada_requires_signer_and_rejects_duplicate_markers() {
  let tx = buy_tx()
  let discounted = Transaction {
    ..tx,
    outputs: list.map(
      tx.outputs,
      fn(output) {
        when output.datum is {
          InlineDatum(raw) ->
            if raw == settlement.service_tag() {
              Output { ..output, value: assets.from_lovelace(1_000_000) }
            } else {
              output
            }
          _ -> output
        }
      },
    ),
  }
  let authorized = Transaction {
    ..discounted,
    extra_signatories: [buyer, fee_authorization],
  }
  !spend_ask(discounted) && spend_ask(authorized) && !spend_ask(
    Transaction {
      ..authorized,
      outputs: [service_output(outref(0)), ..authorized.outputs],
    },
  )
}

test holder_waiver_never_replaces_bid_refund_or_owner_signer() {
  let tx = Transaction {
    ..transaction.placeholder,
    inputs: [bid_input()],
    extra_signatories: [buyer, fee_authorization],
    outputs: [payment(outref(1), settlement.Refund, buyer, None, 100_000_000)],
  }
  bid.bid.spend(
    service,
    fee_authorization,
    ask_hash,
    registry_hash,
    Some(bid_datum()),
    bids.Cancel,
    outref(1),
    tx,
  ) && !bid.bid.spend(
    service,
    fee_authorization,
    ask_hash,
    registry_hash,
    Some(bid_datum()),
    bids.Cancel,
    outref(1),
    Transaction { ..tx, outputs: [] },
  )
}

test holder_waiver_covers_registry_spend_but_never_owner_authorization() {
  let waived = without_service(update_registry_tx())
  let authorized = Transaction {
    ..waived,
    extra_signatories: [owner, fee_authorization],
  }
  !update_registry(waived) && update_registry(authorized)
}

test holder_waiver_covers_bid_accept_but_never_missing_owner_settlement() {
  let waived = without_service(accept_tx())
  let authorized = Transaction {
    ..waived,
    extra_signatories: [seller, fee_authorization],
  }
  !accept_bid(waived) && accept_bid(authorized) && !accept_bid(
    Transaction {
      ..authorized,
      outputs: list.filter(
        authorized.outputs,
        fn(output) {
          output.address.payment_credential != address.VerificationKey(seller)
        },
      ),
    },
  )
}
