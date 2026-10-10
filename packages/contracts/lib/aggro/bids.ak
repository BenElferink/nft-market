use aiken/crypto.{VerificationKeyHash}
use cardano/assets.{PolicyId, Value}
use cardano/assets

/// Per-asset bids lock ADA against one NFT. Collection bids lock ADA against
/// any NFT under the policy. The current owner must authorize acceptance;
/// only per-asset bids can be rejected by their NFT owner.
pub type BidKind {
  Asset { policy_id: PolicyId, asset_name: ByteArray }
  Collection { policy_id: PolicyId }
}

pub type BidDatum {
  offeror: VerificationKeyHash,
  amount: Int,
  kind: BidKind,
  /// Stake key of the offeror's base address. None is an enterprise address.
  stake: Option<VerificationKeyHash>,
}

pub type BidRedeemer {
  Cancel
  Reject
  Accept
}

pub fn amount_ok(amount: Int) -> Bool {
  amount > 0
}

pub fn cancel_ok(
  offeror_signed: Bool,
  service_paid: Bool,
  refunded: Bool,
) -> Bool {
  offeror_signed && service_paid && refunded
}

/// Reject is only for per-asset bids and requires the owner to authorize it.
pub fn reject_ok(
  kind: BidKind,
  owner_signed: Bool,
  service_paid: Bool,
  refunded: Bool,
) -> Bool {
  is_asset_kind(kind) && owner_signed && service_paid && refunded
}

/// Accept delivers the NFT, pays the holder their share of `amount`, and
/// charges the service fee on top. `input_lovelace` must equal the datum.
pub fn accept_ok(
  amount: Int,
  input_lovelace: Int,
  service_paid: Bool,
  nft_to_offeror: Bool,
  owner_paid: Bool,
  owner_signed: Bool,
) -> Bool {
  amount_ok(amount) && input_lovelace == amount && service_paid && nft_to_offeror && owner_paid && owner_signed
}

pub fn is_asset_kind(kind: BidKind) -> Bool {
  when kind is {
    Asset { .. } -> True
    Collection { .. } -> False
  }
}

/// Asset bids need that exact NFT; collection bids need any NFT of the policy.
pub fn value_holds_kind(value: Value, kind: BidKind) -> Bool {
  when kind is {
    Asset { policy_id, asset_name } ->
      assets.has_nft(value, policy_id, asset_name)
    Collection { policy_id } -> assets.has_any_nft(value, policy_id)
  }
}

fn sample_policy() -> PolicyId {
  #"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
}

fn other_policy() -> PolicyId {
  #"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
}

fn alpha_name() -> ByteArray {
  #"416c706861"
}

fn alpha_value() -> Value {
  assets.from_lovelace(2_000_000)
    |> assets.add(sample_policy(), alpha_name(), 1)
}

test amount_ok_requires_a_positive_lock() {
  amount_ok(1) && amount_ok(70_000_000) && !amount_ok(0) && !amount_ok(-1)
}

test cancel_requires_offeror_signature_service_and_refund() {
  cancel_ok(True, True, True)
    && !cancel_ok(False, True, True)
    && !cancel_ok(True, False, True)
    && !cancel_ok(True, True, False)
}

test reject_requires_asset_owner_service_and_refund() {
  let asset = Asset { policy_id: sample_policy(), asset_name: alpha_name() }
  let collection = Collection { policy_id: sample_policy() }
  reject_ok(asset, True, True, True)
    && !reject_ok(asset, False, True, True)
    && !reject_ok(asset, True, False, True)
    && !reject_ok(asset, True, True, False)
    && !reject_ok(collection, True, True, True)
}

test accept_requires_the_locked_amount_and_the_holder_payment() {
  accept_ok(70_000_000, 70_000_000, True, True, True, True)
    && !accept_ok(0, 0, True, True, True, True)
    && !accept_ok(70_000_000, 1_000_000, True, True, True, True)
    && !accept_ok(70_000_000, 70_000_000, False, True, True, True)
    && !accept_ok(70_000_000, 70_000_000, True, False, True, True)
    && !accept_ok(70_000_000, 70_000_000, True, True, False, True)
    && !accept_ok(70_000_000, 70_000_000, True, True, True, False)
}

test asset_kind_is_not_a_collection_kind() {
  is_asset_kind(Asset { policy_id: sample_policy(), asset_name: alpha_name() })
    && !is_asset_kind(Collection { policy_id: sample_policy() })
}

test asset_kind_matches_only_that_nft() {
  let kind =
    Asset { policy_id: sample_policy(), asset_name: alpha_name() }
  value_holds_kind(alpha_value(), kind)
    && !value_holds_kind(
         alpha_value(),
         Asset { policy_id: sample_policy(), asset_name: #"00" },
       )
    && !value_holds_kind(
         alpha_value(),
         Asset { policy_id: other_policy(), asset_name: alpha_name() },
       )
}

test collection_kind_matches_any_nft_of_the_policy() {
  let kind = Collection { policy_id: sample_policy() }
  value_holds_kind(alpha_value(), kind)
    && value_holds_kind(
         assets.from_lovelace(2_000_000)
           |> assets.add(sample_policy(), #"01", 1),
         kind,
       )
    && !value_holds_kind(
         assets.from_lovelace(2_000_000)
           |> assets.add(other_policy(), alpha_name(), 1),
         kind,
       )
}

test ada_only_value_fills_neither_kind() {
  let ada = assets.from_lovelace(70_000_000)
  !value_holds_kind(
    ada,
    Asset { policy_id: sample_policy(), asset_name: alpha_name() },
  )
    && !value_holds_kind(ada, Collection { policy_id: sample_policy() })
}

test token_quantity_does_not_fill_an_nft_bid() {
  let token =
    assets.from_lovelace(2_000_000)
      |> assets.add(sample_policy(), alpha_name(), 50)
  !value_holds_kind(
    token,
    Asset { policy_id: sample_policy(), asset_name: alpha_name() },
  )
    && !value_holds_kind(token, Collection { policy_id: sample_policy() })
}

test one_lovelace_asset_offer_is_a_valid_lock() {
  amount_ok(1) && accept_ok(1, 1, True, True, True, True)
}
