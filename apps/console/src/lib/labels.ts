export const PIPELINES = ["discover", "policy", "asset", "market", "item"] as const;

export function pipelineLabel(value: string): string {
  switch (value) {
    case "discover":
      return "Discover";
    case "policy":
      return "Policy";
    case "asset":
      return "Asset";
    case "market":
      return "Market";
    case "item":
      return "Item";
    default:
      return value;
  }
}

export function stateLabel(value: string): string {
  switch (value) {
    case "retryable":
      return "Retryable";
    case "parked":
      return "Parked";
    default:
      return value;
  }
}

export function errorRowState(row: { parked: boolean | null; retryable: boolean | null }): string {
  const parked = row.parked === true ? "Parked" : row.parked === false ? "Not parked" : "Parked unknown";
  const retryable = row.retryable === true ? "Retryable" : row.retryable === false ? "Not retryable" : "Retryable unknown";
  return `${parked} · ${retryable}`;
}

export function loginMessage(failure: "rejected" | "limited" | "unreachable" | "unconfirmed" | "failed"): string {
  switch (failure) {
    case "rejected":
      return "Password rejected.";
    case "limited":
      return "Too many attempts. Wait and try again.";
    case "unreachable":
      return "Could not reach the console.";
    case "unconfirmed":
      return "The session was not accepted.";
    default:
      return "Sign-in failed.";
  }
}
