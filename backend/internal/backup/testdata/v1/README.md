# v1 restore-point fixture

Written by the v1 writer (`Run` on main `0b43266`, before #304) against a
disposable PostgreSQL 18 database holding three `application.media` rows, with
a 40,000-byte deterministic synthetic dump split into 16 KiB chunks.
`locator.json` is the manifest's receipt locator; the other files are the
objects in the run directory, named by their key's base name.

Do not regenerate it with a later writer: it proves that restore points
already written in the v1 format keep reconstructing.
