# Working on the task checklist

`todo` owns the model's in-memory checklist for a multi-step task. It has no
permission gate, workspace effect or persistence.

## Reading path

- `todo.go`: the `Tool`, item validation, replacement and rendering.

## Contracts to preserve

- Each call replaces the whole checklist in model call order. IDs and states are
  validated; unknown fields are rejected.
- The tool never edits project files or claims a task is complete.
- State is process-memory only. Starting a new process starts with no checklist.
- The tool is exclusive so updates cannot interleave.

## Tests

`zz_todo_test.go` covers replacement, validation and rendering. Run
`go test ./internal/tools/todo`.
