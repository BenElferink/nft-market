import { verifyDerivedRelease } from "./release-cli.ts";
import holderFixtures from "../test-fixtures/holder-releases.json";
import fixtures from "../test-fixtures/releases.json";
import { approvedReleases } from "./approved-release.ts";
import type { ContractRelease } from "@aggro/api";

// Explicit private fixture: no public environment seed or production release.
for (const release of Object.values({...fixtures, holderMainnet: holderFixtures.mainnet})) verifyDerivedRelease(release as ContractRelease);
for (const release of Object.values(approvedReleases)) if (release) verifyDerivedRelease(release);
console.info("[contracts:parity] All private fixtures and non-null installed releases match Aiken derivation.");
