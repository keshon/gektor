# rpc

`rpc` adapts prepared agent sessions and operator workflow commands to
[stdio RPC](../../../docs/reference/rpc.md). `rpc.go` owns the run and gate
lifecycle. `operator.go` serves launch inspection and managed process controls. `session.go` handles archive browsing, saved session management and live input.
