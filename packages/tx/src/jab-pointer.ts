import { Data } from "@evolution-sdk/evolution";
export type JabPointer = {slot:number;txIndex:number;certIndex:number};
const maximum=[0xffffffff,0xffff,0xffff] as const;
function values(p:JabPointer):number[]{const rows=[p.slot,p.txIndex,p.certIndex];if(rows.some((n,i)=>!Number.isSafeInteger(n)||n<0||n>maximum[i]!))throw new Error("JOB staking pointer exceeds ledger bounds.");return rows;}
export function jabPointerData(p:JabPointer):Data.Constr{return new Data.Constr({index:1n,fields:values(p).map(n=>BigInt(n))});}
export function parseJabPointer(v:Data.Data|undefined):JabPointer|null{if(!(v instanceof Data.Constr)||v.index!==1n||v.fields.length!==3||v.fields.some((n,i)=>typeof n!=="bigint"||n<0n||n>BigInt(maximum[i]!)))return null;return {slot:Number(v.fields[0]),txIndex:Number(v.fields[1]),certIndex:Number(v.fields[2])};}
export function jabPointerBytes(p:JabPointer):Uint8Array{return Uint8Array.from(values(p).flatMap(n=>{const bytes=[n%128];for(n=Math.floor(n/128);n>0;n=Math.floor(n/128))bytes.unshift(n%128+128);return bytes;}));}
export function jabPointerFromBytes(raw:Uint8Array):JabPointer{let offset=0;const rows=maximum.map(max=>{let n=0,done=false;for(let count=0;count<10&&offset<raw.length;count++){const b=raw[offset++]!;n=n*128+(b&127);if(n>max)throw new Error("JOB staking pointer exceeds ledger bounds.");if(!(b&128)){done=true;break;}}if(!done)throw new Error("Invalid JOB staking pointer bytes.");return n;});if(offset!==raw.length)throw new Error("Trailing JOB staking pointer bytes.");return {slot:rows[0]!,txIndex:rows[1]!,certIndex:rows[2]!};}
