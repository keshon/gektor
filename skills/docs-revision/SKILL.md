---
name: docs-revision
keywords: [audit the docs, rewrite the docs, sync the docs, обновить документацию, причесать документацию, привести документацию]
description: Audit or rewrite existing repository docs for factual accuracy, clear ownership, and current instructions.
---

# Docs revision

1. Inventory the relevant docs, their readers, incoming links, and sources of truth. Check claims against current code, configuration, CI, and packaging.
2. Identify stale facts, duplicated instructions, and material in the wrong guide. Pick one maintained home for each important subject. If the task is audit-only, report the findings and proposed structure.
3. For an authorized rewrite, edit the real files and preserve their language and useful technical detail. Update affected links, anchors, templates, and generated outputs together.
4. Check the diff, run applicable documentation checks, and report unverified claims.

For a broad review, load `references/audit.md` with `load_skill` ID `docs-revision`. For restructuring or generated docs, load `references/rewrite.md`.
