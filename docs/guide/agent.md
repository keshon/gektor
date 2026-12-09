# Work on a project with Agent

Describe a task, inspect the proposed approach in Plan, then switch to Act when you want changes. Start with [Get started](../start.md) if you have not selected a workspace and model.

## Do a task

1. Check the workspace in the top menu row. Check the model above the
   conversation in Commander or below the draft in Modern.
2. Choose **Plan** in the Run menu to discuss and inspect, or **Act** to allow changes.
3. Type your request and press `Enter`. Use `Ctrl+O` for a new line.
4. Read the reply and tool summaries. Answer questions or permission requests.
5. Review the result. Send a follow-up in the same conversation if needed.

Plan uses read-only tools. Act allows changes under the current permissions.
Switching between them keeps the conversation. **Run > Ask permission / Full
access** controls approval of policy Ask decisions for the open session. Plan
restrictions and explicit deny rules still apply; see [permissions](permissions.md).

For example, start with:

> Find where this app saves settings. Explain what happens when saving fails.

After reviewing the answer, switch to Act and ask:

> Fix that failure path and run the relevant tests.

## Read history and tool results

History contains messages, replies, thinking, tool calls and system notices.
A successful tool call does not mean the whole task has been verified.

Compact tool rows show the action and its target.
Click the tool name to inspect its arguments and output.
From the keyboard, use `Ctrl+T`, select a call and press `Enter`.

The inspector opens beside history, or fills the screen in a narrow terminal.
`Tab` changes focus. Arrow keys, page keys and the mouse wheel scroll it.
`Esc` closes the focused inspector; its close button works too.

Scrolling up lets you read without following new messages. Press `Ctrl+End`
or `F7` to return to the latest message in either UI style.

The **View** menu controls how history looks:

| Option | Display |
|---|---|
| Thinking | Expanded text, collapsed summary or hidden; click to cycle |
| Tool calls | Expanded details, one tool per line or name badges packed into wrapped lines; click to cycle |
| System messages | Show system notices |
| Speaker names | Show participant names |
| Message labels | Show tags such as THINKING and RESPONSE |

`Ctrl+G` cycles collapsed, expanded and hidden thinking. It does not shorten the normal reply.
Tool names remain clickable in every mode. View choices and the theme are saved. Hidden content remains in saved history.

Settings > Appearance offers Dark, Light, One Half Dark, One Half Light, Solarized
Dark and Solarized Light. **Status animation** sets how Agent signals active
work in either UI style. Choose **Braille spinner**, **Blinking square**, or
**Blinking text**, then press Apply to save your choices.
The `/theme <name>` command saves and applies it immediately; use `/theme` to
list the names.

## Code in replies

Agent uses the language tag on a Markdown code fence for syntax coloring.
It preserves the supplied code, including indentation and syntax errors, and
wraps long lines to fit the terminal. Tabs display as four spaces. The saved
conversation keeps the original Markdown.

## Web search

For general web search, Agent tries DuckDuckGo, Brave Search, Bing, then English
Wikipedia in that order. It moves to the next engine when a search fails or
finds no results. Ask for a specific engine, such as Wikipedia, to search only
that source. These integrations work without API keys.

## Stop, retry and continue

Press `Esc` to stop an active turn. Stopping does not undo completed changes.
If a popup is open, Esc may close it first.

You can send another message while Agent is working.
It waits for a model/tool boundary and does not interrupt a running tool.
The queue summary shows how many messages are queued and previews the latest
one. It appears above the draft in Commander and below it in Modern. Click the
count in Commander or the summary row in Modern to open **Message queue**. In
both styles, use `Alt+Q` or **Run > Message queue**
even when the queue is empty. Commander also shows **Queue** in its bottom
strip while a turn runs.
Messages appear oldest first. Select any message, then use:

- `Enter` to read its full text and image names.
- `Ctrl+E` to edit it in a separate window. Save keeps its position and images.
- `Delete` to remove it.

Your current draft and its images stay intact. Cancel leaves the queued message
unchanged. Delivery does not wait for you to open the queue: a quick reply can
leave little time to edit. Once the agent receives a message, it is read only.

A row marked **No longer queued** is also read only; its disappearance alone does
not prove receipt. Closing the list drops these old rows.

If it is received while you are
editing, Save explains what happened and keeps your edit visible so you can copy
it. If a permission request or question interrupts the editor, `Alt+Q` reopens
it after you answer.

The latest-message shortcuts still work in the composer: `Ctrl+E` brings the
latest queued message back to an empty draft; `Ctrl+X` removes it.
While a run is active, **Enter** sends a clarification to the current run.
**Tab** queues the draft for the next run instead; when the suggestion picker is
open, Tab still completes the suggestion. You can queue multiple drafts. After
each successful run, the oldest queued draft starts automatically if the
composer is empty. Otherwise, the drafts stay in the queue. A new clarification
does not pull them into the current run.

**Steer pending** means the clarification is waiting at a model/tool boundary.
Once it is added to the current run's history, it appears in the transcript.
**Steering** in Run (`/steering on|off`) is on by
default and shown as `STEER`. It lets a clarification skip tool calls that
have not started; turning it off lets the current batch finish first. Neither
setting cancels an active generation or an already admitted tool, and sending a
message never grants permission.

`RETRY` means Agent is trying a request again. `429 RETRY` identifies rate
limiting. The badge shows the remaining wait when known. For the transport and
specific retry cause, see [session diagnostics](troubleshooting.md).
A provider quota or billing denial is not retried automatically. If a stream
already produced partial output, GEKTOR does not automatically replay it.
After a failed turn, `/retry` continues from the saved checkpoint; it does not
roll back files. Read the error and check completed work first.

## Background processes

Open **Run > Background processes…**, or use `/processes`, in Agent or Workflows.
The searchable table shows processes started by this GEKTOR launch, including
their managed ID, status, PID, session and command. It does not list arbitrary
system processes or reconnect to processes from an earlier launch.

Press `Enter` for exact arguments, workspace, owning session and captured output.
Output is a bounded snapshot; reopen it for newer output. Reading it does not
consume the Agent's output cursor or completion notifications. `R` refreshes the
list. `S` asks to stop the selected process and its children; confirmation starts
on Cancel. Stopping runs asynchronously. Exited entries remain available for
inspection, with Stop disabled.

Completion notifications show the process ID and completed/failed status. Open
its details for captured output and failure information. The Agent can retrieve
logs with `check_background`; notifications do not copy command output into the
conversation.

Background processes can outlive an Agent turn. Closing GEKTOR or restarting it
to apply settings stops the processes owned by that launch. A saved workflow
schedule remains saved, but needs a running workflow service to execute.
