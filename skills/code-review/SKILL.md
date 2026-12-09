---
name: code-review
keywords: [review the diff, review this commit, inspect this branch, ревью кода, проверить коммит]
description: Review a diff, commit, or branch read-only for concrete bugs and actionable regressions.
---

# Code review

1. Read repository instructions and establish the review target. For a branch, compare from its merge base with the specified base.
2. Read the full diff and trace affected callers, data changes, error paths, and tests. Check whether each candidate issue follows from the change and can affect a real input or caller.
3. Report findings in severity order. Give a file and precise line, the scenario that triggers the issue, and its consequence. Distinguish verified issues from open questions.
4. If there are no actionable findings, say so and mention any consequential coverage limits. Keep the work read-only unless the user also asks for fixes.
