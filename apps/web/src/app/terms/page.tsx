import Link from "next/link";
import { ContactLink, LegalPage, type LegalSection } from "@/components/legal-page";
import { pageMetadata } from "@/lib/site";

export async function generateMetadata() {
  return pageMetadata({
    title: "Terms of service",
    description: "The rules for using Aggro, a non-custodial Cardano NFT marketplace: what you are responsible for and what we are not liable for.",
    path: "/terms",
  });
}

const contact = <ContactLink />;

const sections: readonly LegalSection[] = [
  {
    id: "agreement",
    title: "Agreement",
    body: (
      <p>
        These terms are between you and Aggro (&quot;Aggro&quot;, &quot;we&quot;), a decentralized application run by its contributors, and not a registered company. Aggro runs aggro.pro and its API (the &quot;service&quot;). By using the service you agree to them and to our <Link href="/privacy">privacy policy</Link>. If you do not agree, do not use it.
      </p>
    ),
  },
  {
    id: "service",
    title: "What Aggro is",
    body: (
      <>
        <p>
          Aggro shows NFTs, listings and offers from Cardano marketplaces and from Aggro&apos;s own market contracts, and helps you prepare transactions with your own wallet. It is non-custodial: we never hold, control or have access to your wallet, private keys, seed phrase, NFTs or funds. Transactions happen on the blockchain between you, the contracts and other users.
        </p>
        <p>
          Aggro is not a bank, broker, exchange, custodian or financial adviser. Trading may be unavailable, switched off or limited at any time, including while the market is not yet live.
        </p>
      </>
    ),
  },
  {
    id: "risk",
    title: "Risks you accept",
    body: (
      <>
        <p><strong>Using blockchain technology and buying or selling NFTs is risky. You use the service entirely at your own risk.</strong> In particular:</p>
        <ul>
          <li><strong>Smart contracts.</strong> Contracts, ours and other people&apos;s, can contain bugs, be exploited or behave in ways nobody expected. Audits reduce risk and do not remove it.</li>
          <li><strong>Wallets and keys.</strong> If your wallet, device, seed phrase or keys are lost, stolen or compromised, or you sign something you did not understand, your assets can be lost permanently.</li>
          <li><strong>Chains and networks.</strong> Cardano or other networks, nodes and data providers can fail, congest, fork, be attacked or change their rules. Transactions can be delayed, rejected or fail.</li>
          <li><strong>Third parties.</strong> Other marketplaces, venues, wallets, data and media providers are outside our control. Listings, prices, images and metadata they supply may be wrong, outdated, unavailable, copied or fraudulent.</li>
          <li><strong>Value.</strong> NFT and token prices can fall sharply or to zero, and you may not be able to sell. Past prices say nothing about future ones.</li>
          <li><strong>Irreversible transactions.</strong> A transaction once submitted to the blockchain generally cannot be cancelled, reversed or refunded by anyone, including us.</li>
        </ul>
      </>
    ),
  },
  {
    id: "liability",
    title: "No liability for on-chain risk or loss of value",
    body: (
      <>
        <p>
          <strong>
            Aggro, its operator and its contributors accept no responsibility or liability for any loss caused by on-chain security risks or breaches, including smart-contract bugs or exploits, wallet or key compromise, chain or network failures, or the acts, failures or insolvency of third-party marketplaces, venues and providers.
          </strong>
        </p>
        <p>
          <strong>
            Nor are we responsible for any loss of value of any NFT, token or other asset, whatever the reason. Markets can decline, and you are solely responsible for what you buy, sell, hold and offer.
          </strong>
        </p>
        <p>These limits apply to the fullest extent permitted by law, and are in addition to the limits in the sections below.</p>
      </>
    ),
  },
  {
    id: "yours",
    title: "Your responsibilities",
    body: (
      <ul>
        <li>Keep your wallet, keys and seed phrase safe. We will never ask for them.</li>
        <li>Check every transaction in your wallet before signing it: the assets, amounts, addresses and fees. You are responsible for every transaction you sign.</li>
        <li>Pay network fees, any marketplace and service fees shown to you, and any taxes that apply to your activity. You are responsible for working out and reporting your own taxes.</li>
        <li>Do your own research. Nothing on the service is financial, investment, legal or tax advice, a recommendation or an offer. Talk to a qualified adviser.</li>
      </ul>
    ),
  },
  {
    id: "eligibility",
    title: "Eligibility and sanctions",
    body: (
      <p>
        You must be at least 18 and able to enter a binding contract. You must not use the service if you are in, or ordinarily resident in, a country or territory subject to comprehensive sanctions, or if you or anyone controlling you is on a sanctions or restricted-party list. You are responsible for following the laws that apply to you, including those on digital assets.
      </p>
    ),
  },
  {
    id: "use",
    title: "Acceptable use",
    body: (
      <>
        <p>You must not:</p>
        <ul>
          <li>break the law, or use the service for fraud, money laundering or evading sanctions;</li>
          <li>list or promote assets you do not have the right to sell, or that infringe others&apos; rights;</li>
          <li>manipulate markets, including wash trading or misleading listings or offers;</li>
          <li>attack, overload, scrape at harmful volumes, reverse engineer or probe the service, or bypass its limits or safeguards;</li>
          <li>impersonate others or misuse the service to harm anyone.</li>
        </ul>
        <p>We may limit or block access, hide content or stop preparing transactions for anyone who does.</p>
      </>
    ),
  },
  {
    id: "ip",
    title: "Content and intellectual property",
    body: (
      <>
        <p>
          The Aggro name, logo, design and software are ours or our licensors&apos;. We give you a limited, personal, revocable licence to use the service as these terms allow.
        </p>
        <p>
          NFT artwork, names and metadata belong to their creators and owners. Owning an NFT may not give you any rights in the artwork beyond what its creator grants. We display content from third parties and do not own, endorse or check it.
        </p>
      </>
    ),
  },
  {
    id: "asis",
    title: "Provided as is",
    body: (
      <p>
        <strong>The service is provided &quot;as is&quot; and &quot;as available&quot;, without warranties of any kind, express or implied</strong>, including merchantability, fitness for a purpose, accuracy, availability, security and non-infringement, to the extent the law permits. We do not promise that it will be uninterrupted, error-free or secure, or that the data shown is complete or current.
      </p>
    ),
  },
  {
    id: "cap",
    title: "Limitation of liability",
    body: (
      <>
        <p>
          To the extent permitted by law, we and our operator, owners, contributors and service providers are not liable for any indirect, incidental, special, consequential or punitive damages, or for lost profits, revenue, data, opportunities or goodwill, however caused and even if we were told they might happen.
        </p>
        <p>
          To the extent permitted by law, our total liability to you for all claims relating to the service is limited to the greater of the fees you paid to Aggro in the 12 months before the claim and 100 US dollars.
        </p>
        <p>
          Some places do not allow some of these limits. Where a limit is not allowed, it applies only to the extent the law permits, and the rest of these terms stay in force. Nothing here limits liability that cannot be limited by law, such as for fraud or for death or personal injury caused by negligence.
        </p>
      </>
    ),
  },
  {
    id: "indemnity",
    title: "Indemnity",
    body: (
      <p>
        To the extent permitted by law, you will defend and compensate us and our operator, owners and contributors against claims, losses and costs (including reasonable legal fees) that arise from your use of the service, your breach of these terms or the law, or your infringement of anyone&apos;s rights.
      </p>
    ),
  },
  {
    id: "changes",
    title: "Changes, suspension and termination",
    body: (
      <>
        <p>
          We may change these terms or the service at any time. Changes apply from the date shown at the top of the page, and using the service afterwards means you accept them.
        </p>
        <p>
          We may suspend or end access, or any feature, at any time and without notice, for example to protect users or comply with law. You may stop using the service whenever you like. Sections that by their nature should survive, including the risk, liability, indemnity and governing-law sections, will.
        </p>
      </>
    ),
  },
  {
    id: "law",
    title: "Governing law and disputes",
    body: (
      <>
        <p>To the maximum extent permitted by the law that applies to you, these terms and any dispute about the service are governed by that law. Aggro names no particular country, court or arbitrator.</p>
        <p>If you have a complaint, contact us first through {contact} and give us a reasonable chance to resolve it informally before taking any other step. This does not limit rights that the law gives you and that cannot be waived.</p>
        <p>If part of these terms is unenforceable, the rest still applies. These terms and the privacy policy are the whole agreement between you and us about the service.</p>
      </>
    ),
  },
  {
    id: "contact",
    title: "Contact",
    body: <p>Aggro · contact through the project&apos;s official channels linked on this site, for example {contact}. We publish no email address.</p>,
  },
];

export default function TermsPage() {
  return (
    <LegalPage
      testId="terms-page"
      title="Terms of service"
      summary={
        <>
          <p><strong>Aggro never holds your keys or assets.</strong> You sign every transaction, and blockchain transactions cannot be undone.</p>
          <p><strong>Aggro, its contributors and operators are not liable for on-chain security risks or breaches</strong> (smart contracts, wallets, chains, third-party marketplaces), <strong>or for any loss of asset value.</strong> Markets can decline.</p>
          <p>The service is provided as is. Nothing here is financial, legal or tax advice, and you are responsible for your keys, fees and taxes.</p>
        </>
      }
      sections={sections}
    />
  );
}
