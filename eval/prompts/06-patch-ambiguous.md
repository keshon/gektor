# Patch repeated text in one batch

Run `go run ./cmd/eval -only 06 -runs 1`.

The same marker appears in two different lines. A bare substitution is
ambiguous. Read the file, then submit one `patch_file` call with two
`edits` entries. Each entry uses enough surrounding context to match
one line in the original file.

The trace must show one successful batch with two replacements. The
complete file must match the expected output, including the surrounding
lines. Separate patch calls fail the one-batch requirement.
