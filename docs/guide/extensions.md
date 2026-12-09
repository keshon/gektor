# Connect tools and skill libraries

Use MCP servers to add tools and skill libraries to add instructions. Neither
grants extra permissions. Start with a server you trust; in Agent, connect it
from **Run > MCP servers…** or `/mcp`.

## Agent discovery

`discover_capabilities` searches pack IDs, descriptions and known tool names.
Query words match in any order; exact names rank first. Results contain
`capabilities`, `total`, `more`, and `next_offset` when another page exists. Pass that
value as `offset`; `limit` defaults to 50 and accepts 1-100.

The state is `configured`, `active`, `failed`, or `unavailable` for a saved catalog whose
source is missing. Activation does not establish readiness or grant permission.
Discovery never connects adapters. Native and configured executable tool names
are searchable immediately; remote MCP names become known after connection.
An empty search suggests a shorter query or an unfiltered inventory.

Skills use the same word matching through `system_info` with `group=skills`.
Its `filter`, `offset`, `limit`, `total` and `next_offset` support the same search
and paging flow. `group=tools` lists PATH executables, not Agent tools.

## Saved MCP servers

In Agent, open **Run > MCP servers…**, or use `/mcp`, to list, add, edit, delete, import,
enable, and connect servers. The manager uses the same capability catalog as
file-based extensions. Changes are allowed between agent turns.

User-added servers are saved under `~/.gektor/mcp/`. The list also shows the
bundled Playwright integration, available on demand by default. Origin is separate
from loading and connection state. Bundled commands cannot be edited, deleted
or replaced by import; their availability and loading settings can be changed
for the current launch. Browser flags select its channel, profile and headless mode.

**On demand** exposes tools only after `enable_capability` activates the server
in a conversation. **On load** activates tools when a conversation is prepared.
The saved `on_load` field retains this loading preference. **Connect** checks the
handshake and discovers tools; it never changes loading or activates a conversation.
**Disconnect** closes transport but retains activation; the next tool call can
reconnect. **Disable** removes the server from new discovery and blocks calls
through already activated tools. Re-enable to permit use again.

Activations belong to each conversation; MCP connections are shared within one
GEKTOR launch. This does not isolate server-side state between conversations.
Reopening a saved conversation restores its activated schemas without connecting
until use. Changed adapter definitions invalidate old wrappers and may require
a fresh conversation. Give imported servers a description naming their purpose
so the agent can find them before connecting.

The importer accepts `{"mcpServers": {...}}` objects with `url` and `headers`, or `command`
and `args`. An optional `type` accepts `http` or `streamable-http` for URL servers,
and `stdio` for commands. A mismatched or unsupported type fails before saving.
Import rejects existing IDs unless replacement is explicitly selected.
In the MCP servers form, choose **Paste JSON** to paste the configuration into
a multiline field, or **Import file** to read it from a file. Choose **Import**
to save the servers. This does not connect them or call their tools.

For example:

```json
{
  "mcpServers": {
    "reference": {
      "url": "https://example.com/mcp"
    }
  }
}
```

Replace the example address with your server's endpoint.

MCP string arguments named `base64` or marked `contentEncoding: base64` also
accept a local `<argument>_file` path. For example, call an upload tool with
`{"slug":"article","name":"cover.webp","base64_file":"images/cover.webp"}`.
Supply the file path or the original string, never both. GEKTOR reads a regular
file of at most 8 MiB inside the workspace, encodes it, and sends the original
argument to the server. File bytes are not added to model history. File access
is included in permission resources; paths escaping the workspace are rejected.
This is a client feature, so the remote server still receives standard MCP.
Restart GEKTOR and start a fresh conversation after upgrading adapter schemas;
saved conversations retain their previous tool catalog.

Use replacement import to rotate HTTP credentials. Subprocess environment
credentials use `env_refs`, mapping destination names to existing environment
variable names; inline `env` import is rejected.

HTTP header values are stored separately under `~/.gektor/credentials/`; server
files contain opaque references. Windows encrypts them with DPAPI for the current
user. Other platforms use owner-only files in a private directory. References
are bound to an HTTPS origin and header name. Authenticated connections refuse
redirects. OAuth login is not implemented.

CLI management works without an LLM backend:

```powershell
.\gektor.exe mcp list
.\gektor.exe mcp import C:\path\to\mcp.json
.\gektor.exe mcp connect yougile
.\gektor.exe mcp inspect yougile
.\gektor.exe mcp revoke yougile
.\gektor.exe mcp disable yougile
.\gektor.exe mcp enable yougile
.\gektor.exe mcp delete yougile
```

`connect` checks the handshake and tool catalog, then closes its connection when
the CLI command exits. `save FILE` adds or updates a server definition;
`import-replace FILE` explicitly replaces matching imported definitions.
`import -` reads JSON from stdin. A saved definition uses `id`, `description`,
`url` or a `command` array, `enabled`, optional `on_load`, `header_refs`, and
`env_refs`. Unknown or conflicting adapter IDs are rejected at launch.

`inspect ID` reads current saved metadata: endpoint (or executable), transport,
revision, enabled state and revocation status. It resolves no credentials, starts
no process and omits credential references and command arguments. Each saved
adapter retains its definition revision. It checks current metadata before
connecting and before tool calls. An external change to its URL, command,
credential references or description requires reloading the configuration and
reviewing the new permission target. Argument URL/path checks still apply;
the binding target is an additional permission resource.

`revoke ID` permanently disables that saved name, including connected sessions.
Markers live under `~/.gektor/mcp/revoked/`; deleting and importing the name again
does not restore access. Disable/enable remains reversible. Calls already started
may finish, and closing sessions remains possible. Existing credential checks also
reject deleted/revoked sources and require reconnect after secret rotation.

Named binding pins apply to saved MCP definitions. Bundled integrations, direct
`-mcp` launch arguments and explicitly selected capability files retain their
existing launch configuration; they do not acquire saved-name revocation controls.
MCP activation exposes Agent tools, not implicit workflow nodes.

Server failures are visible in Details, including failures from agent-triggered
activation. Tool calls retain normal permission checks. On-load connection
failures remain visible without blocking unrelated tools; retry activation when ready.




## Loading tools

The agent searches `discover_capabilities` by ID or description, then calls
`enable_capability` with the selected ID. Discovery returns metadata only.
For on-demand packs, the activation reply lists tool names and instructions.
The agent uses `call_capability` with the pack ID and tool name. It can omit
`arguments` to inspect the schema, or pass an object to execute the tool.
Validation and permission rules apply to the underlying tool and its resources.
After a validation error, inspect the exact schema by omitting `arguments`,
then retry with the required fields. If the schema is saved as tool output,
retrieve it with `read_output` using the returned ID.

On-demand activation keeps the request's tool list fixed, so the model can
reuse its cached prompt prefix. The active catalog is saved with the session
and restored after compaction or reopening. On-load tools expose their
individual schemas and are called by name.

Executable activation registers tools. MCP activation connects to discover the
remote catalog. A separate call executes the requested tool action.

Executable tools are named `cap__<pack>__<tool>`. MCP tools use
`mcp__<server>__<tool>`. The existing `-mcp` flag still connects eagerly.
Bundled Playwright is always registered and uses the shared capability lifecycle
through `enable_capability` with `id=browser`. The optional `-browser` flag selects
Chrome (the default) or Edge. ID `browser` is reserved for the bundled integration. IDs starting with
`native_` are reserved for native tool packages. Rename any configured pack
using that prefix before launching this version.

Built-in web tools remain available from the first model request. They now use
the same activation manager as optional packs and persist as `native_web`.
Native tools keep their public names and execution permissions. Their saved
definitions are checked against the current build before a resumed run; a
mismatch requires compatible code or a fresh session. Other always-present
native tools are reconstructed normally and are not saved as capability packs.

Built-in `native_images`, `native_files`, `native_documents`, `native_media`, `native_ssh` and
`native_workflows` load on demand.

`native_ssh` provides `ssh_exec`, `ssh_upload` and `ssh_download`. The same
operations are workflow nodes. Configure named connections in the user's
`.gektor/ssh.json`; see [SSH operations](../reference/ssh.md#ssh-commands-and-file-transfers).
Credentials stay outside tool arguments and recipes.
Use **Run > Tools… > SSH** to add or edit connections, select password or
key authentication, and test a saved connection. Windows offers protected
password/passphrase entry in a separate masked prompt. CLI profiles and
environment-variable setup are described in
[credential setup](../reference/ssh.md#supplying-credentials-in-the-cli-and-tui).
`native_files` provides `download_file`, `archive_list`, `archive_create` and
`archive_extract` as ordinary agent tools. The same operations are workflow
nodes. ZIP, TAR, TAR.GZ and GZIP are supported. Listing is read-only; the other
operations create new files or folders. Existing outputs are preserved. None needs an external
program. See [file operations](../reference/operations.md#file-downloads-and-archives)
for inputs and limits.

`native_documents` provides `docx_read`, `xlsx_read` and `pdf_read` for bounded
text, table, cell and metadata reading. The same read-only operations are
workflow nodes. See [document readers](../reference/operations.md#reading-documents) for paging
and limits. No document generation, OCR or external programs are included.

`native_media` provides YouTube playlist listing, video metadata, captions and
downloads, plus local media inspection, conversion, clips, frames and merging.
With `backend=auto`, YouTube tries kkdai first and retries source failures with
yt-dlp; other sites use yt-dlp directly. Explicit backend selection disables
fallback. FFmpeg handles conversion and merging; ffprobe inspects local files.
Use **Run > Tools… > Media** in either terminal mode to edit executable
paths or explicitly check their versions. `media_status` reports local
requirements during operation preparation. See
[video and audio](../reference/operations.md#video-and-audio) for arguments,
backend selection, executable paths and limits.

See [image workflows](../reference/recipes.md) for tools, limits and the recipe format.

The prompt includes a bounded map of optional pack IDs and descriptions from
the discovery catalog. Each initial description is limited to 96 characters;
discovery returns the complete description. A known ID can be enabled without a preceding search.

Activated catalogs persist through compaction. For adapter packs, resume restores schemas without
connecting. The first tool call reconnects and compares the current configuration
and catalog with the saved fingerprint. A changed catalog requires a new session.
A missing adapter fails its tool call; other work can continue. Older transcripts
without saved catalogs migrate from successful activation results on resume.
Missing catalogs and operational instructions are appended again after compaction;
the system prompt remains stable.

`read_only` and `concurrent` default to false. These are declarations made by
local configuration, not claims accepted from a remote server. A restored
read-only pack can run in Plan. Plan can activate native packages without IO;
external-pack activation remains blocked, including packs declared read-only.
Activation and subsequent tool calls still pass through permission checks. Discovery
and skill loading work in Plan. Concurrent execution requires `read_only`.
These declarations do not sandbox processes; use them for trusted adapters.

Mixed packs can override policy per exposed tool name:

```json
"tool_policies": {
  "mcp__social__read_post": {
    "read_only": true,
    "concurrent": true,
    "resource_fields": ["url"]
  },
  "mcp__social__copy_post": {
    "resource_fields": ["source", "destination"]
  }
}
```

Unspecified values inherit the pack defaults. `resource_fields` names top-level
string arguments; every selected resource is authorized before execution.
An empty array clears the inherited resource selection. Unknown tool names
fail activation. Policy changes require a new session, like other catalog changes.

For subprocess credentials, use references rather than values:

```json
"env_refs": {"READER_TOKEN": "MY_READER_TOKEN"}
```

The destination variable is provided only to that adapter. References resolve
when an executable runs or an MCP process connects; missing values fail that
operation. MCP restarts reuse their connection's resolved environment. Each tool
call first checks that its credential references still resolve to the connection's
values. A missing/revoked source stops the call; a changed value requires a
reconnect (or host restart). A running call is not cancelled by later revocation.
HTTP MCP packs do not accept `env_refs`; use `header_refs` created by the
MCP manager for HTTP credentials. Executable and stdio MCP processes both use
the native scrubbed environment plus explicit references. Known credential
values are redacted from returned text and errors; adapters must still avoid
logging secrets or returning encoded/transformed credentials. This is not process isolation.

MCP calls default to 60 seconds; `timeout_seconds` overrides that limit up to
600 seconds and parent cancellation always wins. Initial MCP discovery has a
separate 20-second limit.

`resource_field` selects a nonempty string argument for permission matching.
For example, `-deny "cap__widgets__*=private-*"` blocks matching widget keys.
`-deny "enable_capability=widgets"` blocks activation. Tool patterns accept
case-insensitive globs, including `mcp__reference__*`; later rules win.
Every actual call is authorized again under the current policy.

## Built-in social reader

The `social` capability is compiled into GEKTOR. It needs no extra executable
or configuration file. Discover it, enable `social`, then call
`cap__social__read_post` with an HTTPS X/Twitter post URL. Discovery and
activation make no network requests. Until activation, its tool schema and
instructions do not enter the prompt. A configured pack with ID `social`
replaces the built-in provider.

The reader uses the [FxTwitter API](https://docs.fxembed.com/api/introduction/).
It exposes four reads:

| Tool | Input | Result |
| --- | --- | --- |
| `cap__social__read_post` | `url` | One public post |
| `cap__social__read_thread` | `url`, optional `cursor` | Focal post, thread and one page of replies, recent first |
| `cap__social__read_timeline` | `handle`, optional `cursor`, `limit` | One page from a known account |
| `cap__social__read_trends` | optional `limit` | Provider-selected topic names and context |

Timeline and trend limits request 10 entries by default, with a maximum of 20.
Timeline providers may ignore that count; the reader retains the provider page
to avoid skipping posts when following its cursor. Thread reads retain the
provider's reply page. A safety cap of 100 entries per post/thread/reply list
still applies. Follow `next_cursor` while
`more` is true. A cursor advances provider pages; it cannot recover locally
omitted content when `truncated` is true.

Requests send post IDs, account handles and cursors to FxTwitter. Results retain
source and retrieval time. Media URLs are returned without downloading media.
Requests have a 20-second deadline, a 2 MiB response limit and a 40 KiB normalized
output limit. Access failures, malformed responses, partial conversations and
truncation fail the operation while retaining available structured evidence.
An unavailable timeline is not evidence that the account has no posts.

The provider currently documents public post/account search as unavailable.
Trends do not include matching posts or guarantee regional coverage. Account
timelines are not personalized home feeds. Private posts and Instagram are not
supported, and thread/reply coverage depends on the provider. No API key is
required. Sessions that activated an older social catalog must start a new
session to use the expanded catalog.

Compiled Go integrations supply a capability loader returning tools through
the existing agent tool interface. They share activation, persistence,
permissions and catalog validation with executable and MCP adapters.

## Skill libraries

Roots have the following precedence, from lowest to highest:

1. Built-in skills shipped with GEKTOR
2. `~/.agents/skills`
3. `~/.gektor/skills`
4. `skill_roots` in declaration order
5. Workspace `skills/`
6. Workspace `.agents/skills/`
7. Workspace `.gektor/skills/`

### Built-in and workspace skills

Put a guide in `internal/workspace/builtin/` when it should ship in the
executable and serve any workspace. Built-ins cover shipped capabilities
(`workflows`, `visual-investigation`) or general end-user tasks
(`research-sources`). The research skill loads topic directories on demand.

Put development guides and project-specific conventions in the repository's
top-level `skills/`. Gektor discovers these when this repository is the active
workspace or you explicitly configure the directory as a skill root. Release
archives include the files for use as a skill library.

The startup catalog labels the resolved entry as `builtin`, `workspace`, or
`library`. Use `system_info group=skills` for its exact source and
`load_skill` to read it. Paths such as `builtin:workflows/SKILL.md` are skill
identifiers. A higher-precedence skill with the same ID replaces the catalog
entry and the guide returned by `load_skill`.

The workflow capability and dedicated workflow author/editor use the shipped
guide as their tool reference. A skill override only affects skill discovery
and loading. Tool availability and permissions follow the active role and
application settings.

Relative configured roots resolve against the configuration file's directory.
Discovery is recursive and skips directory symlinks. Later roots override the
same ID; duplicate IDs inside one root are skipped with a warning.
Malformed skills do not prevent valid skills from loading. Discovery warnings
appear in the initial catalog and `system_info group=skills`.

Use YAML frontmatter with `name` and `description`. Names use lowercase letters,
digits and single hyphens, with a maximum of 64 characters. Descriptions retain
up to 1024 Unicode characters by default, including YAML quoted and multiline
values. Set `GEKTOR_SKILL_DESCRIPTION_LIMIT` to a positive integer before launch
to change this limit. Legacy guides
without a name use their package path as an ID. Frontmatter is limited to 16 KiB.
Only metadata enters the bounded initial catalog.

The initial catalog uses IDs and descriptions shortened to 120 characters.
If the list exceeds 2 KiB, only discovery instructions and the count enter the
prompt. Full metadata remains searchable through `system_info group=skills`.

For a new request in an interactive session, Gektor can show up to three
matching skill IDs and descriptions next to the turn. Matching uses the ID,
description, and optional YAML `keywords` list. Use short phrases that users
would type, including aliases in other languages. Keywords stay in the local
index. When no candidate matches well, the turn gets no shortlist. Guide bodies
and references still load on demand. Prompt budget reports show shortlist
cost separately as `skill_index`.

`system_info` with `group=skills` searches live metadata. `load_skill` with `id`
returns the full guide, source, base directory and SHA-256 digest. Supporting
text files use the same ID plus `resource`, relative to that package. Reads stay
inside that package through `os.Root`, including symlink checks; each file is
limited to 256 KiB. Workspace guides remain readable through `read_file`.
Skills provide instructions and never install tools or grant permissions.

Repeated guide loads use a short reminder in the outgoing model view only
when an identical complete guide is already present there. Matching includes
source, SHA-256 and body after output limiting. Truncated, offloaded or failed
loads do not count; supporting resources are read normally. The view is rebuilt
after compaction and on resume, so a retained load regains its full body when
the earlier copy is removed. The saved archive keeps the original results.

### Role availability

Set `main_only: true` on a configured pack to keep it out of subagent discovery,
activation and restoration. The default is false, preserving existing pack
availability. This restriction is independent of `read_only` and permissions.
Role constructors also reject `ask_user` and `delegate_task` in child registries,
including direct programmatic extras. A main agent without an ask callback cannot
acquire `ask_user` through an extra or pack.

Dynamically loaded packs still undergo a tool-name check before publication.
A loader that fails to declare its main-only requirement may run discovery
before that check; its forbidden tools are never published. Declare `main_only`
when the entire pack is unsuitable for children.


Инструкции MCP-сервера из ответа `initialize` передаются модели при активации capability вместе с локально настроенными инструкциями. Они относятся только к использованию инструментов этого сервера. Для получения изменившихся инструкций или каталога инструментов переподключите сервер и заново активируйте capability.
