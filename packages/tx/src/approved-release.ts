import type { ContractRelease } from "@aggro/api";
import mainnet from "../../contracts/releases/mainnet.json";
import preprod from "../../contracts/releases/preprod.json";
import preview from "../../contracts/releases/preview.json";

// null deliberately disables trading until the operator freezes a real release.
export const approvedReleases: Record<string, ContractRelease | null> = { mainnet, preprod, preview };
