// @vitest-environment node
import { Address, Assets, Bytes, Data, DatumHash, InlineDatum, KeyHash, PlutusV2, PrivateKey, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import releases from "../test-fixtures/releases.json";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx } from "./build-tx.ts";
import { transactionRedeemers } from "./datum-witness.ts";
import { JAB_INSTANT_BUY_HASH, JAB_OFFER_HASH, JAB_STAKE_HASHES, JAB_TREASURY_HASH, JAB_TREASURY_POLICY, jabAddressToBech32 } from "./jab-market.ts";
import { registryDatum } from "./plutus-data.ts";
import { makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { addressFromPaymentStake } from "./scripts.ts";

// Current proofs exercise the production catalog without capability overrides.
// Public ledger bytes returned by Koios script_info. Both PlutusV2-language
// hashes are asserted below. Contract source: JamOnBread/contract revision
// 9b67ca4b103bfded5417a89bd0f148fb1efc7f3d; applied deployment parameters:
// contract-lib a1ad5cb1e9174e7bc68a4d1e939229e9f8290a47/data_mainnet.ts.
// These are deployed programs, rather than stand-in validators or SDK mocks.
const deployed: Record<string, string> = {
  "f93ccc5c684e2d936d6a5b21fb54fa14de86c62adccf916f31d0bf95": "590d6801000033332323232323232232232223232323232322322533301032325333012300a3013375400226464646464a66602e602060306ea80044c94ccc060c040c064dd5005899299980c9809180d1baa00113232330010013758604060426042604260426042604260426042603a6ea8c018c074dd500611299980f8008a50132533301d3371e6eb8c08800801052889980180180098110009bae301e301b37540022940c00cc068dd51801980d1baa0121323232323232323232325333022337126eb4c024c090dd500e0008a99981119b884820225e8dd6980498121baa01c1533302233323001001222533302800214a22a6660506056004266e24cdc00009bad301030273754605400490504e008999801801981580119b80001375a6020604e6ea8c0a8008029200013253330233322323300100100922533302a00114a2264a6660506466e24dd6981580099b81332232533302c3025302d375400226464a66605c66ebcdd319198008009bab301f3031375400644a666066002297adef6c6013232323253330343371e911000021003133038337606ea4008dd3000998030030019bab3035003375c6066004606e004606a002980101a000100116300d3756603a605e6ea8004c0c4c0b8dd50008a40006602e0044a666058666012602e605c6ea80040a80a04cdd7980818171baa0013374a90021981800125eb805281bac300d302b375400a6054002664464a666058604a605a6ea80044c030dd5980e18171baa301c302e37546062605c6ea800452000330170022533302c3330093017302e37546038605c6ea80040a80a04cdd7980818171baa301c302e375400266e952004330300024bd700a503758602860566ea8014c0a8004c0b40084cc00c00c0045281816800911299981319baf30113028375400666e9520023302a375200497ae013300400123375e602e60526ea8010c050cc0ac0052f5c02940c038c094dd500a0a99981199999111198028021299981419baf3013302a37540020082a666050604260526ea800c4c94ccc0a4cdc4a40046660146eacc064c0acdd50011bae302e001375c605c605e002266e2400cc024dd5980c98159baa00214a060546ea8c0b4c0a8dd50018a9998141998142999815992999814981098151baa00114bd6f7b63009bab302e302b3754002660146eacc060c0a8dd50009bae302d302a375400629445282504a2266e24008c020dd5980c18151baa00114a02940dd6180398129baa300e30253754028601c604a6ea8074c0a0c0a4c0a4c0a4c0a4c094dd500e99b81002375a6014604a6ea80744cc88c8cc00400400c894ccc0a8004528899192999814a99981499baf3014302b375400402e29444cdd7980a18159baa3014302b3754603260566ea80080144cc01001000454ccc0a4c088c0a8dd5180a18159baa3014302b3754603260566ea80084cc01001000458c0b8008c0b0004dd6180718129baa300e3025375402866e95200233027375204297ae014a0294088c8cc00400400c894ccc0a40045280992999813980218160010a51133003003001302c00114a0294052818009bab301130233754014466600400291100488100222325333023301b302437540022900009bad30283025375400264a666046603660486ea8004530103d87a80001323300100137566052604c6ea8008894ccc0a0004530103d87a8000132323253330283371e00e6eb8c0a400c4c054cc0b0dd4000a5eb804cc014014008dd6981480118160011815000998020018011119198008008019129998128008a60103d87a8000132323253330253371e00c6eb8c09800c4c048cc0a4dd3000a5eb804cc014014008dd59813001181480118138009bab301e33332222323376060460026048002a64666044603660466ea80084c8c94ccc0914ccc090cdc424000002266e24cdc00008050030a501325333025301e302637540022a66604a66ebcc0a8c09cdd5181518139baa00130103027375400c266ec0dd30041ba8300400b1337606e98ccc028020c054c09cdd50018011ba8337026008004016266ec0dd3199805004180a98139baa003002375066e04c01000802cc050c098dd50010b19b833370400a6eb4c038c094dd5000a41413802604e60486ea80084cdd81ba6005375060020106e0400cc8c8ccc004004ccc8894ccc088c06cc08cdd50010999803801981398121baa00200110033330043330044bd6f7b63000d19299981019b884830268300044004520c09a0c337066004906807a41413802601e60426ea8064cdc19801241403e90504e00980198109baa01933706600490500fa4141380200e444a666048002200426466600800866600e006602460486ea8004cdc1980299b83337049048271bad300d3024375400290504e00a414138026050004604c0026e0800cdd69802180f9baa0173008301f375402e604460466046604660466046603e6ea805c8c088c08cc08c004888c8cc004004010894ccc080cdc4240000062a66604600226604866ec0010dd4001a5eb7bdb1804c8c94ccc088cdd7981180100309981319bb0006375066e00dd6981200100280089981300119802002000981380118128008b19b83337046eb4c004c070dd500a241e80690504e009180f9810181018100009bac301d301a37540166038603a60326ea8c070c064dd50008b198011bac300130183754600260306ea801c8cdd79801180c9baa0010052301b00122323300100100322533301b00114c0103d87a800013232533301a3005002130073301e0024bd70099802002000980f801180e8009ba548000c05cc050dd50008a503001301337540044602c602e00229309b2b192999807980400089919299980a180b80109924c646600200200444a66602c00229309919801801980d00119299980a1806980a9baa001132323232533301b301e002132498c03400458c070004c070008dd6980d000980b1baa001163018001163758602a00260226ea800854ccc03cc01c00454ccc048c044dd50010a4c2c2c601e6ea80054ccc030c014c034dd50030991919191919191919191919299980d980f0010991919191924c64a66603a602c00226464a666044604a00426493299980f980c18101baa00113232323253330263029002132498c06000458c09c004c09c008dd6981280098109baa00116163023001301f375400c2a66603a602a0022a666040603e6ea80185261616301d375400a64a666038602a00226464a666042604800426493299980f180b980f9baa00113232323253330253028002149858dd7181300098130011bae3024001302037540022c2c6044002603c6ea801c54ccc070c0500044c8c94ccc084c09000852616375c6044002603c6ea801c58c070dd500319299980d980a000899192999810181180109924c60240022c6042002603a6ea802854ccc06cc04c00454ccc078c074dd50050a4c2c2c60366ea8024c038028c03802c58c070004c070008c068004c068008dd6980c000980c001180b000980b001180a000980a001180900098071baa00616232533300d30060011323253330123015002132498c01400458c04c004c03cdd50010a9998069802800899192999809180a80109924ca66601e601060206ea80044c8c8c8c94ccc058c06400852616375a602e002602e0046eb8c054004c044dd50008b0b180980098079baa00216300d37540024a666016600860186ea80044c8c8c8c94ccc048c0540084c8c926325333011300a0011323253330163019002132498c94ccc050c0340044c8c94ccc064c0700084c926300d00116301a001301637540042a66602860180022646464646464a66603a60400042930b1bad301e001301e002375a603800260380046eb4c068004c058dd50010b180a1baa001163017001301337540062a66602260120022a66602860266ea800c526161630113754004600c0062c602600260260046022002601a6ea8004588c94ccc02cc0100044c8c94ccc040c04c00852616375c6022002601a6ea800854ccc02cc00c0044c8c94ccc040c04c00852616375c6022002601a6ea800858c02cdd50009b8748008dc3a40006eb0004dd7000ab9a5573aaae7955cfaba05742ae8930011e581c2ebc898f717d90206abe59b91c5e54fbae8744e16d4abe5a521f8588004c01ff9fd8799fd87a9f581c1e3ef6f3295e88c97a5871b06a5d28ccb588ab150aa7cb86b8db9194ffffd8799fd87a9f581c3a3fd4ba4ccfeab2baf6138b8f058fc755ea60d6e45955694b1080e7ffffd8799fd87a9f581c5671059290d40700a0e9fc57062d233c7fee6f34a6deeef6146a62d0ffffd8799fd87a9f581cfe71e984dff3b560194f7996797ed99004d8cadc35f2a9e6465a3da8ffffd8799fd87a9f581ca0cc2a5387f159b3abd8039280234735379c396b44c97d12f1953e33ffffd8799fd87a9f581cec6abc758d5afa264584ec41c18c806c72f23ed63ce7242e9c00a876ffffd8799fd87a9f581c1602fdafa14ab4a5b9ce11f2764e67daa0057f1afa064cc9682bc4803affffd8799fd87a9f581cb7270c51bfbd729e9ad455fba0895d81c6be9e694b7e9a6ab86363b1ffffd8799fd87a9f581cde83e4278c5667080451998e7d5ac2de4e607591b021eec7752cd4d7ffffd8799fd87a9f581ccedc368fa1e902bc41cfdac0031f7763cad0e35cf614240ee2a5807affffff004c0127d87a9fd8799f581c5d87ebacd1b26282675a61a1cde3e8c64282677739abb58124138e9c05ffff0001",
  "ceb5d9e9b6a10ecea85712a32cd1ecc21245b24af76416855f130c68": "590c2101000033332323232323232232232223232323232322322533301032325333012300a3013375400226464646464a66602e602060306ea80044c94ccc060c040c064dd5005899299980c9809180d1baa00113232330010013758604060426042604260426042604260426042603a6ea8c018c074dd500611299980f8008a50132533301d3371e6eb8c08800801052889980180180098110009bae301e301b37540022940c00cc068dd51801980d1baa012132323232323232323232533302233710904044bd1bad3009302437540382a66604466646002002444a666050004294454ccc0a0c0ac0084cdc499b80001375a6020604e6ea8c0a800920a09c011333003003302b002337000026eb4c040c09cdd5181500100524000264a6660466644646600200201044a66605400229444c94ccc0a0c8cdc49bad302b00133702664464a666058604a605a6ea80044c8c94ccc0b8cdd79ba632330010013756603e60626ea800c894ccc0cc00452f5bded8c0264646464a666068602a004200626607066ec0dd48011ba6001330060060033756606a0066eb8c0cc008c0dc008c0d4005300101a000100116300d3756603a605e6ea8004c0c4c0b8dd50008a40006602e0044a666058666012602e605c6ea80040a80a04cdd7980818171baa0013374a90021981800125eb805281bac300d302b375400a6054002664464a666058604a605a6ea80044c030dd5980e18171baa301c302e37546062605c6ea800452000330170022533302c3330093017302e37546038605c6ea80040a80a04cdd7980818171baa301c302e375400266e952004330300024bd700a503758602860566ea8014c0a8004c0b40084cc00c00c0045281816800911299981319baf30113028375400666e9520023302a375200497ae013300400123375e602e60526ea8010c050cc0ac0052f5c02940c038c094dd500a0a9998119991198018011299981319baf301130283754002004266e24014c018dd5980b18141baa00114a06eb0c01cc094dd5180718129baa014300e3025375403a26644646600200200644a66605400229444c8c94ccc0a54ccc0a4cdd7980a18159baa00201714a2266ebcc050c0acdd5180a18159baa3019302b375400400a2660080080022a666052604460546ea8c050c0acdd5180a18159baa3019302b37540042660080080022c605c00460580026eb0c038c094dd5180718129baa0143374a9001198139ba90214bd700a5014a044646600200200644a66605200229404c94ccc09cc010c0b000852889980180180098160008a5014a066e00dd6981180218009bab301130233754014464a666044603460466ea8004520001375a604e60486ea8004c94ccc088c068c08cdd50008a60103d87a80001323300100137566050604a6ea8008894ccc09c004530103d87a8000132323253330273008375c605000626028660566ea00052f5c026600a00a0046eb4c0a0008c0ac008c0a4004c8cc004004008894ccc0980045300103d87a8000132323253330263007375c604e00626026660546e980052f5c026600a00a0046eacc09c008c0a8008c0a0004dc7a45003756603e002666644446466ec0c08c004c0900054c8ccc088c06cc08cdd5001099192999812299981219b88480000044cdc499b8000100a00614a0264a66604a603c604c6ea800454ccc094cdd7981518139baa302a302737540026020604e6ea80184cdd81ba600837506008016266ec0dd3199805004180a98139baa003002375066e04c01000802c4cdd81ba633300a0083015302737540060046ea0cdc09802001005980a18131baa002163370666e08014dd6980718129baa001482827004c09cc090dd5001099bb0374c00a6ea0c004020dc080199191998008009999112999811180d98119baa0021333007003302730243754004002200666600866600897adef6c6001a3253330203371090604d0600088008a4181341866e0cc00920d00f482827004c03cc084dd500c99b833002482807d20a09c0130033021375403266e0cc00920a01f48282700401c8894ccc09000440084c8ccc010010ccc01c00cc048c090dd500099b8330053370666e0920904e375a601a60486ea800520a09c01482827004c0a0008c098004dc10019bad3004301f375402e6010603e6ea805cc088c08cc08cc08cc08cc07cdd500b9181118119811800911191980080080211299981019b884800000c54ccc08c0044cc090cdd80021ba80034bd6f7b63009919299981119baf30230020061330263376000c6ea0cdc01bad30240020050011330260023300400400130270023025001163370666e08dd69800980e1baa014483d00d20a09c012301f3020302030200013758603a60346ea802cc070c074c064dd5180e180c9baa00116330023758600260306ea8c004c060dd5003919baf30023019375400200a4603600244646600200200644a6660360022980103d87a800013232533301a3005002130073301e0024bd70099802002000980f801180e8009ba548000c05cc050dd50008a503001301337540044602c602e00229309b2b192999807980400089919299980a180b80109924c646600200200444a66602c00229309919801801980d00119299980a1806980a9baa001132323232533301b301e002132498c03400458c070004c070008dd6980d000980b1baa001163018001163758602a00260226ea800854ccc03cc01c00454ccc048c044dd50010a4c2c2c601e6ea80054ccc030c014c034dd5003099191919191919191919299980c980e00109919191924c64a666034602600226464a66603e604400426493299980e180a980e9baa00113232323253330233026002132498c05400458c090004c090008dd69811000980f1baa00116163020001301c375400a2a66603460240022a66603a60386ea80145261616301a375400864a666032602400226464a66603c60420042649318080008b180f800980d9baa0081533301930110011533301c301b37540102930b0b180c9baa007300c008300c00916301a001301a002375a60300026030004602c002602c004602800260280046024002601c6ea8018588c94ccc034c0180044c8c94ccc048c0540084c9263005001163013001300f37540042a66601a600a00226464a666024602a004264932999807980418081baa00113232323253330163019002149858dd6980b800980b8011bae3015001301137540022c2c6026002601e6ea800858c034dd500092999805980218061baa0011323232325333012301500213232498c94ccc044c0280044c8c94ccc058c0640084c926325333014300d001132325333019301c002132498c03400458c068004c058dd50010a99980a18060008991919191919299980e98100010a4c2c6eb4c078004c078008dd6980e000980e0011bad301a001301637540042c60286ea800458c05c004c04cdd50018a99980898048008a99980a18099baa00314985858c044dd500118030018b18098009809801180880098069baa00116232533300b30040011323253330103013002149858dd7180880098069baa0021533300b30030011323253330103013002149858dd7180880098069baa00216300b37540026e1d2002370e90001bac001375c002ae6955ceaab9e5573eae815d0aba24c011e581c2ebc898f717d90206abe59b91c5e54fbae8744e16d4abe5a521f8588004c01ff9fd8799fd87a9f581c1e3ef6f3295e88c97a5871b06a5d28ccb588ab150aa7cb86b8db9194ffffd8799fd87a9f581c3a3fd4ba4ccfeab2baf6138b8f058fc755ea60d6e45955694b1080e7ffffd8799fd87a9f581c5671059290d40700a0e9fc57062d233c7fee6f34a6deeef6146a62d0ffffd8799fd87a9f581cfe71e984dff3b560194f7996797ed99004d8cadc35f2a9e6465a3da8ffffd8799fd87a9f581ca0cc2a5387f159b3abd8039280234735379c396b44c97d12f1953e33ffffd8799fd87a9f581cec6abc758d5afa264584ec41c18c806c72f23ed63ce7242e9c00a876ffffd8799fd87a9f581c1602fdafa14ab4a5b9ce11f2764e67daa0057f1afa064cc9682bc4803affffd8799fd87a9f581cb7270c51bfbd729e9ad455fba0895d81c6be9e694b7e9a6ab86363b1ffffd8799fd87a9f581cde83e4278c5667080451998e7d5ac2de4e607591b021eec7752cd4d7ffffd8799fd87a9f581ccedc368fa1e902bc41cfdac0031f7763cad0e35cf614240ee2a5807affffff004c0127d87a9fd8799f581c5d87ebacd1b26282675a61a1cde3e8c64282677739abb58124138e9c05ffff0001"
};

const seed = "11".repeat(32);
const walletKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed)));
const wallet = addressFromPaymentStake(walletKey, "22".repeat(28), "mainnet");
const policy = "ab".repeat(28), name = "41", unit = policy + name;
const seller = addressFromPaymentStake("33".repeat(28), "44".repeat(28), "mainnet");
const c = (index: number, fields: Data.Data[] = []) => new Data.Constr({ index: BigInt(index), fields });
const bytes = (value: string) => Uint8Array.from(Buffer.from(value, "hex"));
const ownerAddress = (key: string) => c(0, [c(0, [bytes(key)]), c(0, [c(0, [c(0, [bytes(key === walletKey ? "22".repeat(28) : "44".repeat(28))])])])]);
const royalty = () => c(0, [c(0, [600n, c(0, [c(0, [c(0, [bytes("55".repeat(28))]), c(1)])])])]);
const withdrawal = () => c(1, [c(0, [bytes(JAB_TREASURY_POLICY), 5n])]);
type Action = "buy" | "unlist" | "migrate" | "accept-offer" | "cancel-offer";

function environment(action: Action, collection = false, hashed = false) {
  const offerAction = action === "accept-offer" || action === "cancel-offer";
  const ownerAction = action === "unlist" || action === "migrate" || action === "cancel-offer";
  const owner = ownerAction ? walletKey : "33".repeat(28);
  const profile = offerAction ? "jab-offer" : "jab-instant-buy", hash = offerAction ? JAB_OFFER_HASH : JAB_INSTANT_BUY_HASH;
  const wanted = collection ? c(1, [bytes(policy)]) : c(0, [c(0, [bytes(policy), bytes(name)])]);
  const data = c(0, [ownerAddress(owner), withdrawal(), c(1), 100_000_000n, ...(offerAction ? [wanted] : []), royalty()]);
  const rawDatum = Data.toCBORHex(data), datumHash = DatumHash.toHex(Data.toDatumHash(data));
  const address = jabAddressToBech32({ payment: { kind: "script", hash }, stake: { kind: "script", hash: JAB_STAKE_HASHES[0]! } });
  const source: PublicUTxO = { txHash: "cc".repeat(32), index: 0, address, lovelace: offerAction ? "102000000" : "3000000", assets: offerAction ? [] : [{ unit, quantity: "1" }], datumType: hashed ? "hash" : "inline", datumHash: hashed ? datumHash : undefined, datum: rawDatum };
  const rows: PublicUTxO[] = [source, { txHash: "aa".repeat(32), index: 0, address: wallet, lovelace: "500000000", assets: [] }, { txHash: "bb".repeat(32), index: 0, address: wallet, lovelace: "50000000", assets: [] }];
  if (offerAction) rows.push({ txHash: "ee".repeat(32), index: 0, address: wallet, lovelace: "3000000", assets: [{ unit, quantity: "1" }] });
  if (action === "migrate") rows.push({ txHash: "dd".repeat(32), index: 0, address: releases.mainnet.scripts.registry.address, lovelace: "3000000", assets: [{ unit: releases.mainnet.scripts.registry.hash + policy, quantity: "1" }], datumType: "inline", datum: Data.toCBORHex(registryDatum({ policyId: policy, ownerVkh: "55".repeat(28), ownerStake: "66".repeat(28), royaltyBps: 500n, metadataHash: "99".repeat(32) })) });
  const listing: Listing = { id: "jab-order", chain: "cardano", venue: "jamonbread", marketProfile: profile, marketAddress: address, utxo: { txHash: source.txHash, index: 0 }, seller: ownerAction ? wallet : seller, priceLovelace: "100000000", name: "JOB NFT", image: "", asset: { policyId: policy, assetName: name, unit, quantity: "1" }, collectionPolicyId: policy };
  const offer: Offer = { id: "jab-offer", chain: "cardano", venue: "jamonbread", marketProfile: profile, marketAddress: address, utxo: listing.utxo, offeror: ownerAction ? wallet : seller, policyId: policy, kind: collection ? "collection" : "asset", ...(collection ? {} : { assetName: name }), amountLovelace: "100000000" };
  const intent: TxIntent = { kind: action, chain: "cardano", venue: "jamonbread", description: "Candidate JOB acceptance proof", aggroService: action === "buy" || action === "migrate", payouts: action === "buy" || action === "migrate" ? [{ address: releases.mainnet.serviceAddress, lovelace: "5000000", label: "Aggro service fee" }] : [], notes: [], build: action === "buy" || action === "unlist" ? { action, listings: [listing] } : action === "migrate" ? { action, listing } : action === "accept-offer" ? { action, offer, assetUnit: unit } : { action, offer } };
  return { action, profile, hash, rows, source, intent, rawDatum, datumHash };
}
function fixture(rows: PublicUTxO[], intent: TxIntent, built?: { cbor: string; hash: string }) {
  return { release: releases.mainnet, request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent, wallet: { changeAddress: wallet, addresses: [wallet] } }, rows, protocol, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), seed: Buffer.from(seed, "hex").toString("base64") };
}
function marker<T>(output: string, prefix: string): T {
  const line = output.split("\n").find(line => line.startsWith(prefix));
  if (!line) throw new Error(output);
  return JSON.parse(line.slice(prefix.length)) as T;
}
type Evaluation = { tag: "spend"; index: number; memory: string; cpu: string };
let harness: ReturnType<typeof createForeignGoHarness>;
const previousRelease = approvedReleases.mainnet;
beforeAll(() => { approvedReleases.mainnet = releases.mainnet as ContractRelease; harness = createForeignGoHarness({}); });
afterAll(() => { harness?.cleanup(); approvedReleases.mainnet = previousRelease; vi.useRealTimers(); });

type BuiltFixture = { env: ReturnType<typeof environment>; intent: TxIntent; built: { cbor: string; hash: string } };
const builtFixtures = new Map<string, BuiltFixture>();
async function build(action: Action, collection = false, hashed = false): Promise<BuiltFixture> {
  vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-21T00:00:00Z"));
  const env = environment(action, collection, hashed);
  const prepared = marker<TxIntent>(await harness.run(fixture(env.rows, env.intent), "TestBrowserForeignPreparedFixture"), "PREPARED_INTENT:");
  let calls = 0;
  const evaluated: string[] = [];
  const api = {
    chainContext: async () => ({ network: "mainnet", slot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), blockSlot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), unixTimeMs: Date.now().toString() }),
    protocol: async () => protocol,
    script: async ({ path }: { path: { hash: string } }) => { const cbor = deployed[path.hash]; if (!cbor) throw new Error("Unapproved test script hash."); return { cbor, language: "PlutusV2" as const }; },
    datum: async ({ path }: { path: { hash: string } }) => { if (path.hash !== env.datumHash) throw new Error("Unknown fixture datum."); return { cbor: env.rawDatum }; },
    utxos: async (input: { body: { address?: string; addresses?: string[]; unit?: string; refs?: Array<{ txHash: string; index: number }> } }) => env.rows.filter(row => input.body.addresses ? input.body.addresses.includes(row.address) : input.body.address ? row.address === input.body.address : input.body.unit ? row.assets.some(asset => asset.unit === input.body.unit) : input.body.refs?.some(ref => ref.txHash === row.txHash && ref.index === row.index)),
    evaluate: async (input: { body: { cbor: string } }) => { calls++; evaluated.push(input.body.cbor); return marker<Evaluation[]>(await harness.run({ cbor: input.body.cbor, rows: env.rows, protocol }, "TestBrowserScriptEvaluationFixture"), "SCRIPT_EVALUATION:"); },
  };
  const built = await buildUnsignedTx({ intent: prepared, wallet: { changeAddress: wallet, addresses: [wallet] }, client: makePublicChainClient(api as unknown as PublicAPI, "mainnet"), network: "mainnet" });
  expect(calls).toBeGreaterThan(0);
  expect(evaluated.at(-1)).toBe(built.cbor);
  const finalUnits = await api.evaluate({ body: { cbor: built.cbor } });
  expect(finalUnits).toHaveLength(1);
  const tx = Transaction.fromCBORHex(built.cbor);
  expect(built.cbor.length / 2).toBeLessThan(protocol.maxTxSize);
  expect(finalUnits.reduce((total, item) => total + BigInt(item.memory), 0n)).toBeLessThan(BigInt(protocol.maxTxExMem));
  expect(finalUnits.reduce((total, item) => total + BigInt(item.cpu), 0n)).toBeLessThan(BigInt(protocol.maxTxExSteps));
  expect(TransactionHash.toHex(TransactionBody.toHash(tx.body))).toBe(built.hash);
  const declared = transactionRedeemers(tx);
  expect(declared).toHaveLength(finalUnits.length);
  for (const measured of finalUnits) {
    const budget = declared.find(item => item.tag === measured.tag && item.index === BigInt(measured.index));
    expect(budget?.exUnits.mem).toBeGreaterThanOrEqual(BigInt(measured.memory));
    expect(budget?.exUnits.steps).toBeGreaterThanOrEqual(BigInt(measured.cpu));
  }
  expect(tx.witnessSet.plutusV2Scripts?.some(script => ScriptHash.toHex(ScriptHash.fromScript(script)) === env.hash)).toBe(true);
  if (hashed) {
    expect(tx.witnessSet.plutusData?.some(data => Data.toCBORHex(data) === env.rawDatum && DatumHash.toHex(Data.toDatumHash(data)) === env.datumHash)).toBe(true);
    expect(env.source.datumType).toBe("hash");
  }
  expect(await harness.run(fixture(env.rows, prepared, built), "TestBrowserProducedTransactionFixture")).toContain("PASS");
  return { env, intent: prepared, built };
}

describe("deployed JOB V2 browser → Go preparation, ledger execution and validation", () => {
  it("authenticates both retained deployed Plutus V2 programs", () => {
    for (const hash of [JAB_INSTANT_BUY_HASH, JAB_OFFER_HASH]) expect(ScriptHash.toHex(ScriptHash.fromScript(new PlutusV2.PlutusV2({ bytes: Bytes.fromHex(deployed[hash]!) })))).toBe(hash);
  });
  it.each([
    ["buy", false, false], ["buy", false, true], ["unlist", false, false], ["migrate", false, false],
    ["accept-offer", false, false], ["accept-offer", true, false], ["cancel-offer", false, false],
  ] as const)("builds and validates %s (collection %s, hash datum %s)", async (action, collection, hashed) => {
    const result = await build(action, collection, hashed);
    const tx = Transaction.fromCBORHex(result.built.cbor);
    const source = result.env.source;
    if (action === "buy") {
      const delivery = tx.body.outputs.filter(out => Assets.getByUnit(out.assets, unit) === 1n);
      expect(delivery).toHaveLength(1);
      expect(Address.toBech32(delivery[0]!.address)).toBe(wallet);
      expect(result.intent.build?.action === "buy" && result.intent.build.listings[0]?.marketTerms?.escrowLovelace).toBe(source.lovelace);
    }
    if (action === "migrate") {
      const migrated = tx.body.outputs.find(out => Assets.getByUnit(out.assets, unit) === 1n);
      expect(migrated && Address.toBech32(migrated.address)).toBe(releases.mainnet.scripts.ask.address);
      expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toContain(walletKey);
    }
    if (action === "accept-offer") {
      const target = tx.body.outputs.filter(out => Assets.getByUnit(out.assets, unit) === 1n);
      expect(target).toHaveLength(1);
      expect(Address.toBech32(target[0]!.address)).toBe(seller);
      expect(Assets.lovelaceOf(target[0]!.assets)).toBe(2_000_000n);
      expect(result.intent.payouts.some(part => part.label === "Additional output funding" && part.side === "debit")).toBe(true);
    }
    if (action === "unlist" || action === "cancel-offer") {
      const returned = tx.body.outputs.find(out => Address.toBech32(out.address) === wallet && Assets.lovelaceOf(out.assets) === BigInt(source.lovelace));
      expect(returned).toBeDefined();
      expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toContain(walletKey);
    }
    builtFixtures.set(`${action}:${hashed}`, result);
  }, 90_000);

  it("rejects underpayment, substituted treasuries and diverted NFTs before private dispatch", async () => {
    const original = builtFixtures.get("buy:false") ?? await build("buy");
    const tx = Transaction.fromCBORHex(original.built.cbor);
    const treasuryIndex = tx.body.outputs.findIndex(out => out.address.paymentCredential?._tag === "ScriptHash" && ScriptHash.toHex(out.address.paymentCredential) === JAB_TREASURY_HASH);
    expect(treasuryIndex).toBeGreaterThan(0);
    const sellerIndex = tx.body.outputs.findIndex(out => Address.toBech32(out.address) === seller);
    const deliveryIndex = tx.body.outputs.findIndex(out => Assets.getByUnit(out.assets, unit) === 1n);
    const mutations: Array<{ name: string; compiledRejects: boolean; mutate: (outputs: TxOut.TransactionOutput[]) => void }> = [
      { name: "seller underpayment", compiledRejects: true, mutate: out => { const value = out[sellerIndex]!; out[sellerIndex] = new TxOut.TransactionOutput({ ...value, assets: Assets.merge(value.assets, Assets.fromLovelace(-1n)) }); } },
      { name: "wrong treasury stake", compiledRejects: true, mutate: out => { const value = out[treasuryIndex]!; out[treasuryIndex] = new TxOut.TransactionOutput({ ...value, address: Address.fromBech32(jabAddressToBech32({ payment: { kind: "script", hash: JAB_TREASURY_HASH }, stake: { kind: "key", hash: JAB_STAKE_HASHES[0]! } })) }); } },
      { name: "substituted treasury datum", compiledRejects: true, mutate: out => { const value = out[treasuryIndex]!; out[treasuryIndex] = new TxOut.TransactionOutput({ ...value, datumOption: new InlineDatum.InlineDatum({ data: c(1, [c(0, [bytes(JAB_TREASURY_POLICY), 6n])]) }) }); } },
      // InstantBuy does not require NFT delivery itself. Independent validation
      // must protect the buyer even when the deployed validator would accept.
      { name: "NFT diverted from buyer", compiledRejects: false, mutate: out => { const value = out[deliveryIndex]!; out[deliveryIndex] = new TxOut.TransactionOutput({ ...value, address: Address.fromBech32(seller) }); } },
    ];
    for (const mutation of mutations) {
      const outputs = [...tx.body.outputs]; mutation.mutate(outputs);
      // Preserve ADA balance so the private validator must reject the altered
      // settlement itself, rather than an incidental conservation failure.
      const originalCoins = tx.body.outputs.reduce((sum, out) => sum + Assets.lovelaceOf(out.assets), 0n);
      const changedCoins = outputs.reduce((sum, out) => sum + Assets.lovelaceOf(out.assets), 0n);
      if (originalCoins !== changedCoins) {
        let index = -1;
        for (let i = outputs.length - 1; i >= 0; i--) if (Address.toBech32(outputs[i]!.address) === wallet && !outputs[i]!.datumOption && Assets.getUnits(outputs[i]!.assets).every(unit => unit === "lovelace")) { index = i; break; }
        if (index < 0) throw new Error("Mutation proof requires ordinary wallet change.");
        const change = outputs[index]!;
        outputs[index] = new TxOut.TransactionOutput({ ...change, assets: Assets.merge(change.assets, Assets.fromLovelace(originalCoins - changedCoins)) });
      }
      const changed = new Transaction.Transaction({ ...tx, body: new TransactionBody.TransactionBody({ ...tx.body, outputs }) });
      const built = { cbor: Transaction.toCBORHex(changed), hash: TransactionHash.toHex(TransactionBody.toHash(changed.body)) };
      await expect(harness.run(fixture(original.env.rows, original.intent, built), "TestBrowserProducedTransactionFixture"), mutation.name).rejects.toThrow();
      if (mutation.compiledRejects) await expect(harness.run({ cbor: built.cbor, rows: original.env.rows, protocol }, "TestBrowserScriptEvaluationFixture"), mutation.name).rejects.toThrow(/rejected/);
      else expect(await harness.run({ cbor: built.cbor, rows: original.env.rows, protocol }, "TestBrowserScriptEvaluationFixture")).toContain("SCRIPT_EVALUATION:");
    }
  }, 90_000);

  it("executes the payment-key cancellation signature requirement", async () => {
    const original = builtFixtures.get("unlist:false") ?? await build("unlist");
    const tx = Transaction.fromCBORHex(original.built.cbor);
    const changed = new Transaction.Transaction({ ...tx, body: new TransactionBody.TransactionBody({ ...tx.body, requiredSigners: undefined }) });
    await expect(harness.run({ cbor: Transaction.toCBORHex(changed), rows: original.env.rows, protocol }, "TestBrowserScriptEvaluationFixture")).rejects.toThrow(/rejected/);
  }, 90_000);

  it("keeps an unapproved contract disabled on the normal Go preparation path", async () => {
    const env = environment("buy");
    const tokhun = jabAddressToBech32({ payment: { kind: "script", hash: "3f44f789aeeabb8059f56cc358f94e2559f81233df464624d865ee3a" }, stake: null });
    env.source.address = tokhun;
    if (env.intent.build?.action !== "buy") throw new Error("Expected buy fixture.");
    env.intent.build.listings[0] = { ...env.intent.build.listings[0]!, venue: "tokhun", marketProfile: "tokhun-v1", marketAddress: tokhun };
    await expect(harness.run(fixture(env.rows, env.intent), "TestBrowserForeignPreparedFixture")).rejects.toThrow(/disabled.*tokhun-v1/);
  }, 90_000);
});
