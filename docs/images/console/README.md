# Console visual reference

These screenshots use synthetic local PostgreSQL/browser fixtures. Their values
illustrate UI states and do not represent production health or indexing progress.
The browser suite captures the built console served by the real Go API.

| Desktop dark | Desktop light |
| --- | --- |
| ![Unified workspace in dark theme](desktop-dark.png) | ![Unified workspace in light theme](desktop-light.png) |

| Mobile, 320px | Pipeline workbench |
| --- | --- |
| ![Mobile workspace in dark theme](mobile-dark.png) | ![Catalog hierarchy in the focused workbench](explorer-light.png) |

| Mobile workbench | Selected item on mobile |
| --- | --- |
| ![Mobile workbench in light theme](workbench-mobile-light.png) | ![Selected item in the mobile workbench](workbench-selection-mobile-dark.png) |

![Selected item in the desktop workbench](workbench-selection-dark.png)

![Keyboard-accessible Tools menu](tools-dark.png)

The main view keeps each headline fact in one place; detailed counters, cursor
calculation and the workbench are available on demand. View selections are
temporary React state: navigation stays on clean section paths and refresh or
sign-out resets the workspace.

Regenerate by running the console browser suite with
`CONSOLE_REVIEW_ARTIFACT_DIR` set to a local output directory. Follow the disposable
database setup in [the console reference](../../console.md); never capture owner
credentials or production data for these reference images.
