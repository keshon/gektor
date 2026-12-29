# GEKTOR

GEKTOR is a terminal app for working with an AI coding agent and running
saved workflows. Ask Agent to investigate a bug, edit files and run tests.
Use a workflow for a job you want to repeat, such as turning a log into a
report and pausing for approval before saving it.

Agent connects to a local model server, an OpenAI-compatible API or an
eligible ChatGPT account. Workflows without model steps run offline when
their operations use only local data.

![GEKTOR terminal showing an Agent conversation](docs/images/gektor-demo.webp)

## Get started

Download and extract a [Windows or Linux release](https://github.com/keshon/gektor/releases).
On Windows, run `start-tui-agent.cmd`, or `bash ./start-tui-agent.sh` in Git Bash.
On Linux, run `./start-tui-agent.sh`.
Release binaries need no Go installation.

[Run your first task](docs/start.md) or
[build a two-step workflow](docs/guide/workflows.md#create-a-two-node-recipe)
without a model.

- [Work with Agent](docs/guide/agent.md): plan, edit, inspect results and retry.
- [Connect a model](docs/guide/models.md): local servers, APIs and ChatGPT.
- [Files, images and media](docs/guide/files-and-images.md): attachments, document reading and media downloads.
- [Workflow examples](examples/workflows/README.md): recipes with requirements and run instructions.
- [All guides and reference](docs/README.md), including browser, SSH and scheduling.

## Permissions and verification

Plan allows read-only tools. Act allows changes under the current permission rules.
Shell commands and external tools run with your account's permissions; the
workspace is not a sandbox for them. Read the [permission guide](docs/guide/permissions.md)
and [security policy](SECURITY.md) before granting sensitive access.

Review diffs and test results after a task. A successful tool call does not prove
that an entire change works. Browser checks require installed Node.js and Chrome
or Edge; image understanding requires a vision-capable model.

## Development

See [Build and contribute](docs/development/README.md), [Architecture](ARCHITECTURE.md)
and the [eval runner](eval/README.md). The [website](website/README.md) publishes
these documentation sources alongside the landing page.

Reusable Bubble Tea controls are in [pkg/tui](pkg/tui/README.md), with an offline
workbench example. They share GEKTOR's root Go module.

[MIT license](LICENSE).
