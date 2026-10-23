import { execFile } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { promisify } from "node:util";
const exec = promisify(execFile);
/** Test-only ledger VM; compiles no transaction authorization hooks and signs nothing. */
export function createCnftBrowserHarness() {
  const directory=mkdtempSync(path.join(tmpdir(),"aggro-cnft-browser-")), binary=path.join(directory,"cnft-cardano.test"), backend=path.resolve(import.meta.dirname,"../../../backend");
  let compile:Promise<void>|undefined, count=0;
  return { async evaluate(input:object) {
    compile ??= exec(process.env.GO_TEST_BINARY ?? "go",["test","-c","-p=2","-o",binary,"./internal/cardano"],{cwd:backend,env:{...process.env,GOMAXPROCS:"2"},timeout:90_000,maxBuffer:4*1024*1024}).then(()=>undefined);
    await compile; const file=path.join(directory,`fixture-${count++}.json`);writeFileSync(file,JSON.stringify(input));
    try { const out=(await exec(binary,["-test.run","^TestCNFTBrowserEvaluationFixture$","-test.v","-test.count=1"],{cwd:path.join(backend,"internal/cardano"),env:{...process.env,NFT_MARKET_PRIVATE_CNFT_FIXTURE:file,GOMAXPROCS:"2"},timeout:60_000,maxBuffer:4*1024*1024})).stdout; const line=out.split("\n").find(l=>l.startsWith("CNFT_EVALUATION:"));if(!line)throw new Error(out);return JSON.parse(line.slice("CNFT_EVALUATION:".length)) as Array<{tag:"spend"|"mint";index:number;memory:string;cpu:string}>; }
    catch(error){const result=error as {stdout?:string;stderr?:string};throw new Error(`CNFT browser VM failed: ${result.stdout ?? error}\n${result.stderr ?? ""}`);}
    finally{rmSync(file,{force:true});}
  },cleanup(){rmSync(directory,{recursive:true,force:true});} };
}
