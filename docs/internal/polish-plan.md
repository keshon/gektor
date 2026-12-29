# GEKTOR finishing plan

Start with a person making a useful recipe in the terminal. The test is
whether they can build it again tomorrow without looking up the steps.
Keep one recommended path per task. Preserve shortcuts and existing entry
points. Keep the work inside Agent, Workflows, TUI and their CLI and eval
paths. External interfaces are outside this review.

## 1. Build a workflow from a blank canvas

Use a copy of a real log with sensitive data removed. Produce a report of
`ERROR` lines, save it as an artifact and inspect the result. Establish the
expected output on a small sample first. Use the
[log report example](../../examples/workflows/log-report/README.md) for
comparison after the first attempt.

- Start without a model, JSON editor or guide. Record where a person needs
  help, guesses a field, loses focus or cannot tell what a step produced.
  Pay particular attention to finding the next operation, connecting an
  output and fixing a bad mapping. Keep the failed attempt.
- Repeat with a different input. Change one step, undo it, save, reopen
  and run again. Compare the artifact with the expected output.
- Try the same job with an agent-written draft. Edit in TUI, run the saved
  file from CLI, inspect the run in TUI and have the agent check the result.
  Verify workspace paths, permissions and run identity across transitions.
- On a recipe with review, interrupt and reopen the paused run. Confirm
  that approval continues the captured recipe and preserves completed work.

Separate hands-on observations from automated checks. A successful replay
cannot tell us whether a person could discover the next action. Fix the
first demonstrated obstacle and repeat the task before redesigning the canvas.

**Verified baseline.** The bundled log report passed CLI validation and paused
before `save`. Replacing the source log during review, approving in a new
process and exporting `errors.md` produced exactly the two original error
lines. A keyboard replay at 80x24 built the four steps from a blank
canvas using a five-line synthetic log. It tested the script on the read
result, approved the write and exported the two expected errors. Human
discovery and the cross-interface round trip remain open.

## 2. Compare capabilities

Follow one operation from its owner to its Agent tool and Workflow node.
Compare arguments, effects, errors, permission checks and visible results in
TUI, CLI and eval. Start with files and images, then documents, media, processes,
web and model calls. Record intentional differences. Keep the lazy registry.

## 3. Exercise recovery

Resume after compaction, external file edits and a model restart. Interrupt a
tool and check for duplicated effects, stale state and lost approvals. Reproduce
a suspect model turn with a scripted response before changing the harness.

## 4. Simplify the implementation

Read the current [Go style](../../.agents/skills/go-style/SKILL.md) and
[Go architecture](../../.agents/skills/go-architecture/SKILL.md) skills again
after the audit. Trace duplicate defaults, state copies and pass-through
arguments to their owners. Remove code where tests show equivalent behavior.
Start with workflow store selection in app, roles and tools.

## Documentation alongside each task

Give a fresh reader one task and ask where they got stuck. Keep one working
example, its expected result and recovery advice. Link to it from other pages.
Review the start page and guides first, then references and package READMEs.
Keep stable anchors, generated contracts and historical evidence intact.
Check the [writing guide](../development/writing.md) before publishing.

For each finding record the reproduction, expected and actual behavior, owner
and smallest useful change. A model mistake alone is insufficient evidence.
Use the [review gates](../development/review.md) and [checks](../development/testing.md).
