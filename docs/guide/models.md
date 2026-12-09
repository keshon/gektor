# Connect a model

Agent needs a running model with reliable tool calling. Choose a local server, an OpenAI-compatible API or a ChatGPT account. Workflows without model steps need no connection.

## Model server

Start an inference server independently and wait for the model to load.
GEKTOR defaults to llama.cpp at `http://127.0.0.1:9931` in both CLI and the
first-run TUI profile. Configure other addresses under Model connection in Settings, or with
`-backend`; use `-backend-kind openai` for an OpenAI-compatible API.
KoboldCPP remains available through `-backend-kind kobold`.

For a ChatGPT account connection, run `gektor auth login` and select ChatGPT
in Model connection settings. See [authentication](../reference/cli.md#authentication-remote-providers).

GEKTOR does not install models or start, stop or supervise inference servers.
Readiness, server logs and recovery belong to your server setup. A lost
connection is reported as a request error.

## Local server or OpenAI-compatible API

Open **Settings > Model connection** and choose a **Provider**.

- **llama.cpp** uses `http://127.0.0.1:9931` by default.
- **LM Studio** uses `http://127.0.0.1:1234/v1` by default. Start its local server and load a model first.
- **OpenRouter** uses `https://openrouter.ai/api/v1` by default.
- **OpenAI-compatible** takes the API root supplied by your service, including `/v1` where required.

For custom OpenAI-compatible endpoints, GEKTOR tries Responses over WebSocket
and falls back to HTTP Chat Completions when the endpoint rejects that
protocol. No setting is required.

For a provider that accepts bearer keys, choose **Authentication**:

- **None** sends no key. Use it for a server that allows unauthenticated requests.
- **Environment variable** reads the named variable from GEKTOR's environment.
- **Saved key** uses a key stored for this provider and server address. Press
  `F6`, paste the key into the masked field, and press `Ctrl+S`. If you change
  the address, enter the key for the new address.

Keys are stored under `~/.gektor/credentials/providers/` (Windows account
encryption or owner-only files on Unix).

Choose a model from the picker or type its ID, then apply the settings.
In **Response settings**, set **Context window** to `Auto` to use the selected
model's reported limit. GEKTOR reads it from llama.cpp and KoboldCpp server
probes or from the model catalog when the endpoint supplies it, as OpenRouter
does. Without metadata, GEKTOR labels its fallback as an estimate. Enter a
number to cap the working budget. The status menu shows the working budget
and the reported model limit when available.

For llama.cpp, **Response settings** also offers temperature, top P, top K,
min P, presence penalty, and repetition penalty. Leave a field blank to use
the server value for that setting. An entered zero overrides the server where
the field accepts zero. See [profile fields](../reference/configuration.md#profile-files)
for the JSON names.

From the extracted application folder on Windows:

```powershell
.\gektor.exe -tui -backend-kind llama -backend http://127.0.0.1:9931
.\gektor.exe -tui -backend-kind lmstudio -model your-model -context-limit 16384
```

These are alternative connections. On Linux, replace `.\gektor.exe` with `./gektor`.
To use an environment variable from the CLI, pass `-api-key-env NAME`. See
[authentication precedence](../reference/cli.md#authentication-remote-providers).
GEKTOR does not automatically load `.env`.

Cached tokens still occupy context. Use `/context` to compare component
estimates with the backend's measured prompt size when available. Use
`/compact` while idle to shorten a long conversation. See
[sessions and context](sessions.md).

## Estimate API spend

GEKTOR can combine a manually entered provider total with estimated charges
from its own model requests. It does not read the billing dashboard and needs
no billing or admin key. This is an opt-in feature for HTTPS OpenAI-compatible
and OpenRouter connections, not for local inference or ChatGPT subscriptions.

### Set up and sync in the TUI

1. Stop active runs, wait for charges to appear, and refresh the provider
   dashboard. Open **Settings → API spend…** (`/spend`) and enter **Already
   spent (USD)** and **Warn at (USD)** for the same budget. For example, enter
   `16.91` and `94` if you have spent $16.91 and want a warning at $94 total.
2. Save. GEKTOR uses the entered amount as the new starting point and adds
   estimates for requests started after saving. The normal TUI restarts with
   the conversation and draft retained; temporary launches need a manual
   restart. Restart any other running instances to apply the new budget.
3. Alternatively, choose **Balance** mode and enter only the **Current balance
   (USD)**. The badge shows what is left, counting down to zero. Zero shows a warning; it never blocks requests.
4. Whenever your budget or billing period changes, enter the new amounts yourself
   (`0` if nothing has been spent). There is no automatic calendar reset. Leave
   **Already spent** blank to keep counting from the existing total, or leave
   **Warn at** blank to omit the threshold warning. **Track API spend** turns
   off monitoring without deleting the ledger. `/spend-sync` is an
   alias for the same form.

Use `/usage` to see the dashboard baseline and local estimate. The modern
composer shows the estimate when there is space. Spending outside this meter
only appears after reconciliation; sync again after turning tracking back on.

Spend tracking uses `ledger.json`. No data is imported from SQLite. For a useful estimate, enter a fresh total or balance from your provider dashboard.

### Alternative: CLI and JSON

1. Run `gektor spend init` from a terminal with GEKTOR on `PATH`. On Windows,
   use `.\gektor.exe` if you are in the extracted application folder. The
   command creates `~/.gektor/spend/accounts.json` with an `openai-personal`
   account for `https://api.openai.com/v1`. It never replaces an existing file.
2. Optionally add `"limit_usd": "20.00"` to warn once the estimate reaches $20.
   Omit it for an estimate without a threshold. Set `"disabled": true` to turn
   off tracking.
3. Reconcile the total for **the same account and budget** in the
   dashboard. Enter a current total to start counting from now. For an older
   provider total, optionally pass its inclusive RFC3339 timestamp after the
   amount, e.g. `2026-12-04T18:00:00Z`.
4. Start GEKTOR (restart existing Agent windows after editing `accounts.json`).

An account matches one exact API root. All matching Agent sessions and
`model_generate` workflow calls on this installation share its local JSON ledger
at `~/.gektor/spend/ledger.json`, regardless of workspace. Do not combine keys
from different billing organizations on the same root: the meter cannot tell
which bill a key belongs to. Other applications, HTTP workflow nodes and
independent installations are not covered. Existing `ledger.sqlite` files are
not imported; enter a fresh total after upgrading.

GEKTOR ships a [versioned tariff catalog](../../internal/spend/catalog.json)
for the direct OpenAI API. Each entry has an exact model ID and an official
source. The catalog currently covers `gpt-6.2-sol`; maintainers review prices
against the source and ship changes with releases. There is no live price fetch.

An entry in the account's `rates` map in `~/.gektor/spend/accounts.json`
overrides the bundled tariff for that account and model. Use the same map to
price other models, OpenRouter or gateways: GEKTOR never assumes that a gateway
charges OpenAI's direct price. Rates are in USD per million text tokens. For example:

```json
{
  "accounts": {
    "my-gateway": {
      "endpoint": "https://gateway.example/v1",
      "rates": {
        "my-model": {"input": 2, "cached": 0.1, "write_30m": 2.5, "write_12h": 5, "output": 10}
      }
    }
  }
}
```

Specify `input` and `output` explicitly. Omitted cache prices use the input
rate. For a tariff with a long-context surcharge, set `long_input_above`,
`long_input_multiplier` and `long_output_multiplier`; multipliers apply to
the whole request above that input threshold. New tariffs do not change logged
charges. This estimates text token charges, not a provider invoice. Missing
cache detail uses the highest applicable rate for the affected tokens; missing
usage or an unsupported tariff is shown as unpriced rather than free.

Spend tracking is advisory: a zero balance, a reached warning threshold,
missing or estimated usage, and ledger errors never block model requests. A
`+?` means the estimate is incomplete; refresh it with the provider dashboard
amount in `/spend`. If you need an enforced spending limit, use your provider's
billing controls where available.

A provider 429 is separate from the local meter. GEKTOR preserves partial
output and can continue after a short cooldown. For longer cooldowns or
exhausted automatic retries, use `/retry`; it waits out any remaining cooldown
without requiring a spend sync.

Missing cache details can still be priced
at a conservative rate when token totals are measured. If a WebSocket request
may have reached the provider but its outcome is unknown, the meter records
the earlier attempt as unpriced when a replacement is sent. If a crash
leaves a pending entry, stop all runs on that account, check the provider total,
and repeat `spend sync` with `--recover-pending` and a cutoff covering the
interrupted request. Do not use that flag while a covered request is running.

## ChatGPT account

The `chatgpt` backend uses browser sign-in and eligible ChatGPT plan usage;
it does not require an API key. Connect before starting a task:

```powershell
.\gektor.exe auth login
.\gektor.exe auth models
$model = 'your-model-id'
.\gektor.exe auth test $model
.\gektor.exe -tui -backend-kind chatgpt -model $model -context-limit 32768
```

Use a model ID from `auth models`. A successful `auth test` confirms that the
account can run that model. GEKTOR fixes the endpoint to
`https://api.openai.com/v1`. Run `auth status` to check the connection or
`auth logout` to revoke it.
`auth login --new` adds an account, `auth accounts` lists registrations and
`auth select <id>` selects one for subsequent requests. Switch accounts between
runs. Credentials are independent of workspace profiles and session history.

GEKTOR executes tools using its normal permissions. The account model catalog
determines which models accept images. See [account storage and binding](../reference/configuration.md#connection-ownership)
and [Responses replay](../../ARCHITECTURE.md#execution-and-limits).

Sampling and `max_output_tokens` are unsupported on this OAuth route.
Use `-reasoning-effort high` to select an effort level, or leave it unset for
the model default. Settings > Response settings lists levels from the selected
account's model catalog. Unsupported levels fail before inference.
Use `-reasoning-summary` to show the provider's thinking summary when available.
Press `Ctrl+G` to cycle through collapsed, expanded and hidden views.
Both controls are saved in profiles and currently apply only to ChatGPT.

Temperature and response-limit controls are hidden in Settings; `-max-tokens`
remains a local planning budget, not a server-enforced generation limit.
The configured context limit is also a local budget, not a measured model window;
the default without a profile is 32768. Plan-usage limits stop the run and refer
to ChatGPT Settings > Usage.

See [OpenAI sign-in](https://developers.openai.com/siwc/token-sharing-open-source/sign-in)
and [route limitations](https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations).
