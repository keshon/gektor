# workflow

`workflow` implements the Workflow TUI screen. New takes the screen's execution dependencies and draft; the caller closes the screen at shutdown.

`sample.go` supplies preview data from a previous run. The workflow service
checks permissions and runs isolated script tests.
