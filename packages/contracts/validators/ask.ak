use aggro/asks.{AskDatum}
use aggro/assets as aggro_assets
use aggro/fees
use aggro/royalty
use aggro/settlement
use aiken/collection/list
use aiken/crypto.{ScriptHash, VerificationKeyHash}
use cardano/address.{Script}
use cardano/assets.{PolicyId}
use cardano/script_context.{ScriptContext}
use cardano/transaction.{InlineDatum, Input, OutputReference, Transaction}

pub type AskRedeemer {
  Cancel
  Update { new_price: Int }
  /// `buyer` must sign. `buyer_stake` pins the NFT to that base address.
  Buy { buyer: VerificationKeyHash, buyer_stake: Option<VerificationKeyHash> }
}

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

fn own_script(self: Transaction, own_ref: OutputReference) -> ScriptHash {
  let input = own_input(self, own_ref)
  expect Script(hash) = input.output.address.payment_credential
  hash
}

fn continuing_ask(
  self: Transaction,
  own_ref: OutputReference,
  seller: VerificationKeyHash,
  policy_id: PolicyId,
  asset_name: ByteArray,
  stake: Option<VerificationKeyHash>,
  new_price: Int,
  max_royalty_bps: Int,
) -> Bool {
  let spent = own_input(self, own_ref)
  let script = own_script(self, own_ref)
  let matches = list.filter(
    self.outputs,
    fn(output) {
      when output.address.payment_credential is {
        Script(hash) ->
          if hash != script {
            False
          } else {
            when output.datum is {
              InlineDatum(raw) ->
                if raw is next: AskDatum {
                  output.value == spent.output.value && next.max_royalty_bps == max_royalty_bps && next.seller == seller && next.policy_id == policy_id && next.asset_name == asset_name && next.stake == stake && next.price == new_price && next.continuation == Some(
                    own_ref,
                  ) && output.address.stake_credential == spent.output.address.stake_credential
                } else {
                  False
                }
              _ -> False
            }
          }
        _ -> False
      }
    },
  )
  list.length(matches) == 1
}

validator ask(
  service: VerificationKeyHash,
  fee_authorization: VerificationKeyHash,
  registry_hash: ScriptHash,
) {
  spend(
    datum: Option<AskDatum>,
    redeemer: AskRedeemer,
    own_ref: OutputReference,
    self: Transaction,
  ) {
    expect Some(datum) = datum
    let
        AskDatum {
          seller,
          policy_id,
          asset_name,
          price,
          stake,
          max_royalty_bps,
          ..
        }
      = datum
    let spent = own_input(self, own_ref)
    let qty = assets.quantity_of(spent.output.value, policy_id, asset_name)
    let deposit = assets.lovelace_of(spent.output.value)

    when redeemer is {
      Cancel ->
        signed_by(self, seller) && fees.service_authorized(
          self,
          service,
          fee_authorization,
        )
      Update { new_price } ->
        signed_by(self, seller) && new_price > 0 && aggro_assets.ask_qty_ok(qty) && fees.service_authorized(
          self,
          service,
          fee_authorization,
        ) && continuing_ask(
          self,
          own_ref,
          seller,
          policy_id,
          asset_name,
          stake,
          new_price,
          max_royalty_bps,
        )
      Buy { buyer, buyer_stake } -> {
        expect Some(record) = royalty.registry_for(
          self,
          registry_hash,
          policy_id,
        )
        let royalty = fees.royalty_amount(price, record.royalty_bps)
        let seller_gets = price - royalty
        and {
          royalty.bps_ok(max_royalty_bps),
          record.royalty_bps <= max_royalty_bps,
          aggro_assets.ask_qty_ok(qty),
          assets.quantity_of(self.mint, policy_id, asset_name) == 0,
          list.foldl(
            self.inputs,
            0,
            fn(input, total) {
              total + assets.quantity_of(
                input.output.value,
                policy_id,
                asset_name,
              )
            },
          ) == qty,
          price > 0 && seller_gets > 0,
          signed_by(self, buyer),
          settlement.sale_with_tags(
            self.outputs,
            own_ref,
            seller,
            stake,
            seller_gets + deposit,
            record.owner,
            record.owner_stake,
            royalty,
            buyer,
            buyer_stake,
            policy_id,
            asset_name,
            qty,
            spent.output.value,
            service,
            if list.has(self.extra_signatories, fee_authorization) {
              0
            } else {
              fees.tx_service_fee
            },
          ),
        }
      }
    }
  }

  else(_ctx: ScriptContext) {
    False
  }
}
