use aiken/crypto.{VerificationKeyHash}
use cardano/assets.{PolicyId}
use cardano/transaction.{OutputReference}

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
    /// Previous spent Ask outref. None for a new listing; Some for an update.
    continuation: Option<OutputReference>,
    /// Seller-authorized royalty ceiling, fixed for the lifetime of this Ask.
    max_royalty_bps: Int,
  }
}
