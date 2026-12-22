# Antigravity Account Switcher

[English](README.md) | [Português (Brasil)](README.pt-BR.md)

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Go Version](https://img.shields.io/badge/Go-1.24%2B-00ADD8?logo=go)](https://go.dev/)
[![CI Status](https://github.com/Muriel-Gasparini/antigravity-account-switcher/actions/workflows/ci.yml/badge.svg)](https://github.com/Muriel-Gasparini/antigravity-account-switcher/actions)
[![CodeRabbit Pull Request Reviews](https://img.shields.io/coderabbit/prs/github/Muriel-Gasparini/antigravity-account-switcher?utm_source=oss&utm_medium=github&utm_campaign=Muriel-Gasparini%2Fantigravity-account-switcher&labelColor=171717&color=FF570A&link=https%3A%2F%2Fcoderabbit.ai&label=CodeRabbit+Reviews)](https://coderabbit.ai)

Automatic Multi-Account Pool Management, Real-Time Quota Tracking, and Seamless HTTP 429 Failover for **Google Antigravity IDE**, **Antigravity 2.0**, and CLI (`agy`).

---

## What is Antigravity and why is this needed?

Google Antigravity provides multiple development surfaces connecting to Google Cloud Code PA:
- **Antigravity IDE**: Standalone AI-first code editor (built on a VS Code / VSCodium fork, binary `antigravity-ide`).
- **Antigravity 2.0**: Standalone desktop agent application (built on Electron, binary `antigravity`).
- **Antigravity CLI**: Command-line terminal interface (`agy`).

When working intensely across any of these surfaces, developers frequently hit rate limits (`HTTP 429 RESOURCE_EXHAUSTED` or rolling 5-hour limits) across Claude, GPT, and Gemini model tiers.

**Antigravity Account Switcher** runs as a transparent, high-performance local supervisor that intercepts requests to Google Cloud Code PA. When your active account exhausts its quota, the switcher **seamlessly rotates to the next available account in your pool and replays the in-flight request in memory** — without interrupting your agent's thinking, breaking generation streams, or causing errors in the editor.

---

## Installing Google Antigravity on Linux

> [!IMPORTANT]
> **Google Antigravity binaries are NOT distributed via package managers (`apt`, `snap`, `dnf`, `pacman`, or `flatpak`).**  
> Google provides them directly as standalone `.tar.gz` archives containing bundled binaries and runtime libraries.

On Linux, software distributed this way should be placed in either the **XDG User Directory** (recommended, no root required) or the **System `/opt` Directory** (requires root).

### Option 1: User Installation (Recommended — No `sudo` required)

This follows the **Linux XDG Base Directory Specification** (`~/.local/share/` and `~/.local/bin/`). It does not require administrator privileges and will not affect other users or system files:

```bash
# 1. Create application directory
mkdir -p ~/.local/share/antigravity

# 2. Extract downloaded Google archive
tar -xzf ~/Downloads/Antigravity-linux-x64.tar.gz -C ~/.local/share/antigravity --strip-components=1

# 3. Ensure binary has execution permissions
chmod +x ~/.local/share/antigravity/antigravity

# 4. Create symlink in ~/.local/bin (in your PATH on modern Linux distros)
mkdir -p ~/.local/bin
ln -sf ~/.local/share/antigravity/antigravity ~/.local/bin/antigravity
```

### Option 2: System-Wide Installation (Requires `sudo` / FHS Standard)

This follows the **Filesystem Hierarchy Standard (FHS)** for add-on third-party software in `/opt`:

```bash
# 1. Create system directory
sudo mkdir -p /opt/antigravity

# 2. Extract archive
sudo tar -xzf ~/Downloads/Antigravity-linux-x64.tar.gz -C /opt/antigravity --strip-components=1

# 3. Create global symlink
sudo ln -sf /opt/antigravity/antigravity /usr/local/bin/antigravity
```

---

## How the Switcher Connects to Antigravity

### Automatic Detection (Zero Configuration)
If you followed either of the standard installation methods above, **you do not need to configure any paths**.  
When you run `antigravity-account-switcher launch`, the switcher automatically discovers your binary, prioritizing GUI IDE and desktop applications before CLI:
1. `~/.local/bin/antigravity-ide` or `~/.local/bin/antigravity`
2. `~/.local/share/antigravity-ide/...` or `~/.local/share/antigravity/...`
3. `/usr/local/bin/antigravity-ide` or `/usr/local/bin/antigravity`
4. `/opt/antigravity-ide/...` or `/opt/antigravity/...`
5. `~/tools/Antigravity-IDE/...` or `~/tools/Antigravity/...`
6. `~/.local/bin/agy` *(CLI fallback)*
7. Any `antigravity-ide`, `antigravity`, or `agy` command available in system `$PATH`

### Custom Path Configuration
If you unpacked Antigravity into a custom folder or want to explicitly select between Antigravity IDE and Antigravity 2.0:

**Method 1: Permanent setting via CLI (Recommended)**
```bash
# For Antigravity IDE:
antigravity-account-switcher config set antigravity_bin /usr/local/bin/antigravity-ide

# For Antigravity 2.0:
antigravity-account-switcher config set antigravity_bin /usr/local/bin/antigravity
```

**Method 2: Environment Variable**
```bash
export ANTIGRAVITY_BIN="/usr/local/bin/antigravity-ide"
```

**Method 3: Per-launch flag**
```bash
antigravity-account-switcher launch --bin /usr/local/bin/antigravity-ide
```

---

## Quick Start (3 Steps)

### 1. Build and Install the Switcher
```bash
git clone https://github.com/Muriel-Gasparini/antigravity-account-switcher.git
cd antigravity-account-switcher
make install
```
*Compiles a single static binary with CGO_ENABLED=0 and installs it to `~/.local/bin/antigravity-account-switcher`.*

### 2. Onboard Your Accounts
Authenticate one or more Google accounts:
```bash
antigravity-account-switcher add-account
```
*(If you already have Antigravity 2.0 installed and logged in, the switcher automatically detects and imports your active login on first launch!)*

### 3. Launch Antigravity 2.0
```bash
antigravity-account-switcher launch
```
The switcher starts the background proxy, launches Antigravity 2.0 with scoped proxy variables, and monitors health. When you close Antigravity 2.0, the switcher shuts down automatically.

---

## Desktop Integration (GNOME / KDE / XFCE)

To launch Antigravity 2.0 directly from your application launcher or dock with multi-account supervision:

```bash
antigravity-account-switcher install-desktop
```
This automatically:
- Resolves your Antigravity 2.0 executable.
- Extracts and installs the official application icon to `~/.local/share/icons/antigravity.png`.
- Creates `~/.local/share/applications/antigravity.desktop` pointing to `antigravity-account-switcher launch %F`.

To remove the desktop integration:
```bash
antigravity-account-switcher uninstall-desktop
```

---

## Using with Antigravity CLI (`agy`)

Route terminal sessions through the switcher pool using either mode:

### 1. Ephemeral Supervision (`wrap`)
Spins up proxy and web UI, runs `agy`, and exits together (`PR_SET_PDEATHSIG`):
```bash
antigravity-account-switcher wrap --port 1831 -- agy
```

### 2. Persistent Daemon (`serve`) + Auto-Starting Wrapper (`agy2`)
Keeps `http://127.0.0.1:1831/` persistent for web dashboard and settings across sessions:

```bash
# Set default port and start background daemon
antigravity-account-switcher config set port 1831
antigravity-account-switcher serve --port 1831

# Stop the background daemon anytime
antigravity-account-switcher stop
# Or specify port explicitly if running on a custom port
antigravity-account-switcher stop --port 1831

# Safely restart running serve daemon(s) preserving active port(s)
./scripts/restart.sh        # or: make restart
# Reinstall binary and restart running serve daemon(s)
./scripts/reinstall.sh --restart  # or: make reinstall-restart
```

Create `~/.local/bin/agy2` (auto-launches `serve` if stopped and scopes `CLOUD_CODE_URL` only):
```bash
#!/usr/bin/env bash
curl -s -m 1 -f http://127.0.0.1:1831/api/status >/dev/null 2>&1 || {
  antigravity-account-switcher serve --port 1831 >/tmp/antigravity-switcher.log 2>&1 &
  sleep 0.3
}
unset HTTP_PROXY HTTPS_PROXY http_proxy https_proxy NO_PROXY no_proxy
export CLOUD_CODE_URL="http://127.0.0.1:1831"
exec agy "$@"
```
*(Make executable: `chmod +x ~/.local/bin/agy2`)*

> [!NOTE]
> `CLOUD_CODE_URL` alone routes Cloud Code calls through the switcher for failover and token telemetry. Omitting `HTTP_PROXY`/`HTTPS_PROXY` is intentional: the switcher's `CONNECT` handler is a raw TCP pass-through with no TLS interception, so setting global proxy vars only breaks child tools (`curl`, `git`, `gh`, MCP servers) if `serve` restarts. (`NO_PROXY` and `CONNECT` tunneling remain relevant only when using `launch`/`wrap`.)
> `agy2` and `codium2` can run concurrently and share the same `serve` daemon on `http://127.0.0.1:1831`. Use `./scripts/restart.sh` (or `make restart`) and `./scripts/reinstall.sh --restart` (or `make reinstall-restart`) to restart the daemon in-place without restarting VSCodium or `agy`.

---

## Using with VSCodium / VS Code Extension (`codium2`)

If you use the official [Antigravity Extension for VS Code / VSCodium](https://antigravity.google/docs/ide/extensions/vscode/):

### 1. Isolate Integrated Terminals (Direct `agy` & Internet)
Ensure plain `agy` and terminal commands inside the editor stay direct (without inheriting `CLOUD_CODE_URL` — or proxy vars if you also use `launch`/`wrap`) by adding to `~/.config/VSCodium/User/settings.json` (or Code's `settings.json`):

```json
  "terminal.integrated.env.linux": {
    "HTTP_PROXY": null,
    "HTTPS_PROXY": null,
    "http_proxy": null,
    "https_proxy": null,
    "ALL_PROXY": null,
    "all_proxy": null,
    "CLOUD_CODE_URL": null
  }
```

### 2. Auto-Starting Wrapper (`codium2`)
Create `~/.local/bin/codium2` (launches `serve` if stopped and scopes `CLOUD_CODE_URL` for the extension backend without setting `HTTP(S)_PROXY`):

```bash
#!/usr/bin/env bash
curl -s -m 1 -f http://127.0.0.1:1831/api/status >/dev/null 2>&1 || {
  antigravity-account-switcher serve --port 1831 >/tmp/antigravity-switcher.log 2>&1 &
  sleep 0.3
}
unset HTTP_PROXY HTTPS_PROXY http_proxy https_proxy NO_PROXY no_proxy
export CLOUD_CODE_URL="http://127.0.0.1:1831"
exec codium "$@"
```
*(Make executable: `chmod +x ~/.local/bin/codium2`)*

### 3. Desktop Application Entry (`com.visualstudio.CodeOSS.desktop`)
Create `~/.local/share/applications/com.visualstudio.CodeOSS.desktop` so GNOME Dash and Wayland window trackers associate the running VSCodium process directly with **Codium 2** and its green icon:

```ini
[Desktop Entry]
Name=Codium 2
Comment=VSCodium with Antigravity Account Switcher Proxy
GenericName=Text Editor
Exec=/home/<user>/.local/bin/codium2 %F
Icon=/home/<user>/.local/share/icons/codium2.png
Type=Application
StartupNotify=true
StartupWMClass=VSCodium
Categories=TextEditor;Development;IDE;
MimeType=text/plain;inode/directory;application/x-codium-workspace;
Actions=new-empty-window;
Keywords=vscodium;codium;codium2;antigravity;vscode;

[Desktop Action new-empty-window]
Name=New Empty Window
Exec=/home/<user>/.local/bin/codium2 --new-window %F
Icon=/home/<user>/.local/share/icons/codium2.png
```
Run `update-desktop-database ~/.local/share/applications/` to register.

---

## Headless / Remote Control (`systemd`) & Shared Host

To run `antigravity-account-switcher` persistently at boot alongside `agy remote-control`:

### 1. Managed `systemd` User Service (`antigravity-switcher.service`)
Create `~/.config/systemd/user/antigravity-switcher.service` (enable `loginctl enable-linger "$USER"` so it starts on boot without login):

```ini
[Unit]
Description=Antigravity Account Switcher proxy daemon
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
Type=simple
ExecStart=%h/.local/bin/antigravity-account-switcher serve --bind 127.0.0.1 --port 1831
ExecStartPost=/bin/sh -c 'for _ in $(seq 1 30); do curl -sf -m 1 http://127.0.0.1:1831/api/status >/dev/null && exit 0; sleep 0.2; done; exit 1'
Restart=on-failure
RestartSec=5s
TimeoutStopSec=15s

[Install]
WantedBy=default.target
```

Then enable it:
```bash
systemctl --user daemon-reload
systemctl --user enable --now antigravity-switcher.service
```

### 2. Wire `agy remote-control` via Drop-In
On desktop Linux, `agy remote-control start` requires a file-based token (GNOME Keyring is not used by the boot daemon). Run `agy login` once if prompted, then register the daemon and attach a drop-in that survives future `agy remote-control start` re-registrations:

```bash
agy remote-control start --name <instance-name>
mkdir -p ~/.config/systemd/user/antigravity-cli-daemon.service.d
cat <<'EOF' > ~/.config/systemd/user/antigravity-cli-daemon.service.d/switcher.conf
[Unit]
Wants=antigravity-switcher.service
After=antigravity-switcher.service

[Service]
Environment="CLOUD_CODE_URL=http://127.0.0.1:1831"
EOF
systemctl --user daemon-reload
systemctl --user restart antigravity-cli-daemon.service
```

> [!TIP]
> On headless servers, enroll accounts with `antigravity-account-switcher add-account --no-browser`.

### 3. Sharing One Always-On Host via Restricted SSH Tunnel
Keep the switcher bound strictly to `127.0.0.1:1831` — **do not** expose it directly on a LAN IP: the dashboard/API has no authentication, and `isAllowedMutationOrigin` rejects mutation requests unless `Origin` is `127.0.0.1`, `localhost`, or `::1` (`403`).

To share one always-on switcher across multiple machines with a single quota poller and shared 429 cooldown state:
1. On the **server**, authorize a dedicated ED25519 key in `authorized_keys` restricted to port-forwarding only:
   ```text
   restrict,port-forwarding,permitopen="127.0.0.1:1831",command="/bin/false" ssh-ed25519 <PUBKEY> switcher-tunnel@<client>
   ```
2. On the **client**, run a `systemd` user tunnel unit (`antigravity-switcher-tunnel.service`) pointing `127.0.0.1:1831` to the server:
   ```ini
   ExecStart=/usr/bin/ssh -N -T -i %h/.ssh/id_ed25519_tunnel -o IdentitiesOnly=yes -o BatchMode=yes -o ExitOnForwardFailure=yes -o ServerAliveInterval=15 -o ServerAliveCountMax=3 -L 127.0.0.1:1831:127.0.0.1:1831 <user>@<server-ip>
   Restart=always
   RestartSec=5s
   ```
3. Point client wrappers (`agy2`, `codium2`) and `antigravity-cli-daemon.service.d/switcher.conf` at `antigravity-switcher-tunnel.service` (`Wants=`/`After=`) and `CLOUD_CODE_URL=http://127.0.0.1:1831`, without auto-spawning a local `serve` daemon (which would create split-brain state).

---

## Commands Reference

The CLI provides commands for launch supervision, manual switching, and configuration:

| Command | Description |
| :--- | :--- |
| `launch` | **(Recommended)** Launches Antigravity 2.0 under proxy supervision. |
| `serve` | Runs the proxy, background quota monitor, and web dashboard as a daemon. |
| `stop` | Gracefully terminates a running background switcher daemon. |
| `wrap -- <cmd>` | Executes any arbitrary command with scoped switcher proxy variables. |
| `add-account` | Initiates RFC 8252 loopback OAuth2 flow to register a Google account. |
| `list-accounts` | Displays all registered accounts, active status, and quota percentages. |
| `refresh-quotas` | Forces an immediate live quota sync from Google for all registered accounts. |
| `status` | Shows the currently active account, token totals, and switcher health. |
| `config` | Inspects or updates persistent settings (`get`, `set`, `list`). |
| `install-desktop` | Installs GNOME / XDG `.desktop` launcher shortcut and application icon. |
| `uninstall-desktop`| Removes GNOME / XDG `.desktop` launcher shortcut. |
| `version` | Displays binary version, commit hash, and build timestamp. |

### Useful Command Flags

- **Open Web Dashboard on Launch:**
  ```bash
  antigravity-account-switcher launch --open
  ```
- **Headless / Remote SSH Account Addition:**
  ```bash
  antigravity-account-switcher add-account --no-browser
  ```
- **Specify Custom Port:**
  ```bash
  antigravity-account-switcher launch --port 1831
  ```
- **Custom Request Buffer Limit (MB):**
  ```bash
  antigravity-account-switcher launch --max-body-mb 150
  ```
  *(Pre-allocates buffers for fast in-memory replay; also supported on `serve` and `wrap`)*
- **Multi-Tier Model Fallback on Launch:**
  ```bash
  antigravity-account-switcher launch --fallback-secondary --model-primary gemini-2.5-pro --model-secondary claude-3-7-sonnet
  ```
- **Web Dashboard Privacy Mode:**
  Click the **Privacy** button in the dashboard header or press <kbd>P</kbd> to blur and redact all Google account email addresses across cards, active routing, and live proxy event logs for safe screenshots and screen-sharing.

---

## Multi-Tier Model Fallback & Self-Healing

The switcher includes an intelligent multi-tier contingency system to keep you coding uninterrupted:

### 1. Intra-Account Model Fallback
When your active account runs out of quota on a heavy model tier (e.g. `gemini-2.5-pro` or `claude-3-7-sonnet`), the switcher can automatically fall back to a lighter secondary model (such as `gemini-2.5-flash` or `claude-3-5-sonnet`) on the **same account** before rotating to the next account in the pool.
- Supports both **cross-family** fallback (`claude-3-7-sonnet` -> `gemini-2.5-flash`) and **same-family** fallback (`gemini-2.5-pro` -> `gemini-2.5-flash`, which possess separate quota buckets in Google Cloud Code PA).
- Includes **predictive bypass**: if quota telemetry indicates 0% remaining on the primary model, requests are proactively routed to the secondary tier without incurring an expensive HTTP 429 round-trip.
- When background polling detects that primary quota has reset, traffic automatically reverts to your preferred primary model.

### 2. Dashboard Web UI Configuration
You can configure model fallback directly from the browser dashboard (`http://127.0.0.1:8080` or `launch --open`):
- **Unified Model Fallback**: Click **↪** on any model row to open the anchored fallback popover. Configure Primary and Secondary models with configurable failover order: **Pool-first** (rotate all available pool accounts on the primary model before degrading quality) or **Same-account first** (degrade model tier on active account before rotating). Models are transparently grouped by account availability (`This Account` vs `Other Accounts in Pool`).
- **Model Discovery**: Click the refresh button in the header to query active `language_server` / Cloud Code PA endpoints and populate model catalogs. Internal endpoints (`tab_*`, `chat_*`) are automatically filtered from the UI.
- **Per-Account Model Support**: Each account card cleanly displays the models discovered and supported by that account's tier with reasoning effort pills and individual **↪** fallback policy triggers.
- **Per-Category Pins & Bucket-Level Routing**: Pin accounts separately for Claude/GPT or Gemini (`POST /api/accounts/{id}/select` with `{"category": "..."}`). Each model group features direct bucket-level borders and inline controls showing active routing state: `🔄 Pool` (auto-failover) vs `🔒 Solo` (locks category to account, returning 429 on exhaustion to protect other accounts). Accounts can also opt out of entire model categories (`🚫 Off / Excluded`) with a single click (`PUT /api/accounts/{id}/categories`).
- **Consolidated Model Rows**: Repetitive reasoning effort variants (`High`, `Med`, `Low`, `Think`) are combined into single clean base-model rows with compact capability pills.
- **Exclusive Model Routing Badges**: Models provided uniquely by a single account in the pool display an inline `[Pool Route ⚡]` badge with context-aware tooltips. Selecting an exclusive model in the IDE routes directly to its provider account even while that account or category is in `STANDBY`.
- **Instant Hot-Reload**: Persisting fallback settings updates `config.json` and immediately applies changes to the running proxy engine without restarting Antigravity 2.0 or the daemon.

### 3. Automatic 400 Thought Signature Recovery
When switching between model providers (e.g. Claude <-> Gemini) or continuing multi-turn agent sessions, Google Cloud Code PA validates cryptographic HMAC thought signatures (`thought_signature` or Claude `thinking` blocks). Incompatible or stale thought blocks trigger `HTTP 400 ("Corrupted thought signature" or "Invalid signature in thinking block")`.

**The switcher automatically recovers from this condition in-flight:**
- The proxy intercepts the HTTP 400 response before it reaches the client.
- It applies payload sanitization via structural visitors (`skip_thought_signature_validator` injection or HMAC thought block pruning) while preserving complete user chat history.
- The request is instantly replayed in memory to Google Cloud Code PA, ensuring agent thinking continues seamlessly without crashing the editor or losing conversation context.

### 4. Union Model List Across the Pool
`language_server` asks the proxy for its model picker contents (`POST /v1internal:fetchAvailableModels`). Since that request names no model, a naive proxy would answer with the active account's entitlements only, hiding models that another pooled account can serve.

**The switcher answers it with the union of the whole pool:**
- The request is fanned out concurrently to every enabled account (bounded concurrency, 5s per-account timeout), each with its own bearer token.
- Responses are merged into a single catalog: union of the `models` map, merged `agentModelSorts` ordering, and the active account's `defaultAgentModelId`. Unknown upstream fields are preserved verbatim.
- **Antigravity IDE Parity**: Additional pooled models are merged directly into `groups[0].modelIds`, ensuring full visibility in the IDE's model picker which strictly renders the primary group.
- **Category-Less Quota Summary Routing**: Unmodeled quota requests (`POST /v1internal:retrieveUserQuotaSummary`) route to the primary assistant account (`claude_gpt`), keeping the IDE flyout accurately reflecting active quota limits.
- The merged catalog is cached for 60 seconds and invalidated as soon as the pool composition changes.
- Each merge also refreshes `account_model_rules`, so per-model eligibility routing immediately knows which account can serve which model.

Exhausted accounts still contribute their entitlements: running out of quota is transient, so the model stays visible in the picker and is routed to an account that still has quota when selected.

### 5. REST API Reference

The embedded web server exposes local JSON and SSE endpoints (`http://127.0.0.1:8080`):

| Endpoint | Method | Description |
| :--- | :--- | :--- |
| `/api/accounts` | `GET` | Lists all registered accounts, quota buckets, and active routing pointers. |
| `/api/accounts/{id}/select` | `POST` | Pins an account globally or for a specific category (`claude_gpt`, `gemini`). |
| `/api/accounts/{id}/categories` | `PUT` | Updates category opt-out exclusions (`disabled_categories`). |
| `/api/accounts/{id}/models` | `PUT` | Toggles model enablement rules per account. |
| `/api/accounts/{id}/models/select` | `POST` | Pins or unpins per-model priority routing (`model_ids`, `active`) on an account. |
| `/api/quota/refresh` | `POST` | Triggers immediate live quota polling pass across all accounts (10s deadline). |
| `/api/metrics` | `GET` | Token telemetry & daily aggregates; supports localized queries via `?tz=Europe/Rome` or `?tz_offset=-120`. |
| `/api/conversations` | `GET` | Per-conversation aggregated token usage, latest model, and reasoning mode (`?limit=50`). |
| `/api/events` | `GET` | Server-Sent Events (SSE) realtime feed of proxy routing, failover, reasoning mode badges, and click-to-filter conversation chips (opening prompt snippets redacted in Privacy Mode). |

---

## Configuration Reference

Settings are stored in JSON format at `~/.config/antigravity-account-switcher/config.json`.

```bash
# View all current settings
antigravity-account-switcher config list

# Set path to Antigravity 2.0 executable
antigravity-account-switcher config set antigravity_bin ~/.local/share/antigravity/antigravity

# Set default web dashboard port
antigravity-account-switcher config set port 1831

# Adjust background quota check interval
antigravity-account-switcher config set quota_interval 60s

# Configure preferred primary and secondary contingency models
antigravity-account-switcher config set model_primary gemini-2.5-pro
antigravity-account-switcher config set model_secondary claude-3-7-sonnet

# Enable intra-account model fallback before rotating accounts
antigravity-account-switcher config set fallback_secondary_enabled true
```

### Environment Variables

| Variable | Description |
| :--- | :--- |
| `ANTIGRAVITY_BIN` | Explicit path to the Antigravity 2.0 executable. |
| `ANTIGRAVITY_PORT` | Overrides the switcher listening port. |
| `ANTIGRAVITY_DB_PATH` | Path to the SQLite database file (default: `~/.config/.../accounts.db`). |
| `ANTIGRAVITY_CLIENT_ID` | Optional custom Google Cloud Console OAuth Client ID override. |
| `ANTIGRAVITY_CLIENT_SECRET` | Optional custom Google Cloud Console OAuth Client Secret override. |
| `ANTIGRAVITY_MODEL_PRIMARY` | Overrides default primary model tier. |
| `ANTIGRAVITY_MODEL_SECONDARY` | Overrides default secondary fallback model tier. |
| `ANTIGRAVITY_FALLBACK_SECONDARY_ENABLED` | Enables/disables intra-account secondary fallback (`true`/`false`). |
| `ANTIGRAVITY_FALLBACK_STRATEGY` | Failover strategy: `pool_first` (default) or `account_first`. |
| `ANTIGRAVITY_MAX_BODY_MB` | Maximum request body buffer size in MB (default: `100`). |

---

## Architecture

```text
               +-----------------------------------+
               |          Antigravity 2.0          |
               |     (Child Process via Supervisor)|
               +-----------------+-----------------+
                                 | CLOUD_CODE_URL (failover; CONNECT pass-through on launch/wrap)
                                 v
+------------------------------------------------------------------+
|              ANTIGRAVITY ACCOUNT SWITCHER (Single Binary)        |
|                                                                  |
|   +--------------------+     +-------------------------------+   |
|   |   Web Dashboard    |     |      In-Process Reverse Proxy |   |
|   |  (HTML5/Tailwind)  |     | * Dynamic Bearer Token        |   |
|   |  http://127.0.0.1  |     | * 100MB Replay Buffer         |   |
|   +---------+----------+     | * RFC 7231 CONNECT Tunnel     |   |
|             |                +---------------+---------------+   |
|             v                                |                   |
|   +--------------------+         HTTP 429    | SSE Tokens        |
|   | SQLite WAL Store   |<--------------------+                   |
|   | * accounts.db      |                     v                   |
|   | * token telemetry  |     +-------------------------------+   |
|   +---------+----------+     | Quota Poller Daemon           |   |
|             ^                | * Auto-restore past reset     |   |
|             +----------------+ * Official Google PA User-Agent|   |
+----------------------------------------------+-------------------+
                                               |
                                               v
                              +--------------------------------+
                              | Google Cloud Code Infrastructure|
                              +--------------------------------+
```

---

## Troubleshooting & FAQ

#### 1. "Could not automatically locate Antigravity binary"
If your Antigravity 2.0 installation is in a custom location, specify the path to the executable:
```bash
antigravity-account-switcher config set antigravity_bin /path/to/antigravity
```

#### 2. Does this interfere with native voice dictation (Speech-to-Text)?
No. `CLOUD_CODE_URL`-only wrappers do not intercept `speech.googleapis.com` at all, and `launch`/`wrap` automatically set `NO_PROXY=speech.googleapis.com` with raw RFC 7231 TCP tunneling on `CONNECT` requests so audio streaming functions with zero interference.

#### 3. Where are my tokens and credentials stored?
Tokens are stored strictly on your local filesystem in SQLite (`~/.config/antigravity-account-switcher/accounts.db`). No credentials or telemetry ever leave your machine.

#### 4. How do I completely uninstall and remove all data?
```bash
# 1. Remove desktop entry
antigravity-account-switcher uninstall-desktop

# 2. Remove binary
make uninstall

# 3. Purge configuration and database
rm -rf ~/.config/antigravity-account-switcher
```

#### 5. Does the in-app auto-updater ("Check for Updates") work?
Yes! On Linux, Antigravity 2.0 uses Electron's `AppImageUpdater`. When Antigravity is run from an extracted `.tar.gz` without an AppImage runtime, `Help -> Check for Updates` normally fails with `ERR_UPDATER_OLD_FILE_NOT_FOUND` because the `APPIMAGE` environment variable is missing.

**Antigravity Account Switcher fixes this automatically.** When launched via `antigravity-account-switcher launch` (or from the `.desktop` launcher created by `install-desktop`), the supervisor automatically injects the exact `APPIMAGE` binary path into the Antigravity 2.0 process, allowing automatic background and manual in-app updates to work seamlessly out-of-the-box.

#### 6. "Verification Required" error in Antigravity / `agy`
Google Cloud Code PA occasionally returns HTTP `403 PERMISSION_DENIED` (`VALIDATION_REQUIRED`) with a one-time `validation_url` checkpoint for a specific pooled account. When using per-model priority pins or category routing, the account requiring verification may differ from the account signed into `agy`.

**How the switcher handles it:**
- Automatically parses `VALIDATION_REQUIRED` payloads (HTTP 403 objects, streaming array errors, and SSE error chunks) without altering the upstream response.
- Logs a **`VERIFY REQUIRED`** event in the **Live Proxy Event Stream** showing the exact account email, model, and clickable verification link (with full error metadata in the expandable drawer).
- Displays a top **Verification Required** alert banner in the Web Dashboard with **`Verify Account ↗`** and **`Copy URL`** buttons.
- Open the link (or paste it via **`Copy URL`**) in a browser profile signed into that specific Google account to complete verification. Once verified and a request succeeds for that account, the alert clears automatically.

---

## Plan Value & Competitor Benchmarking

The web dashboard includes a **Plan Value & Competitor Comparison** panel to benchmark your Google AI Pro / AI Ultra seats against Anthropic (Claude Pro / Max) and OpenAI (ChatGPT Plus / Codex) on a standardized API-equivalent USD scale:

- **API-Equivalent Valuation**: Real-time SSE and unary `usageMetadata` tokens (uncached input, cache read, cache write, tool-use prompts, output, and non-overlapping thoughts) are mapped against official per-1M token pricing (`GET/PUT/DELETE /api/analytics/pricing`), including Gemini 4's 95% implicit cached-input discount with flat 1M-context pricing and Gemini 2.5/3 Pro's 90% discount with `>200k` context tier pricing.
- **Quota-Burn Calibration**: Append-only `quota_snapshots` capture monotonic `remaining_fraction` drops within unified `(account, category, window)` streams (using pre-window anchors and real upstream polls on 429) to estimate delta-weighted implied 100% 5-hour and weekly API caps per category (`claude_gpt` vs `gemini`) and value-per-dollar multipliers (`×`).
- **Cohort & Benchmark Comparison**: Compare per-account cap variance across multi-account pools and compare measured AGY rows against editable competitor baselines (`GET/PUT/DELETE /api/analytics/benchmarks`), per-account plan tiers (`PUT /api/accounts/{id}/plan`), and one-click CSV/JSON export (`GET /api/analytics/export`).


---

## Security

Please see [SECURITY.md](SECURITY.md) for vulnerability disclosure procedures and details regarding RFC 8252 §8.5 OAuth 2.0 public client credentials.

---

## Contributing

Contributions are welcome! Please read [CONTRIBUTING.md](CONTRIBUTING.md) for development setup, testing with the Go data race detector, and PR guidelines.

---

## License

MIT License © 2026 Muriel Gasparini. See [LICENSE](LICENSE) for details.
