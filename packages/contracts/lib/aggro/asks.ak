use aiken/crypto.{VerificationKeyHash}
use cardano/assets.{PolicyId}

/// Datum for an Aggro Ask. Bid settlement uses seller to verify that the
/// current owner chose to accept or reject an asset offer while listed.
pub type AskDatum {
  AskDatum {
    seller: VerificationKeyHash,
    policy_id: PolicyId,
    asset_name: ByteArray,
    price: Int,
    /// Stake key of the seller's base address. None is an enterprise address.
    stake: Option<VerificationKeyHash>,
  }
}
