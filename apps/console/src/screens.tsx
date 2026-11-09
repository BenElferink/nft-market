import { ControlRoom } from "./ControlRoom";

export type ScreenName = "indexers" | "providers" | "failures" | "database";

// Existing URLs are focused entry points into the same workspace.
export function Screen({ name }: { name: ScreenName }) {
  return <ControlRoom focus={name} />;
}
