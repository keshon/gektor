# agenttools

`agenttools` adapts the workflow service to agent tool calls. `workflow_test_script` runs one transform on explicit JSON input using the same node permissions as a recipe.

`workflow_schema` accepts `fixture:true` alone. `workflow_test` runs a saved
recipe against a workspace fixture. `workflow_capture` exports a completed
run to a new file after inspection and write authorization.
