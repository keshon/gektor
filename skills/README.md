# skills/

Task guides for Gektor agents. Each entry gives a short checklist and points
to supporting material when the task needs it.

This directory holds opt-in guides for the active workspace.
Guides that should ship in the executable and work across workspaces belong
under `internal/workspace/builtin/`. Keep project conventions here even when
some advice also applies elsewhere.

Use `skills/<id>/SKILL.md` with a lower-kebab-case `name` and a one-sentence
`description` in YAML frontmatter. Gektor keeps the initial catalog bounded.
Optional `keywords` list short phrases users might type, including aliases in
other languages. Gektor uses them to find candidates for the current turn.
The model sees up to three skill names and descriptions.
With a larger library, use `system_info` with group `skills` and a topic filter
to find the ID. Load the guide with `load_skill` and pass a relative `resource`
path for any supporting file you need. Workspace guides also work with
`read_file`. Project guides override library entries with the same ID. These
guides are available when Gektor runs in this repository. See
[skill roots and precedence](../docs/guide/extensions.md#skill-libraries).
Project/ancestor AGENTS.md instructions load automatically.

When writing or adapting a guide, follow [skill authoring](skill-authoring/SKILL.md).
Name the tools the workflow needs and give each reference a clear reason to load.

## Choose a guide

Choose guides by task. Read the relevant entry before loading any reference.

### Development

- Trace behavior, locate declarations or assess usages across files:
  [code-navigation/SKILL.md](code-navigation/SKILL.md).
- Write or edit Go: [go/SKILL.md](go/SKILL.md).
- Review or refactor Go boundaries and ownership: [go-readable](go-readable/SKILL.md).
- Review a diff, commit, or branch for defects: [code-review](code-review/SKILL.md).
- Write or edit TypeScript/TSX: [typescript/SKILL.md](typescript/SKILL.md).
- Inspect Git history, blame or diffs, or make commits:
  [git/SKILL.md](git/SKILL.md).
- Exercise a web UI, inspect browser errors or capture screenshots:
  [browser/SKILL.md](browser/SKILL.md).
- Start or test a local server or watcher:
  [dev-server/SKILL.md](dev-server/SKILL.md).
- Build a large feature incrementally or decide whether to delegate:
  [large-build/SKILL.md](large-build/SKILL.md).
- Create or edit UI mockups and export previews with the Figcraft CLI:
  [figcraft/SKILL.md](figcraft/SKILL.md).

### Design

- Design a new web interface: [frontend-design](frontend-design/SKILL.md).
- Build a product or marketing landing page: [landing-page-design](landing-page-design/SKILL.md).
- Redesign a live page or port an approved prototype: [web-redesign](web-redesign/SKILL.md).
- Assess the viability and systems of a game concept: [concept-teardown](concept-teardown/SKILL.md).
- Design game HUDs and menus: [game-ui-ux](game-ui-ux/SKILL.md).
- Implement Godot layouts and focus: [godot-ui-control](godot-ui-control/SKILL.md).

### Writing and research

- Organize repository documentation: [docs-layout](docs-layout/SKILL.md).
- Audit and rewrite existing documentation: [docs-revision](docs-revision/SKILL.md).
- Draft plain, factual publication copy: [ai-writing-detox](ai-writing-detox/SKILL.md).
- Revise a draft while preserving its voice: [humanizer](humanizer/SKILL.md).
- Rate individual publication claims: [fact-check-workflow](fact-check-workflow/SKILL.md).
- Establish the provenance of uncertain evidence: [source-verification](source-verification/SKILL.md).

### Gektor capabilities

- Inspect image assets, measure compression, resize, convert or compare:
  [pixelita/SKILL.md](pixelita/SKILL.md). Uses native Pixelita tools;
  measurements and optimization work with text-only models.
- Identify pictured objects or compare visual references: the bundled
  `visual-investigation` skill covers attachment IDs, crops and browser evidence.
- Create, connect, validate and schedule workflows: the bundled
  [workflows guide](../internal/workspace/builtin/workflows/SKILL.md) is available
  as `load_skill` ID `workflows` in every workspace. Capability activation also
  provides this guide. Project or user workflow skills can override the catalog entry.

Read-only roles cannot execute shell commands or write files; follow only
steps their available tools support.
