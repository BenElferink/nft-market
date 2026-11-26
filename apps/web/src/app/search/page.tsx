import { Suspense } from "react";
import { SearchResultsDesk } from "@/components/search-results-desk";

export default function SearchPage() {
  return <Suspense fallback={null}><SearchResultsDesk /></Suspense>;
}
