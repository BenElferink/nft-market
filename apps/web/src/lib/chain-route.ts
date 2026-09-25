import { notFound } from "next/navigation";
import { chainFromSegment, resolveChain, type ChainId } from "@aggro/types";

export function requireUrlChain(segment: string | undefined): ChainId {
  const chain = chainFromSegment(segment);
  if (!chain) notFound();
  return chain;
}

export function onDesk<T extends { chain?: ChainId }>(item: T, chain: ChainId): boolean {
  return resolveChain(item.chain) === chain;
}
