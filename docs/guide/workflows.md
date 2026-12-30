# Run and edit a workflow

Build two steps that turn `2` into `3` and then `4`. You need a writable
project folder as your workspace. Both steps run locally without a model.

## Create a two-node recipe

1. Finish or stop the active Agent turn. Choose **GEKTOR > Workflows**.
2. Choose **Recipe > New recipe…** (`Ctrl+N`). Enter an unused path such as
   `increment-twice.json` and choose **Add first node**.
3. Press `/`, type `script_transform` and press `Enter`. Set the ID to `first`,
   the code to `return input + 1;` and the input to `2`. Choose **Add node**.
4. With `first` selected, press `Shift+A`. Add another `script_transform`
   with ID `second` and the same code. Leave its input blank.
5. Check that the mapping connects `first` to **Argument: input** on `second`.
   Choose **Whole output** and apply.
6. Press `V` to validate, `Ctrl+S` to save and `R` to run. Review any
   permission requests.

Select `second`, press `Ctrl+T` and open **Result**. Expect `4`. If the
value is wrong, check that `first` produced `3`, then look at the source of
`second`'s input in **Properties**.

Press `D` to return to the draft. Change the first input to `10` and run
again. The second result should now be `12`. Saving the recipe keeps your
edits. Each run has its own record.

## Recipes and runs

A **recipe** is a JSON file in your workspace. A **draft** is the copy
you're editing. The TUI runs the current draft, including unsaved edits.
The CLI reads the saved file. A **run** records the steps and results in
your GEKTOR user directory. Editing the recipe leaves past runs intact.

AI edits need a connected model. A model-generation step uses the model
configured for that step.

## TUI editor

From Agent, `/workflows` opens the same editor as **GEKTOR > Workflows**.
The editor and CLI share the version 4 recipe format and review service.

## Open or create a recipe

Use `Ctrl+O` to open a workspace file or `Ctrl+N` to start a draft. Both
ask before discarding unsaved edits. `Ctrl+S` asks before replacing another
file or overwriting a recipe that changed on disk.

## Read the nodes and connections

| On the canvas | Meaning |
|---|---|
| Left / right ports | Inputs / outputs |
| Filled / empty port | Connected / available |
| Solid line | Pass a value |
| Dashed line between **then** and **after** | Wait for a step without passing data |
| Crossing lines | No connection at the crossing |
| `!` at an output | The editor could not draw a saved connection |
| **Not run** | No result recorded for this node |

Steps run one at a time even when the graph branches. Select a card with
the arrow keys or a click. Drag empty space to pan, or use `Alt+arrows`.
`Shift+wheel` pans horizontally. Press `F` for an overview or `L` to arrange
cards. `G` locks or unlocks positions. Drag unlocked cards or move them with
`Shift+arrows`. Layout and locks are local to your user account.

## Inspect a step

Press `Ctrl+T` on a node. Use `Tab` to switch focus between canvas and
inspector. Pick a tab with the left and right arrows or its number.

| Tab | What to check |
|---|---|
| `1` Properties | Arguments, sources, consumers and execution policies |
| `2` Result | Values, errors and attempts in the selected run |
| `3` Code | Script for this step, if present |

Scroll with the up and down arrows. For repeated items, the inspector shows
attempts for the first ten. Press `Ctrl+J` for the full record. Press `Esc`
in the inspector to close it.

For a skipped step, **Result** shows the recorded reason when available.
Follow the named dependency back to the condition that skipped it.

After `D`, **Result** keeps a sample from the run for nodes with matching
IDs and operations. The draft may have changed since that run.

### Test a JavaScript step

Select a `script_transform` with literal code on the draft canvas and press
`Ctrl+R`. Check the sample input or enter JSON yourself. Quote strings.
Press `Ctrl+S` to test just the script with the usual permission checks.
The test leaves the draft and run history unchanged. Agent can run the
same check through `workflow_test_script` in `native_workflows`.

### Keep a task limited to authoring

Without runtime inputs or profiles, choose **Execution > Check draft**,
run `gektor workflow validate -draft recipe.json` or ask the agent to use
`workflow_validate` with `"draft":true`. This checks the root graph only.
Use **Validate recipe** (`V`) to check bindings and child recipes.

Use **Execution > Test with fixture** to check the current draft, including
unsaved edits. Choose a workspace fixture file. A passing test may show
`failed` as the expected run status. No run is saved.

To create a fixture from a completed run, open it in **Execution > Run history**
and choose **Capture fixture**. Pick a new path. Review recorded inputs,
arguments and outputs for sensitive data before sharing the file.

In Agent, request `workflow_schema` with `{"fixture":true}` and write the JSON,
or use `workflow_capture` with `run_id` and `fixture_path`. Then call
`workflow_test` with `recipe_path` and `fixture_path`. The draft-only role
cannot execute these tools. See [fixture tests](../reference/recipes.md#fixture-tests).

Use `gektor workflow draft` to create and validate a recipe with the
dedicated author role. For an ordinary Agent session, the following rules
block direct recipe runs and schedule changes through the workflow tools.

```powershell
.\gektor.exe -deny "workflow_run=*,workflow_schedule=*" "Validate recipe.json"
```

The rules still allow isolated script tests. Add `script_transform=*` to
the deny list to block those too. Other tools such as the shell have
separate permissions.

Write recipe rules with workspace-relative paths and forward slashes, even
on Windows. For example, `-deny "workflow_run=recipes/*.json"` blocks runs
of `recipes/report.json` while still allowing validation. Use `workflow_validate`
to control validation in the Agent, CLI and editor. The editor uses `recipe.json`
until the draft has a path.

Queued jobs, reviews, recovery and waits recheck `workflow_run` against the
current policy using the saved recipe path. They execute the captured recipe
even if the file has since changed.

## Change a recipe

| Task | On the canvas |
|---|---|
| Add, edit or remove a node | `A`, `Enter` or `Delete` |
| Add and connect the next node | `Shift+A`, then `/` to filter operations |
| Test a JavaScript step | `Ctrl+R` |
| Connect two nodes | Select the source, press `C`, pick the destination and apply the mapping |
| Edit or remove a connection | `B` |
| Undo or redo a draft edit | `Ctrl+Z` or `Ctrl+Y` |
| Edit the full JSON | `J` |
| Rename the recipe or declare inputs and outputs | **Recipe > Recipe settings…** |
| Use a declared input | **Node > Bind recipe input…** |

You can also click an output and then an input to open the mapping form.
Choose a suggested field such as `/id`, **Whole output** or **Manual JSON pointer**.
An output can come from a recipe input or a node result. Undo affects
draft edits only. It cannot reverse an operation that already ran.

### Set execution rules

Press `E` on the canvas for **Node > Behavior…**. In the inspector, `E`
edits the selected properties or script instead.

| Section | Settings |
|---|---|
| Execution | Ordering, conditions, review, error routes and finalizers |
| Map | Items, concurrency and item failures |
| Loop | Repeated child calls and output pointers |
| Retry | Attempts, failure codes and delays |

On an error handler, **Handle failure of node** selects the source step.
An empty loop pointer selects the whole child output. Disabling Loop or
Retry removes that policy. Clearing Map items also clears concurrency and
item failure settings. Press `V` to check the combination.

### Choose a saved connection

For HTTP or SSH, **Node > Saved connection…** shows the origin or endpoint
and pins the selected revision. The picker preserves other arguments and
makes no test request. Select the connection again after changing it.
Revoked connections are unavailable. **No credential** removes HTTP
authentication. For mapped steps, include connection fields in every item.

### Ask the model for an edit

Press `I` and describe the change. Review the proposal. `S` applies it to
the draft and `Esc` discards it. Validate and save the draft yourself.

## Validate and run

If you see `workflow store must be outside the workspace`, choose a project
folder that excludes your GEKTOR user directory. Opening your entire home
directory can include the run store.

Press `V` to check the definition and input types. If the editor selects a
problem node, close the error dialog and press `Enter` to fix its arguments.
Files, remote services and models can still fail at runtime.

Press `R` to run. For recipes with inputs, the form starts with defaults
or the last values validated for this draft. Text takes plain text. Lists
accept `[2, 3, 5]` or `2, 3, 5`. Use JSON for other complex values or
**Run > Run with JSON inputs…** for the complete object.

Review permission requests before allowing work. `Esc` requests cancellation.
Completed writes and requests remain. Inspect results before retrying.

## Review and reopen a run

Press `H` for history, `/` to filter by recipe, status, date or run ID,
then `Enter` to inspect the captured recipe and results.

Press `P` on a run paused for review. Scroll through the resolved
arguments with the arrow keys before choosing a decision. Approval continues from the waiting
step without repeating completed steps. Permissions still apply. Failed
runs have no general resume action.

Press `D` to leave the read-only run and edit your draft again.

## Try a small example

[Run the bundled review example](../start.md#run-a-workflow-without-a-model)
to practice approving a step and inspecting the result.

## Save, leave and reuse

`Ctrl+S` saves the file. `Esc` on the canvas returns to Agent and keeps the
draft in memory until you quit. Closing the TUI ends foreground execution.

To reuse a recipe, copy it into another workspace and check its profiles
and paths. Even nested recipes resolve paths from the workspace root.
See [schedules and queues](automation.md) for unattended work and the
[recipe reference](../reference/recipes.md) for operation contracts.

## Run a record recipe without AI

Save this schema as `notes.schema.json`:

```json
{"type":"object","properties":{"text":{"type":"string"}},"required":["text"],"additionalProperties":false}
```

Save this recipe as `note.json`:

```json
{
  "version": 4,
  "name": "Save and read a note",
  "inputs": {"text": {"type": "string", "default": "First workflow"}},
  "steps": [
    {"id": "save", "tool": "record_write", "args": {
      "kind": "notes", "id": "first", "expected_revision": 0,
      "data": {"text": {"$input": "text"}}
    }},
    {"id": "read", "tool": "record_read", "args": {
      "kind": "notes", "id": {"$step": "save", "pointer": "/id"}
    }}
  ]
}
```

From that workspace:

```powershell
gektor workflow register-schema notes notes.schema.json
gektor workflow validate note.json
gektor workflow run -yes -allow "record_write=notes/*" note.json
gektor workflow record notes first
gektor workflow runs
gektor workflow inspect <run-id>
```

No model configuration or TUI is involved. The record survives process restarts.
Running this create recipe again fails with a revision conflict; it does not
replace the saved note. To update it, use its current revision in
`expected_revision`, or reference the revision returned by a preceding read step.
