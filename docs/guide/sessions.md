# Reopen a conversation and manage context

Use the session list to reopen a conversation. Compaction shortens the model's working context while retaining the saved archive. Sessions do not back up project files.

## Save and reopen a conversation

CLI, TUI and Desktop share `~/.gektor/sessions/`.

To import older CLI and Desktop conversations from `~/.gektor/tasks/`, close
older clients and run `gektor sessions migrate` once. It moves whole directories
without changing IDs. Locked sessions and conflicting IDs stay in place.
You can rerun the command after resolving conflicts. Old `-resume` and `-fork`
paths still work after migration.
Choose **Open session…** in the Session menu, or press `Ctrl+P`, to search and reopen one.
The conversation opens at the latest reply. If you open a match from saved
message history, it jumps to that message. Opening a session does not send a
new model request.

For a new conversation, Agent tries to generate a short title from the first
message before requesting the first reply. If naming fails or times out, the
session uses the first line of the message.

Choose **Copy session ID** or **Copy session path** in the Session menu to copy
a reference to the current conversation. The path is the full session folder
path, containing `state.json` and its logs. These actions also work during a run.
On narrow terminals, use the Session menu (under **More…** when needed).

The list searches session titles and saved message history across workspaces.
Use `Ctrl+F` to toggle the current-workspace filter; each result shows its assigned
workspace. Opening a session restores that workspace, not the current directory.

Use `Ctrl+R` in the session list to rename it, or `Ctrl+D` to open the deletion
prompt. Press Enter to save a rename or `Y` to confirm deletion. Modern also
shows clickable **Save**, **Delete** and **Cancel** buttons in these prompts.

Choose **Session > Add to favorites** or **Remove from favorites** for the
current conversation. Favorites persist across launches and appear first
among the results that match your search and workspace filter.

Choose **Session > Delete sessions…** to select saved sessions for deletion.
Press `Insert` to toggle the current mark and move down one row, or click
the checkboxes to mark rows directly. `+` marks every matching session
and `-` clears those marks, including rows below the visible list. These
shortcuts work in both session pickers. Marks outside the current filter stay
selected. Paste a plus or minus sign to include it in a search.

Press `Delete` or click **Delete** to replace the picker with a confirmation.
It shows the session name for one session or the count for a batch. With no
marks, it uses the current row. Choose **Delete** to proceed, or press
`Esc` to return to your marks. **Cancel** has initial focus.

Choose **New session** in the Session menu, or press `Ctrl+N`, for a fresh conversation.
Unsent drafts are kept while the app is open, but are not saved across exit.

### Restore a missing workspace

If the saved directory is missing, or an older session has no workspace assigned,
opening stops with an explanation. Choose the intended workspace with **GEKTOR > Change workspace…**,
then press `Ctrl+W` on the session and confirm with `Y` or Modern's **Assign**
button. Press `N` or `Esc` to cancel. Reassignment updates the session's
workspace metadata and leaves project files where they are.

An explicit workspace switch also updates the active saved session
once the replacement services have been initialized, without needing another
agent run. A failed initialization does not stamp the new workspace.

### Session titles

New Agent conversations first use the opening message as a title. Before the
first task request, GEKTOR asks the selected backend once for a short title in
the user's language. This separate request has no tools or conversation history
and an eight-second timeout, so the first turn can take longer to begin.
A failed, timed-out or cancelled title request keeps the original title; manual
renames take precedence. Existing sessions and forks keep their titles.

## Compaction and earlier decisions

Long conversations may be compacted to fit the model's context window.
If the model cannot produce a usable checkpoint, automatic compaction can
continue with recorded facts and recent turns. The full saved archive remains available to read and search.
You can also use `/compact` while idle.
A session is not a backup of project files.

Ask the Agent to find an earlier decision or tool result, for example:
"Find where we discussed the queue bug and quote the original message."
It can search this session's saved archive even after compaction. It can also
inspect which messages and instructions were in its current model request.
Use [cross-session search](#read-earlier-messages) to recover a decision from
another saved conversation.

## Session history and context

The Agent can search its saved conversation, including records removed from its
working context by compaction. Retrieval runs locally without calling a model
or a separate memory service. The Agent reads the tool result on its next turn.

These read-only tools answer different questions:

| Tool | Use it for |
|---|---|
| `history_read` | Earlier user requests, decisions, messages and tool results in the saved archive |
| `history_search` | Literal text matches from other saved sessions in the current workspace |
| `inspect_context` | Which archive records are included in the calling model request, its instructions, advertised tools and recorded system prompt versions |

### Read earlier messages

For example, `history_read` with `{"query":"queue","count":3}` finds matching
records. Each result has a stable, one-based message ID. Open an original with
`{"start":42,"count":1}`. To continue a search, keep `query` and pass `next_start`
as `start`. For a long message, keep its ID and pass `offset` from `next_offset`
with `count:1` and no `query`.

Search is literal and case-insensitive, not semantic or a regular expression.
Queries allow up to 256 characters. `count` defaults to 8 and allows at most 10
messages. During an agent call, reading its own session stops before the calling
response, so the search call cannot become its own match. Child archive reads
use the child's saved history.

For other saved sessions, call `history_search` with a query. It searches the
current workspace by default. Use `scope: "all"` when you ask to include other
workspaces. Open a match with `history_read` using its `session_id` and message
ID as `start`, and keep the same scope. Continue a bounded search by passing
`next_session_id` and `next_start` as `session_id` and `start`.

In the TUI, use `/history [query]` to open the search dialog. Pick a scope,
then select a result to open its original message. **Next page** continues the
same search.

### Inspect the current request

Start context inspection with `{}`. The overview lists available instruction
sections and included archive ID ranges. Use `{"view":"instructions","section":"identity"}`
to read the current persona section, when present. Follow `next_offset` to read
the rest.

`{"view":"revisions"}` lists saved system versions;
`{"view":"instructions","revision":1}` reads one. Instructions return at most
2,000 characters per page; tool, skill and revision lists are paged too.

The overview also pages its archive ranges and rewritten IDs with `next_offset`.
Pass that value as `offset`, keeping the same view, section and revision.
Offsets start at zero and count characters for instructions, items for lists.
The `directive` and `summary` sections describe only the current request and
cannot be combined with a historical `revision`.

Archive presence does not prove current context inclusion. Included records may
also have shorter reused tool results or rejected calls removed; the manifest
marks those IDs as rewritten. Skill inspection lists retained successful load
records, not every available skill or proof that full skill text remains.

### Interpret saved prompt records

System prompt tracking starts with this feature. A prompt recovered from an old
archive is marked `saved_archive`, with original delivery unknown. New versions
are recorded before the provider call; a saved record alone does not confirm
that the backend received it. These records show text, not how a
settings change was applied. They do not expose provider templates, caches or
private reasoning. The latest request manifest is saved; full request bodies are
not duplicated on every step.

Use `history_read` for earlier messages, including steps removed by compaction.
Select a child archive with `delegate_call_id`. When `history_search` is available,
it finds other saved sessions in the workspace. Open a match with `history_read`
using its `session_id` and message number. Use `inspect_context` to check what
the model received in the current request, even without a saved archive.

## Remembering facts and preferences

Memory is a local library of short facts, decisions, and preferences shared
across sessions and workspaces.

- `/memory save <what to remember>` asks the Agent to use the current conversation
  and save a concise fact with `memory_save`.
- `/memory save --literal <text>` saves the supplied text without a model request.
- `/memory` opens the library. Press `/` to filter it, or use
  `/memory search <query>`. Press Enter for details or use **More** to edit or delete.
- `/memory undo` removes the latest unchanged direct save from this app instance.

The Agent can save a durable fact on its own. New turns recall relevant facts
with their IDs and revisions. When `memory_update` finds a newer revision,
the Agent can refresh that entry with `memory_search` by exact ID and retry
the update. Gektor blocks saving the failed replacement as a new entry in the
same session. New and updated facts accept up to 600 Unicode characters.

Use `memory_search` for current facts. The Agent's archive tools omit automatic
recall and saved fact payloads. Editing or deleting a fact leaves the original
conversation intact, including any mentions in ordinary messages.

A successful edit takes effect in the next model request. Changes from another
session take effect on the next turn. When an earlier memory changes, a local
server may need to process the prompt again from that point. Saving identical
text in the same scope keeps the revision and timestamp. Current instructions
and permission rules take precedence.
