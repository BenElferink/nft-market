import {escrowContribution} from "@aggro/tx";
import type {TxIntent} from "@aggro/types";

// The private confirmation still retains the full source ADA contribution.
// Only escrow represented in debit rows is subtracted from displayed debits;
// JOB's separately disclosed info-only source refund already excludes it.
export function buyDebitEscrowContribution(intent:TxIntent):bigint{
 const locked=escrowContribution(intent);if(intent.build?.action!=="buy")return locked;
 let informational=0n;const used=new Set<number>();
 for(const listing of intent.build.listings){if(listing.marketProfile!=="jab-legacy"||!listing.marketTerms)continue;const escrow=listing.marketTerms.escrowLovelace;if(!/^(0|[1-9][0-9]*)$/.test(escrow))continue;
  const index=intent.payouts.findIndex((p,i)=>!used.has(i)&&p.label==="Source escrow returned to owner"&&p.side==="info"&&p.address===listing.seller&&p.lovelace===escrow);
  if(index>=0){used.add(index);informational+=BigInt(escrow);}
 }
 if(informational>locked)throw new Error("Informational source refund exceeds confirmed escrow.");
 return locked-informational;
}
