use aiken/crypto.{VerificationKeyHash}
use cardano/assets.{PolicyId, Value}
use cardano/assets

/// Per-asset bids lock ADA against one NFT. Collection bids lock ADA against
/// any NFT under the policy. Datum has no seller: listing on Ask does not
/// change ownership, and a later buy does not cancel the bid. Whoever currently
/// holds a matching NFT (wallet after a sale, or the lister while it sits on
/// the Ask script) can accept or reject.
pub type BidKind {
  Asset { policy_id: PolicyId, asset_name: ByteArray }
  Collection { policy_id: PolicyId }
}

pub type BidDatum {
  offeror: VerificationKeyHash,
  amount: Int,
  kind: BidKind,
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

/// Reject is the current holder walking the bid off the book. The NFT must
/// appear in a spent input so a stranger cannot grief the offeror.
pub fn reject_ok(
  holder_present: Bool,
  service_paid: Bool,
  refunded: Bool,
) -> Bool {
  holder_present && service_paid && refunded
}

/// Accept pays the 2 ADA service and delivers a matching NFT to the offeror.
pub fn accept_ok(
  amount: Int,
  service_paid: Bool,
  nft_to_offeror: Bool,
) -> Bool {
  amount_ok(amount) && service_paid && nft_to_offeror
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

test reject_requires_the_holder_service_and_refund() {
  reject_ok(True, True, True)
    && !reject_ok(False, True, True)
    && !reject_ok(True, False, True)
    && !reject_ok(True, True, False)
}

test accept_requires_positive_amount_service_and_nft() {
  accept_ok(70_000_000, True, True)
    && !accept_ok(0, True, True)
    && !accept_ok(-5, True, True)
    && !accept_ok(70_000_000, False, True)
    && !accept_ok(70_000_000, True, False)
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
  amount_ok(1) && accept_ok(1, True, True)
}
