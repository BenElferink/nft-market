import type { MetadataRoute } from "next";
import { SITE_DESCRIPTION, SITE_NAME } from "@aggro/types";

export default function manifest(): MetadataRoute.Manifest {
  return {
    name: SITE_NAME,
    short_name: SITE_NAME,
    description: SITE_DESCRIPTION,
    start_url: "/",
    display: "standalone",
    background_color: "#07060b",
    theme_color: "#6d4aff",
    icons: [{ src: "/brands/aggro.svg", sizes: "any", type: "image/svg+xml" }],
  };
}
