# Working on skills

`skill` loads a discovered skill guide and optional supporting text without
widening file-tool access. It does not install tools or activate capabilities.

## Reading path

- `skill.go`: `load_skill`, resource resolution and result rendering.
- `workflow_context.go`: the built-in workflow guide and its retained-context
  check.

## Contracts to preserve

- A skill ID must resolve through workspace discovery. Supporting resources stay
  inside that skill's package.
- The complete guide is returned with its base directory and digest so later
  context can recognize it.
- Loading a guide does not execute commands or enable tools.
- The built-in workflow guide counts as delivered only when the paired tool calls
  and results are still present in retained history.

## Tests

`zz_skill_context_test.go` and `zz_workflow_context_test.go` cover resource access
and delivery detection. Run `go test ./internal/tools/skill`.
