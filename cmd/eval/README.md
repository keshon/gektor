# eval

`eval` scores agent runs against frozen workspace, tool and answer criteria.

`main.go` dispatches the CLI and subprocess workers. `evaluation.go` owns the
run lifecycle and scheduling. Probe definitions, fixture setup, execution,
backend observations, trace checks, and result reporting each live with their
corresponding code in this package. `followup.go` checks each intermediate
workspace before a simulated edit and the next user turn.
