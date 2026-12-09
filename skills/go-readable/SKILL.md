---
name: go-readable
keywords: [go refactor, refactor go, package boundaries, рефакторинг go, структура пакетов]
description: Review or refactor Go feature ownership, package boundaries, state lifetime, and complex control flow.
---

# Go readable

1. Trace the normal entry point, direct callers, tests, and failure path.
2. Identify the owner of the feature's decisions, mutable data, locks, resources, and cancellation. Keep state and cleanup with the lifetime they govern.
3. Group related code around feature responsibilities. Extract a package when its API can hide implementation details. Keep ordinary steps in reading order and name values in domain terms.
4. Preserve exported behavior, error identity, ordering, concurrency, and cancellation. Check behavior before moving callers.
5. Format targeted Go changes and run relevant package tests. Run cross-package checks for boundary changes. Use `go` for repository Go checks and edit conventions.
