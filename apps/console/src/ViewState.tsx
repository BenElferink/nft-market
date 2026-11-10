import {
  createContext,
  useContext,
  useMemo,
  useState,
  type Dispatch,
  type ReactNode,
  type SetStateAction,
} from "react";

export type ViewState = {
  pipelineStage: string;
  pipelineNode: string;
  pipelineOpen: boolean;
  pipelineExpanded: string[];
  pipelinePages: Record<string, string>;
  pipelineJobState: string;
  diagnosticFilters: { database: string; failures: string };
  detail: { kind: string; entity: string; cursor: string } | null;
  failureCursor: string;
  databaseTab: string;
  databaseSession: string;
  databaseRelation: string;
  historyEntity: string;
  historyRange: string;
  historyMetric: string;
};
function freshView(): ViewState {
  return {
    pipelineStage: "stage:history",
    pipelineNode: "",
    pipelineOpen: false,
    pipelineExpanded: ["stage:history"],
    pipelinePages: {},
    pipelineJobState: "",
    diagnosticFilters: { database: "", failures: "" },
    detail: null,
    failureCursor: "",
    databaseTab: "overview",
    databaseSession: "",
    databaseRelation: "",
    historyEntity: "",
    historyRange: "1h",
    historyMetric: "",
  };
}
type ViewContextValue = readonly [
  ViewState,
  Dispatch<SetStateAction<ViewState>>,
];
const ViewContext = createContext<ViewContextValue | null>(null);

// View selections live only in this authenticated React tree. A refresh or
// sign-out discards them; they are never serialized into a URL or storage.
export function ViewStateProvider({
  children,
  initial,
}: {
  children: ReactNode;
  initial?: Partial<ViewState>;
}) {
  const [view, setView] = useState<ViewState>(() => ({
    ...freshView(),
    ...initial,
  }));
  const value = useMemo<ViewContextValue>(() => [view, setView], [view]);
  return <ViewContext.Provider value={value}>{children}</ViewContext.Provider>;
}
export function useViewState(): ViewContextValue {
  const context = useContext(ViewContext);
  if (!context)
    throw new Error("Console view state is unavailable outside its workspace.");
  return context;
}
