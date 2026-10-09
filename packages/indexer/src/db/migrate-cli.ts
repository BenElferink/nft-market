import { migrate } from "./migrate.ts";

const applied = await migrate();
console.info(`[migrate] applied=${applied.join(",") || "none"}`);
