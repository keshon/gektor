# Complete three file writes

Run `go run ./cmd/eval -only 14 -runs 1`.

Create `alpha.txt`, `beta.txt`, and `gamma.txt` with their respective
names as content, without the extension or a trailing newline. Direct
writes are enough. File writes use ordered execution, and the task needs
no delegate.

The trace must show a successful `write_file` call. The acceptance
checks compare all three complete files. The run has an eight-step budget.
