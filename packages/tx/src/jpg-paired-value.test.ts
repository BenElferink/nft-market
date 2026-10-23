import { describe,expect,it } from "vitest";
import rawProtocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
const protocol:ProtocolParameters={...rawProtocol,keyDeposit:BigInt(rawProtocol.keyDeposit),poolDeposit:BigInt(rawProtocol.poolDeposit),drepDeposit:BigInt(rawProtocol.drepDeposit),govActionDeposit:BigInt(rawProtocol.govActionDeposit),maxTxExMem:BigInt(rawProtocol.maxTxExMem),maxTxExSteps:BigInt(rawProtocol.maxTxExSteps),coinsPerUtxoByte:BigInt(rawProtocol.coinsPerUtxoByte)};
import { actor,policy,unit,jpgPairFixture } from "../test-fixtures/jpg-paired-value-ui.ts";
import { planJpgPairedValue } from "./jpg-paired-value.ts";
import { isJpgGeneralBuild } from "./jpg-general-browser-flow.ts";
import { assertMarketOrderManifest } from "./market-order-manifest.ts";

describe("paired JPG source arithmetic",()=>{
 it("advertised singleton manifests do not change legacy buy dispatch",()=>{const f=jpgPairFixture(),listing={...f.listing};expect(isJpgGeneralBuild({action:"buy",listings:[listing]})).toBe(false);listing.marketOrder={...listing.marketOrder!,sourceAllocations:[{role:"taker",address:actor,value:{lovelace:"0",assets:listing.marketOrder!.offered}},{role:"maker",address:actor,value:{lovelace:"4000000",assets:[]}}]};expect(isJpgGeneralBuild({action:"buy",listings:[listing]})).toBe(true);});
 it("counts source7 once across exact7 plus wildcard3 and refunds all incidental Value",()=>{const f=jpgPairFixture(),p=planJpgPairedValue(f.askSource,f.offerSource,actor,protocol,[{payoutIndex:0,policyId:policy,assets:[{unit,quantity:"3"}]}]);expect(p.walletAssets).toEqual([{unit,quantity:"3"}]);expect(p.refundAssets).toEqual([{unit:f.incidental,quantity:"18446744073709551615"}]);expect(p.askManifest.sourceAllocations?.at(-1)?.value.lovelace).toBe("4000000");expect(p.seller).toBe(91000000n);});
 it("binds multi-input funding aboveWord64 without widening physical sources or allocations",()=>{const f=jpgPairFixture(2n*0xffffffffffffffffn,0n),p=planJpgPairedValue(f.askSource,f.offerSource,actor,protocol);expect(BigInt(p.walletAssets[0]!.quantity)).toBeGreaterThan(0xffffffffffffffffn);const noFunding=structuredClone(p.askManifest);delete noFunding.walletFunding;expect(()=>assertMarketOrderManifest(noFunding)).toThrow();const source=structuredClone(p.askManifest);source.source.value.assets![0]!.quantity="18446744073709551616";expect(()=>assertMarketOrderManifest(source)).toThrow();const allocated=structuredClone(p.askManifest);allocated.sourceAllocations![0]!.value.assets![0]!.quantity="18446744073709551616";expect(()=>assertMarketOrderManifest(allocated)).toThrow();});
});
