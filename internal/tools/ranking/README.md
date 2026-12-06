# Working on discovery ranking

`ranking` scores capability and skill metadata for discovery. It reads names and
descriptions only; it never loads or activates a package.

## Reading path

- `ranking.go`: `Score`, term matching and exact-field preference.

## Contracts to preserve

- Query words match in any order. An empty query includes every entry.
- A zero score means no match; positive scores increase with matched terms.
- Exact field matches rank ahead of subtoken matches.
- Ranking is deterministic and does not depend on map iteration order at callers.

## Tests

`zz_ranking_test.go` covers ordering, empty queries and no-match results. Run
`go test ./internal/tools/ranking`.
