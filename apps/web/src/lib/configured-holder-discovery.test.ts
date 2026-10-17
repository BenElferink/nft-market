import { afterEach, beforeEach, expect, it, vi } from "vitest";
const api = vi.hoisted(() => ({ config: vi.fn() }));
vi.mock("./public-api", () => ({ publicAPI: { publicConfig: api.config } }));
import { discoverConfiguredHolderHints } from "./configured-holder-discovery";
const policies = ["aa".repeat(28), "bb".repeat(28)];
const categories = policies.map((policyId,index) => ({id:`synthetic-${index}`,policyId,title:`Synthetic ${index}`,nativeScript:"",mintCutoffSlot:1,singleDiscountLovelace:"1000000",batchDiscountLovelace:"5000000"}));
const config = {network:"mainnet",benefits:{network:"mainnet",version:"synthetic-v1",categories}};
const outputs = ["82825820cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc0082581d6111111111111111111111111111111111111111111111111111111111821a002dc6c0a1581caaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1410101", "82825820cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc0182581d6111111111111111111111111111111111111111111111111111111111821a002dc6c0a1581cbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbba1410101"];
beforeEach(()=>{api.config.mockResolvedValue(config);});
afterEach(()=>vi.clearAllMocks());
it("discovers both synthetic enabled policies from fresh network-matched public configuration",async()=>{
 const getUtxos=vi.fn(async()=>outputs);const found=await discoverConfiguredHolderHints(getUtxos);
 expect(found.map(row=>row.unit)).toEqual(policies.map(policy=>policy+"01"));expect(found.map(row=>row.outRef.index)).toEqual([0,1]);expect(getUtxos).toHaveBeenCalledTimes(1);
 expect(api.config).toHaveBeenCalledWith({signal:undefined,deadlineMs:10000,cache:"no-store"});
});
it.each([
 {network:"preprod",benefits:config.benefits},
 {...config,benefits:{...config.benefits,network:"preprod"}},
 {...config,benefits:{...config.benefits,categories:[...categories,categories[0]]}},
 {...config,benefits:{...config.benefits,categories:[categories[0],categories[0]]}},
 {...config,benefits:{...config.benefits,categories:[{...categories[0],policyId:"invalid"}]}},
])("rejects invalid or mismatched public configuration before wallet discovery",async bad=>{
 api.config.mockResolvedValue(bad);const getUtxos=vi.fn(async()=>outputs);await expect(discoverConfiguredHolderHints(getUtxos)).rejects.toThrow(/configuration/);expect(getUtxos).not.toHaveBeenCalled();
});
it("does not query the wallet when no categories are enabled",async()=>{
 api.config.mockResolvedValue({...config,benefits:{...config.benefits,categories:[]}});const getUtxos=vi.fn(async()=>outputs);await expect(discoverConfiguredHolderHints(getUtxos)).resolves.toEqual([]);expect(getUtxos).not.toHaveBeenCalled();
});
it("ignores wallet outputs returned after cancellation",async()=>{
 const controller=new AbortController();const getUtxos=vi.fn(async()=>{controller.abort();return outputs;});await expect(discoverConfiguredHolderHints(getUtxos,controller.signal)).rejects.toMatchObject({name:"AbortError"});
});
