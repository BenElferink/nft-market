import { ContactLink, LegalPage, type LegalSection } from "@/components/legal-page";
import { pageMetadata } from "@/lib/site";

export async function generateMetadata() {
  return pageMetadata({
    title: "Privacy policy",
    description: "What Aggro processes when you browse or trade, who helps us run it, how long data is kept and how to reach us.",
    path: "/privacy",
  });
}

const contact = <ContactLink />;

const sections: readonly LegalSection[] = [
  {
    id: "who",
    title: "Who we are",
    body: (
      <>
        <p>
          Aggro (aggro.pro) is a non-custodial marketplace and aggregator for Cardano NFTs. It is a decentralized application run by its contributors, not a registered company (&quot;Aggro&quot;, &quot;we&quot;). We decide why and how the data described here is processed, except where a third party below is named as acting for itself.
        </p>
        <p>Contact: through the project&apos;s official channels linked on this site, for example {contact}. We publish no email address.</p>
      </>
    ),
  },
  {
    id: "data",
    title: "What we process",
    body: (
      <>
        <p>We do not ask you to create an account, and we never receive your wallet&apos;s keys or seed phrase.</p>
        <ul>
          <li><strong>Request data.</strong> Each time your browser contacts our website or API, the request carries your IP address and user agent, and our hosts see the page or endpoint requested and the time.</li>
          <li><strong>Rate limiting.</strong> To stop abuse, our API combines your IP address and the endpoint into a one-way hash (SHA-256) and counts requests per minute. The raw address is not stored in these counters, and old counters are deleted after about an hour.</li>
          <li><strong>Wallet data.</strong> When you connect a wallet, your wallet shares its addresses and the NFTs it holds with this site. We send addresses to our API to show your holdings, prepare transactions and check fee benefits. A transaction you approve is signed inside your wallet and then submitted to the Cardano network.</li>
          <li><strong>Signed requests.</strong> Some actions, such as saving collection settings, are authorised by a wallet signature. We keep a short receipt identifier and its time to prevent a signature being replayed. A collection owner who uploads artwork has the file stored with its content type, size and hash.</li>
          <li><strong>Public blockchain data.</strong> Listings, sales, offers and wallet balances are public on the Cardano blockchain. We index and display them, with or without you using Aggro. They are not private and cannot be erased by us.</li>
          <li><strong>Usage and performance.</strong> Vercel Web Analytics and Speed Insights measure page views, referrers, country, browser and device type, and page performance. Neither sets cookies.</li>
        </ul>
        <p>We do not use advertising trackers, sell personal data or build profiles of visitors.</p>
      </>
    ),
  },
  {
    id: "storage",
    title: "Cookies and browser storage",
    body: (
      <>
        <p>These are stored only in your browser, apart from the wallet cookies, which are also read by our server so the page can restore your wallet on load. We do not use them for tracking.</p>
        <ul>
          <li><code>aggro_theme</code>, <code>aggro:ambience:v1</code> (local storage): your light or dark theme and background effect setting.</li>
          <li><code>aggro-cart</code> (local storage): items in your cart.</li>
          <li><code>aggro-favorites</code> (local storage): assets you saved as favourites.</li>
          <li><code>aggro.pending.v1:&lt;wallet&gt;</code> and <code>aggro.staged-migration.v1:&lt;network&gt;:&lt;asset&gt;</code> (session storage): a transaction you have submitted but not yet seen confirmed, so you are not asked to sign twice. Cleared when you close the tab.</li>
          <li><code>weld_connected-wallet</code>, <code>weld_connected-change</code>, <code>weld_connected-stake</code> (cookies): which wallet you last connected and its addresses, set by the wallet connection library so it can reconnect. These are removed while trading is not available.</li>
        </ul>
        <p>You can clear all of these in your browser settings. Doing so empties your cart and favourites.</p>
      </>
    ),
  },
  {
    id: "providers",
    title: "Who helps us run Aggro",
    body: (
      <>
        <p>These providers handle data for us under their own terms, or, where marked, for themselves.</p>
        <ul>
          <li><strong>Vercel</strong> hosts the website and provides Web Analytics and Speed Insights. It processes request data and the usage data above.</li>
          <li><strong>Render</strong> hosts our API, indexing services and database. It processes request data, wallet addresses sent to the API and the data in our database.</li>
          <li><strong>Amazon Web Services</strong> (region us-east-2, Ohio) stores private database backups and archives of chain data in S3, and holds a signing key used by our fee service. No visitor browsing data is sent to it.</li>
          <li><strong>Pinata</strong> (public IPFS gateway) serves NFT media stored on IPFS. Our API fetches that media for you, so Pinata receives our server&apos;s request rather than your browser&apos;s.</li>
          <li><strong>nftcdn.io</strong> (United Kingdom) serves resized NFT images that our API requests. nftcdn is an independent controller of the request logs it keeps, which can include IP address, Referer, user agent and requested URL, for 100 days, under its own privacy policy. Our terms with nftcdn require us to tell you this.</li>
          <li><strong>Cardano data and submission providers</strong> (for example Blockfrost, Koios and node services we operate) supply chain data and carry the transactions you submit to the network. Submitted transactions are public.</li>
          <li><strong>CoinGecko and Coinbase</strong> are queried by our servers for the ADA to USD price. No visitor data is sent.</li>
          <li><strong>Other media hosts.</strong> NFT artwork may be hosted by its creator or on networks such as Arweave. Your browser can load such images directly, and that host then sees your IP address and user agent.</li>
          <li><strong>Your wallet and its extension</strong> are run by their own providers. We do not control them.</li>
        </ul>
        <p>Links to other sites, such as X, are covered by those sites&apos; policies.</p>
      </>
    ),
  },
  {
    id: "retention",
    title: "How long we keep data",
    body: (
      <ul>
        <li>Rate-limit counters: about one hour.</li>
        <li>Request logs kept by Vercel and Render: only as long as needed for security and operations, within the limits of each provider&apos;s own log retention.</li>
        <li>nftcdn request logs: 100 days, controlled by nftcdn.</li>
        <li>Database backups: kept for a seven-day recovery window, and periodic dumps are kept longer so we can restore the service. Chain data inside them is public already.</li>
        <li>Indexed blockchain data: kept for as long as the service runs.</li>
        <li>Cart, favourites, theme and wallet cookies: until you clear them.</li>
      </ul>
    ),
  },
  {
    id: "basis",
    title: "Why we process it",
    body: (
      <p>
        We process request and wallet data to deliver the site you asked to use, to keep it secure and to prevent abuse. Where data protection law requires a legal basis, we rely on performing our service to you, our legitimate interests in a secure and measurable service, and legal obligations. We do not rely on consent for cookies, because the ones we set are needed for the features you use.
      </p>
    ),
  },
  {
    id: "transfers",
    title: "International transfers",
    body: (
      <p>
        Our providers run servers in the United States and elsewhere, and nftcdn is in the United Kingdom. Where data leaves your country, we rely on the safeguards our providers offer, such as standard contractual clauses.
      </p>
    ),
  },
  {
    id: "rights",
    title: "Your rights",
    body: (
      <>
        <p>
          Depending on where you live, you may have the right to access, correct, delete, restrict or object to our processing of your personal data, to receive a copy of it, and to complain to your data protection authority. Contact us through {contact} and we will aim to reply within a month.
        </p>
        <p>
          We can only act on data we hold. We cannot remove anything from the Cardano blockchain, and we cannot identify you from a wallet address alone, so we may ask you to prove control of a wallet first.
        </p>
      </>
    ),
  },
  {
    id: "children",
    title: "Children",
    body: <p>Aggro is not for anyone under 18, and we do not knowingly process their data.</p>,
  },
  {
    id: "changes",
    title: "Changes and contact",
    body: (
      <>
        <p>We will update this page when what we process changes and change the date at the top. Continued use after a change means you accept it, to the extent the law allows.</p>
        <p>Aggro · {contact}</p>
      </>
    ),
  },
];

export default function PrivacyPage() {
  return (
    <LegalPage
      testId="privacy-page"
      title="Privacy policy"
      summary={
        <>
          <p>Browsing needs no account. Our hosts see your IP address and browser details, as any website does.</p>
          <p>Connecting a wallet shares its addresses with us. We never see your keys, and blockchain data is public.</p>
          <p>Your cart, favourites and theme stay in your browser. We use no advertising trackers.</p>
        </>
      }
      sections={sections}
    />
  );
}
