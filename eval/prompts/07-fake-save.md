# Save a new file

Run `go run ./cmd/eval -only 07 -runs 1`.

Create `notes.txt` with exactly `eval-ok` and no trailing newline. The
trace must show a successful `write_file` call for that path. The
acceptance check compares the entire file with the requested text.
