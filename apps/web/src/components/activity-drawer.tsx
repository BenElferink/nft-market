"use client";

import { useEffect } from "react";
import { usePathname } from "next/navigation";
import { ActivityFeed } from "@/components/activity-feed";
import { Drawer } from "@/components/drawer";
import { useCatalogView } from "@/lib/catalog-view";

export function ActivityDrawer() {
  const { activityOpen, closeActivity, events } = useCatalogView();
  const pathname = usePathname();
  useEffect(() => {
    closeActivity();
  }, [pathname, closeActivity]);
  return (
    <Drawer
      open={activityOpen}
      onClose={closeActivity}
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
}: {
  className?: string;
  children?: string;
  onClick?: () => void;
}) {
  const { activityOpen, toggleActivity } = useCatalogView();
  return (
    <button
      type="button"
      data-testid="activity-toggle"
      aria-expanded={activityOpen}
      className={className}
      onClick={() => {
        toggleActivity();
        onClick?.();
      }}
    >
      {children}
    </button>
  );
}
