# Console visual reference

These screenshots use synthetic local PostgreSQL/browser fixtures. Their values
illustrate UI states and do not represent production health or indexing progress.
The browser suite captures the built console served by the real Go API.

| Desktop dark | Desktop light |
| --- | --- |
| ![Unified workspace in dark theme](desktop-dark.png) | ![Unified workspace in light theme](desktop-light.png) |

| Mobile, 320px | Explorer and selected evidence |
| --- | --- |
| ![Mobile workspace in dark theme](mobile-dark.png) | ![Expanded catalog explorer in light theme](explorer-light.png) |

![Keyboard-accessible Tools menu](tools-dark.png)

The main view keeps each headline fact in one place; detailed counters, cursor
calculation and the work explorer are available on demand.

Regenerate by running the console browser suite with
`CONSOLE_REVIEW_ARTIFACT_DIR` set to a local output directory. Follow the disposable
database setup in [the console reference](../../console.md); never capture owner
credentials or production data for these reference images.
