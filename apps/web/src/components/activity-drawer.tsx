"use client";

import { Activity } from "lucide-react";
import { useEffect, type RefObject } from "react";
import { usePathname } from "next/navigation";
import { ActivityFeed } from "@/components/activity-feed";
import { Drawer } from "@/components/drawer";
import { useCatalogView } from "@/lib/catalog-view";

export function ActivityDrawer() {
  const { activityOpen, closeActivity, activityReturnFocusRef, events } = useCatalogView();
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
      <ActivityFeed events={events} fillParent />
    </Drawer>
  );
}

export function GlobalActivityFeed({ heightPx = 360 }: { heightPx?: number }) {
  const { events } = useCatalogView();
  return <ActivityFeed events={events} heightPx={heightPx} />;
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
