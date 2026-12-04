# Check an app in a browser

Enable Chrome or Edge for a task, then ask Agent to interact with the actual page. Start your app separately and include its local address in the request.

## Enable browser checks

GEKTOR uses its MCP connection for browser automation. The optional
[Playwright MCP server](https://github.com/microsoft/playwright-mcp) controls
installed Chrome or Edge. DOM snapshots, clicks, forms, JavaScript, console
and network checks work with text-only models. Visual judgment requires a
vision-capable backend. Built-in browser screenshots attach automatically;
custom MCP integrations may require reading the saved image with `read_file`.

The bundled browser integration is always discoverable and defaults to **On demand**.
Starting GEKTOR or opening MCP management does not check Node.js, download
Playwright, start a browser or load browser tool schemas. Node.js 20+ with npm
and Chrome or Edge are required only when the integration is activated.

On Windows, run `start-tui-agent.cmd`. Chrome is the default channel; optional
`-browser msedge` selects Edge.

```text
gektor -tui -workspace /path/to/project
```

The bundled integration appears alongside user-added servers in **Run > MCP servers…**
or `/mcp`. Connect, Disconnect, Enable/Disable and loading follow the same rules
as other MCP servers. Edit changes availability and On load / On demand for this
launch; browser flags retain channel/profile selection. See [MCP management](extensions.md#saved-mcp-servers).

For installed Edge, use `-browser msedge`. The agent calls `enable_capability` with `id=browser`
when its task needs browser interaction. Activation checks the pinned Playwright
MCP package in npm's cache. If unavailable, GEKTOR announces preparation and
downloads `@playwright/mcp@0.0.83` into that cache with a three-minute limit,
separate from the MCP handshake timeout. This needs internet on first use;
later activations reuse the cache. Node.js and browsers are not installed by GEKTOR.
Setup errors include the npm diagnostic. Disable the integration in MCP management
if you do not want browser access.

GEKTOR opens a visible Chrome or Edge window with a dedicated persistent profile.
It does not use your personal browser profile. Successful activation returns browser
instructions and exposes the MCP tools for the rest of that session. A connection
failure is a failed tool result with the server's diagnostic; ordinary coding
tasks can still run without a working browser installation.
First navigation checks that the browser itself can launch. The selected
browser must already be installed. A disabled integration cannot be activated
or used by existing tool wrappers.

## Page observations

After activation, `browser_observe` provides three modes without requiring the
model to parse echoed automation code or open browser-generated snapshot files:

| Mode | Returned observation |
| --- | --- |
| `text` (default) | Rendered text from the first visible article, main, or body, with URL, title and scope. Up to 3,000 Unicode characters per page; follow `next_offset` with `offset` |
| `controls` | Current accessibility snapshot with element references for interaction |
| `visual` | Current screenshot attached as image input. Fails explicitly when vision is unavailable or pixels cannot be delivered |

Built-in MCP browser results inline linked generated `page-*.yml` snapshots
and attach returned screenshots. Generated files stay in the browser's
private output directory. Explicit screenshots saved in the workspace are
also available to `read_file`. Observations are capped at 16 KiB with
explicit truncation markers. Successful calls omit echoed Playwright code.
Failed calls retain their diagnostics. Page data remains untrusted input.

Optional `expect_text` checks case-sensitive literal text in the rendered body,
independently of the article excerpt. A mismatch is a failed verification tool
result. This proves only that text was present at observation time. To check a
saved change, reopen/reload the page and inspect the actual saved value. A click,
HTTP success or success toast alone does not establish persistence. Visual
judgment and broader task completion still require the relevant evidence.

## Profiles and manual login

Profiles live under `~/.gektor/browser-profiles/<channel>/<name>/`, outside the
workspace. The default name is `default`. Chrome and Edge have separate profile
directories. Cookies and browser storage stay in these directories; conversation
`state.json` files contain only a reference:

```json
{"browser": {"channel": "chrome", "profile": "work"}}
```

Select an account/environment with `-browser-profile work`. Names are
case-insensitive and use 1–48 letters, digits, underscores or hyphens, starting
with a letter or digit. Opening a saved conversation restores its profile name
unless `-browser-profile` was explicitly supplied. Resume with the saved browser
channel; start a new conversation to change Chrome to Edge or vice versa.
Older conversations without a reference use the launch selection.

Profile files are created only when the browser is activated. Conversations can
reuse a profile, but only one GEKTOR process can hold it at a time. A busy profile
returns an error; close the other GEKTOR or select another profile. The operating
system releases the lock if GEKTOR exits unexpectedly. Deleting a conversation
does not remove its browser profile or sign you out.

For login or MFA, the agent uses `ask_user` to pause. Switch to the visible browser,
finish the manual step, and confirm completion in the CLI/TUI. Enter credentials
in the browser, not the conversation. The browser instructions require a fresh
DOM snapshot after handoff before further interaction. This uses the existing
operator prompt; no separate desktop application is required.

For unattended checks, add `-browser-headless`. Manual login requires restarting
without that flag. Both modes keep the same persistent profile. To sign out,
use the website's normal logout flow in the GEKTOR browser.

The automation cursor is on by default in visible browser runs. To change it
while the browser is open, go to **Run → MCP servers… → browser → Edit**, set
**Show automation cursor**, and apply. Gektor saves the choice locally. Use
`-browser-cursor` or `-browser-cursor=false` to override it for one launch.
Headless runs disable the cursor. Browser screenshots omit the marker.

## Custom MCP

Advanced configuration through the existing MCP option is still available.
Explicit custom MCP servers connect at startup and advertise their tools immediately:

```sh
./gektor -tui -workspace /path/to/project -mcp 'custom_browser=npx -y @playwright/mcp@0.0.83 --browser chrome --headless --isolated --image-responses omit --output-dir .gektor/browser'
```

For a custom MCP command, use `--browser msedge` for installed Edge. Omit `--headless` to see the
separate browser window. `--isolated` avoids using your personal profile and
discards its state on close. Custom MCP commands manage their own profiles;
GEKTOR's named-profile selection and lock apply to the built-in `-browser` path.

The server runs in the task workspace.

The example omits inline images to keep
DOM-based work cheap. With a vision-capable backend, `--image-responses allow`
also permits validated MCP image attachments. Saved screenshot links remain
references; read their workspace files with `read_file` to load the pixels.
For predictable screenshot paths, supply a workspace-relative filename.

Copy `skills/browser/` into the task workspace's `skills/` directory before
starting GEKTOR. Its catalog will advertise the guide; actual skill reads and
browser calls appear in history. No browser tools are loaded unless configured.
Browser checks must use these tools; shell launches and mass termination of
Chrome/Edge are not recovery steps.

Try: “Open the local app, exercise its main form, inspect console errors,
and save a screenshot. Verify the actual page; report any unverified visual
details.” The model still needs reliable tool calling; a browser does not
turn a text-only model into a vision model.

## Scenario diagnostics

Call `browser_diagnostics` before an interaction and pass its `next_since`
value as `since` afterward. The network report shows failures after that
request index. Start a new baseline after navigation or a tab change. Console
errors cover the current page. The report also shows any open browser dialog.
When the report links to `read_output`, the retained log contains the requests
after the cursor. Use `since: 0` for the full list.

Automatically named browser files use a private directory outside the
workspace for the browser connection. Use a workspace-relative filename for
screenshots you want to keep.
