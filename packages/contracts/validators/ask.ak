use aiken/collection/list
use aiken/crypto.{VerificationKeyHash}
use aggro/assets as aggro_assets
use aggro/fees
use cardano/assets.{PolicyId}
use cardano/assets
use cardano/script_context.{ScriptContext}
use cardano/transaction.{
  InlineDatum, Input, OutputReference, Transaction,
}

pub type AskDatum {
  seller: VerificationKeyHash,
  policy_id: PolicyId,
  asset_name: ByteArray,
  price: Int,
}

pub type AskRedeemer {
  Cancel
  Update { new_price: Int }
  Buy
}

pub type RegistryDatum {
  policy_id: PolicyId,
  owner: VerificationKeyHash,
  royalty_bps: Int,
}

fn signed_by(self: Transaction, pkh: VerificationKeyHash) -> Bool {
  list.has(self.extra_signatories, pkh)
}

fn own_quantity(
  self: Transaction,
  own_ref: OutputReference,
  policy_id: PolicyId,
  asset_name: ByteArray,
) -> Int {
  when list.find(
    self.inputs,
    fn(input: Input) { input.output_reference == own_ref },
  ) is {
    Some(input) -> assets.quantity_of(input.output.value, policy_id, asset_name)
    None -> 0
  }
}

fn registry_for(self: Transaction, policy_id: PolicyId) -> Option<RegistryDatum> {
  let found =
    list.find(
      self.reference_inputs,
      fn(input: Input) {
        when input.output.datum is {
          InlineDatum(raw) -> {
            expect registry: RegistryDatum = raw
            registry.policy_id == policy_id
          }
          _ -> False
        }
      },
    )
  when found is {
    Some(input) ->
      when input.output.datum is {
        InlineDatum(raw) -> {
          expect registry: RegistryDatum = raw
          Some(registry)
        }
        _ -> None
      }
    None -> None
  }
}

validator ask(service: VerificationKeyHash, default_owner: VerificationKeyHash) {
  spend(
    datum: Option<AskDatum>,
    redeemer: AskRedeemer,
    own_ref: OutputReference,
    self: Transaction,
  ) {
    expect Some(AskDatum { seller, policy_id, asset_name, price }) = datum
    let qty = own_quantity(self, own_ref, policy_id, asset_name)

    when redeemer is {
      Cancel ->
        signed_by(self, seller) && fees.paid_to_key(
          self.outputs,
          service,
          fees.tx_service_fee,
        )
      Update { new_price } ->
        signed_by(self, seller) && new_price > 0 && aggro_assets.ask_qty_ok(qty) && fees.paid_to_key(
          self.outputs,
          service,
          fees.tx_service_fee,
        )
      Buy -> {
        let registry = registry_for(self, policy_id)
        let royalty_bps =
          when registry is {
            Some(r) -> r.royalty_bps
            None -> 0
          }
        let royalty_pkh =
          when registry is {
            Some(r) -> r.owner
            None -> default_owner
          }
        let royalty = fees.royalty_amount(price, royalty_bps)
        let seller_gets = fees.seller_proceeds(price, royalty_bps)
        let service_gets = fees.sale_service()
        and {
          aggro_assets.ask_qty_ok(qty),
          fees.sale_ok(price, royalty_bps),
          fees.paid_to_key(self.outputs, seller, seller_gets),
          fees.paid_to_key(self.outputs, service, service_gets),
          if royalty > 0 {
            fees.paid_to_key(self.outputs, royalty_pkh, royalty)
          } else {
            True
          },
        }
      }
    }
  }

  else(_ctx: ScriptContext) {
    False
  }
}
