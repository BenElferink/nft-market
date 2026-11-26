# v2 golden encoding

A v2 restore point written by the test helper `putV2` from `goldenV2Refs()`,
which encodes segments the way the v2 writer does
(`TestWriterMatchesGoldenSegment` checks the writer's bytes against these). `TestV2GoldenEncoding`
regenerates these bytes and fails on any difference, so a change in Go's
`encoding/json` output cannot silently make the canonical checks refuse v2
restore points that already exist.
