"use client";

import { Activity } from "lucide-react";
import { useEffect, type RefObject } from "react";
import { usePathname } from "next/navigation";
import { ActivityFeed } from "@/components/activity-feed";
import { Drawer } from "@/components/drawer";
import { useCatalogView } from "@/lib/catalog-view";

function ActivityDrawerBody() {
  const { activityStatus, events, retryActivity } = useCatalogView();
  if (activityStatus === "ready") return <ActivityFeed events={events} fillParent />;
  if (activityStatus === "error") {
    return (
      <div role="alert" data-testid="activity-drawer-error" className="surface-panel flex flex-wrap items-center gap-3 p-4 text-sm">
        <span className="text-danger">We couldn’t load activity right now.</span>
        <button type="button" className="btn-ghost px-3 py-2" onClick={retryActivity}>Retry</button>
      </div>
    );
  }
  return (
    <ActivityRowsSkeleton testId="activity-drawer-loading" />
  );
}

/** The loading rows of every activity drawer. */
export function ActivityRowsSkeleton({ testId }: { testId: string }) {
  return (
    <div role="status" aria-busy="true" aria-label="Loading activity" data-testid={testId} className="space-y-2">
      {Array.from({ length: 8 }, (_, index) => <div key={index} className="media-skeleton h-14 rounded-[var(--radius-control)]" />)}
    </div>
  );
}

export function ActivityDrawer() {
  const { activityOpen, closeActivity, activityReturnFocusRef } = useCatalogView();
  const pathname = usePathname();
  useEffect(() => {
    closeActivity();
  }, [pathname, closeActivity]);
  return (
    <Drawer
      open={activityOpen}
      onClose={closeActivity}
      returnFocusRef={activityReturnFocusRef}
      title="Activity"
      testId="activity-drawer"
      wide
      fill
    >
      <ActivityDrawerBody />
    </Drawer>
  );
}

export function ActivityToggle({
  className,
  children = "Activity",
  onClick,
  returnFocusRef,
}: {
  className?: string;
  children?: string;
  onClick?: () => void;
  returnFocusRef?: RefObject<HTMLElement | null>;
}) {
  const { activityOpen, toggleActivity } = useCatalogView();
  return (
    <button
      type="button"
      data-testid="activity-toggle"
      aria-expanded={activityOpen}
      aria-haspopup="dialog"
      className={`inline-flex items-center gap-2 ${className ?? ""}`}
      onClick={(event) => {
        toggleActivity(returnFocusRef?.current ?? event.currentTarget);
        onClick?.();
      }}
    >
      <Activity className="size-4 shrink-0" aria-hidden="true" />
      {children}
    </button>
  );
}
