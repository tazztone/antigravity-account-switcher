# AGENTS.md - Antigravity Account Switcher Agent Guide

## Project Mission & Overview
**Antigravity Account Switcher** is an in-process transparent proxy supervisor, multi-account pool manager, and live quota tracker designed for **Google Antigravity 2.0** and its command-line interface (`agy`).

When developers work intensively with Antigravity 2.0, requests to Google Cloud Code PA (`daily-cloudcode-pa.googleapis.com`) frequently encounter rate limits (`HTTP 429 RESOURCE_EXHAUSTED` or rolling 5-hour/weekly model limits) across Claude, GPT, and Gemini model tiers.

The switcher runs as a high-performance local supervisor that:
1. Intercepts outgoing requests to Google Cloud Code PA.
2. Buffers request bodies up to 100MB in memory.
3. Automatically rotates to the next available account in the pool upon receiving an HTTP 429 or quota-exhausted response.
4. Seamlessly replays the in-flight request in memory without interrupting agent thinking or breaking SSE token streaming.
5. Monitors account quota reset windows to automatically re-enable accounts once restored.

---

## Antigravity Surfaces & Runtime Insights (Reverse Engineering)

Understanding the internal design of Google Antigravity surfaces is crucial when diagnosing bugs or extending functionality:

- **Surfaces**:
  - **Antigravity IDE**: Standalone AI-first code editor built on a VS Code / VSCodium fork (binary `antigravity-ide`).
  - **Antigravity 2.0**: Standalone desktop agent application (binary `antigravity`), built with Electron and bundled with a native background backend process named **`language_server` (compiled Go binary)**.
  - **Antigravity CLI**: Command-line interface (`agy`).
- **Local Language Server Discovery**:
  - The Electron frontend spawns `language_server` with the flag `--csrf_token <token>`.
  - The frontend communicates with `language_server` over localhost TCP sockets using HTTP/gRPC-Web endpoints (e.g. `/exa.language_server_pb.LanguageServerService/RetrieveUserQuotaSummary`).
  - All local requests require the header `x-codeium-csrf-token: <csrf_token>`.
  - The switcher discovers running `language_server` instances by inspecting `/proc/<pid>/cmdline`, socket inodes in `/proc/<pid>/fd`, and listening ports in `/proc/net/tcp` (see `internal/quota/language_server.go`).
- **Binary Resolution Priority**:
  When locating the Antigravity binary to launch or supervise, inspect paths in this exact order (GUI IDE and desktop binaries are prioritized before CLI):
  1. CLI flag: `--bin` or `--antigravity-bin` (or `overrideBin` parameter).
  2. Environment variable: `ANTIGRAVITY_BIN`.
  3. Saved configuration: `~/.config/antigravity-account-switcher/config.json` (`antigravity_bin` key).
  4. User XDG directories: `~/.local/bin/antigravity-ide`, `~/.local/bin/antigravity`, `~/.local/share/antigravity-ide/...`, `~/.local/share/antigravity/...`.
  5. User tools directory: `~/tools/Antigravity-IDE/...`, `~/tools/Antigravity/...`.
  6. System FHS paths: `/usr/local/bin/antigravity-ide`, `/usr/local/bin/antigravity`, `/opt/antigravity-ide/...`, `/opt/antigravity/...`.
  7. User CLI fallback: `~/.local/bin/agy`.
  8. System `$PATH`: `antigravity-ide`, `antigravity`, `agy`.
- **Existing Credentials (Auto-Import)**:
  - Antigravity stores active Google OAuth credentials in `~/.gemini/antigravity-acp/acp_token.json` or `~/.gemini/antigravity-cli/acp_token.json`.
  - The switcher automatically imports these credentials if the account pool is empty on first boot (`internal/oauth/auto_import.go`).
- **Electron Auto-Updater (`APPIMAGE`)**:
  - On Linux, Antigravity 2.0 uses Electron's `AppImageUpdater`. When extracted from `.tar.gz` without an AppImage runtime, in-app `Help -> Check for Updates` fails with `ERR_UPDATER_OLD_FILE_NOT_FOUND` if `process.env.APPIMAGE` is missing.
  - The supervisor explicitly injects `APPIMAGE=<antigravity_bin_path>` into the child process environment to allow seamless updates.
- **Voice & Speech-to-Text (`speech.googleapis.com`)**:
  - Antigravity communicates with `speech.googleapis.com` for voice input.
  - To prevent interference in `launch`/`wrap` mode, `BuildScopedEnv` injects `HTTP(S)_PROXY` + `NO_PROXY=speech.googleapis.com` and `handleConnect` provides raw bidirectional RFC 7231 TCP pass-through tunneling (no TLS interception). Standalone `CLOUD_CODE_URL`-only wrappers and `systemd` daemons bypass `HTTP(S)_PROXY` altogether.
- **Loopback Security Invariant (`isAllowedMutationOrigin`)**:
  - The web dashboard/API has no built-in authentication and rejects cross-origin mutation requests whose `Origin` host is not `127.0.0.1`, `localhost`, or `::1` (`403`). Keep `serve` bound to `127.0.0.1` and recommend SSH local forwarding (`permitopen="127.0.0.1:1831"`) for multi-host sharing rather than disabling the origin check.
- **Model Quotas & Intra-Family Fallback**:
  - In Google Cloud Code PA (`daily-cloudcode-pa.googleapis.com`), different models within the same provider family (e.g. `gemini-2.5-pro` and `gemini-2.5-flash`) operate under separate quota buckets.
  - The fallback engine and configuration validation must allow intra-family model fallback as long as primary and secondary models are distinct (`primary != secondary`).

---

## Macro Architecture & Design Invariants

The codebase adheres strictly to **Clean Architecture / Hexagonal Principles**:

```
                      +-----------------------------+
                      |       Antigravity 2.0       |
                      |  (Electron + Go LangServer) |
                      +--------------+--------------+
                                     | CLOUD_CODE_URL (failover) | CONNECT pass-through (launch/wrap)
                                     v
+-------------------------------------------------------------------------+
|                  ANTIGRAVITY ACCOUNT SWITCHER (Single Binary)           |
|                                                                         |
|  [Launcher / Supervisor]       [In-Process Proxy & Failover]            |
|  * Linux PR_SET_PDEATHSIG      * 100MB Replay Request Buffer            |
|  * Scoped Environment Vars     * Dynamic Active Bearer Injection        |
|  * Subprocess Lifecycle        * Instant 429 Failover & Replay          |
|                                * SSE Stream Interceptor & Metrics       |
|                                * Transparent RFC 7231 CONNECT Tunnel   |
|                                                                         |
|  [Quota & Introspection]       [OAuth Engine]                           |
|  * Cloud Code PA Poller        * RFC 8252 Loopback Server               |
|  * /proc LanguageServer Probe  * ACP Token Auto-Import                  |
|                                                                         |
|  [Storage Engine]              [Web Dashboard]                          |
|  * Pure-Go SQLite WAL Mode     * Embedded Web GUI & SSE Realtime Stream |
|  * accounts.db (Zero CGO)      * Telemetry & Account Management         |
+------------------------------------+------------------------------------+
                                     |
                                     v
                  +--------------------------------------+
                  |   Google Cloud Code PA Upstream      |
                  |  (daily-cloudcode-pa.googleapis.com) |
                  +--------------------------------------+
```

### Key Architectural Invariants
1. **Zero CGO at Runtime (Pure Go Static Binary)**:
   - Release binaries are compiled with `CGO_ENABLED=0`.
   - SQLite is handled using the pure-Go driver `modernc.org/sqlite`. Never introduce Cgo or external C libraries into runtime code.
2. **Layer Separation**:
   - `internal/domain/`: Enterprise business rules, core entities (`Account`, `QuotaBucket`, `TokenMetric`, `ProxyEvent`), and interfaces (repository and service contracts). No external dependencies.
   - `internal/store/sqlite/`: Thread-safe persistence adapter in WAL mode (`journal_mode=WAL`, `busy_timeout=5000`).
   - `internal/proxy/`: In-memory reverse and forward proxy, 100MB request buffer (`NewBufferedRequestWithLimit`), dynamic Bearer token replacement, failover engine, union model list fan-out, and SSE stream parsing.
   - `internal/launcher/`: Process supervisor. Couples process lifecycles via Linux `PR_SET_PDEATHSIG` (if switcher dies, child dies; if child exits, switcher terminates cleanly).
   - `internal/quota/`: Background daemon querying Google Cloud Code PA API endpoints and probing local `language_server` sockets.
   - `internal/metrics/`: Token aggregation, API-equivalent USD valuation, monotonic `quota_snapshots` cap calibration, and competitor benchmark comparisons.
   - `internal/oauth/`: RFC 8252 loopback OAuth2 server for account onboarding.
   - `internal/web/`: HTTP server embedding frontend assets (`embed.FS`) and providing SSE event feeds.
3. **Transition-Edge Event Logging (No Request-Level Flooding)**:
   - State transitions (e.g. switching from primary to secondary model upon 429, predictive fallback on quota exhaustion, or quota restoration) must emit user-facing logs **strictly once per transition**.
   - Subsequent in-flight requests and streaming SSE chunks during the degraded state must proceed silently without repeating the transition banner, preserving clean terminal output and preventing log pollution.
4. **Cross-Platform Compatibility (Linux, macOS, Windows)**:
   - Zero CGO ensures seamless static compilation across all target platforms (`GOOS=windows`, `darwin`, `linux`).
   - Process lifecycle manages Linux-specific signaling (`lifecycle_linux.go`) alongside safe stubs for Windows and macOS (`lifecycle_other.go`).
   - Browser launching handles platform-specific tools (`open` on macOS, `rundll32` on Windows, `xdg-open` on Linux).
   - Local `language_server` discovery via `/proc` on Linux automatically and transparently falls back to direct Google Cloud Code PA endpoint polling on Windows and macOS.
   - For full deployment steps, architecture, and native parity requirements on Windows, see `WINDOWS_COMPATIBILITY.md`.
5. **Union Model List Merging & IDE UI Parity**:
   - `language_server`'s model picker calls `POST /v1internal:fetchAvailableModels` with no model in the payload, so the proxy intercepts it (`isModelListRequest` → `serveMergedModelList`) instead of resolving a single account.
   - The request is fanned out to every enabled account (bounded concurrency, `DefaultModelListTimeout` per account, expired tokens refreshed first). Responses are merged by `MergeModelListResponses`: union of the `models` map (enabled entry wins, adopting the highest `quotaInfo.remainingFraction` or earliest `resetTime` when all are exhausted across enabled entries), merged `agentModelSorts` by `displayName`, and the active account's `defaultAgentModelId`.
   - **Antigravity IDE Parity**: The IDE UI explicitly parses only `agentModelSorts[0].groups[0].options`. Fan-out models must be appended directly into `groups[0].modelIds` (`appendModels`) rather than appended as new groups (`groups[1]`), ensuring all pooled models appear in the editor picker.
   - **Category-Less Quota Routing**: Requests lacking model metadata (such as `POST /v1internal:retrieveUserQuotaSummary`) route to `GetActiveForCategory(ctx, CategoryClaudeGPT)` first, ensuring the IDE "View Usage" flyout displays live quota for the primary active assistant.
   - The merge works on raw JSON (`map[string]json.RawMessage`), so upstream fields this codebase does not model survive byte-for-byte. Never re-marshal through a reduced typed struct.
   - The merged catalog is cached for `DefaultModelListCacheTTL` and invalidated by a change in the sorted account-ID/status set, 429 failover transitions, or explicit `InvalidateModelListCache()`. Each merge also persists discovered models via `UpsertAccountModels` so per-model eligibility routing stays fresh.
   - Exhausted accounts still contribute entitlements; only `AccountStatusDisabled` accounts are excluded from the fan-out.

---

## Tooling & Verification Commands

Always run these standard commands to validate changes:

```bash
# 1. Format code according to Go standard style
make fmt          # Runs: gofmt -s -w .

# 2. Static analysis and linting (must report 0 errors)
make lint         # Runs: go vet ./... and golangci-lint run ./...

# 3. Unit and integration tests with data race detector (must pass with 0 races)
make test-race    # Runs: go test -v -race -timeout=300s ./...

# 4. Pure Go static compilation check (validates zero CGO requirement)
make build-static # Compiles with CGO_ENABLED=0
```

> **Note on Testing**: `make test-race` uses `-race` (TSan), which requires a C compiler (GCC) during test runs only. Production compilation uses `make build` or `make build-static` (`CGO_ENABLED=0`).

---

## GitHub Workflow & Pull Request Rules

The repository enforces strict continuous integration via GitHub Actions (`.github/workflows/ci.yml` and `.github/workflows/release.yml`).

### Branching & Commit Conventions
- Branch naming: `feat/<name>`, `fix/<name>`, `docs/<name>`, `test/<name>`, `refactor/<name>`.
- Commit messages: Follow [Conventional Commits](https://www.conventionalcommits.org/):
  - `feat:`, `fix:`, `docs:`, `refactor:`, `test:`, `chore:`.
  - Example: `fix(proxy): preserve Content-Length header on replayed requests`

### Open-Source Code & Test Cleanliness
- **Zero Agent Jargon**: Never commit internal agent orchestration artifacts, milestone markers, or challenger identifiers (`M1`, `M2`, `M3`, `M4`, `M5`, `challenger`, `adversarial`) in production filenames or test function names.
- **Idiomatic Go Naming**: All test files must follow idiomatic Go naming representing actual feature domains (e.g. `cli_precedence_test.go`, `model_rewriter_stress_test.go`, `fallback_wiring_test.go`), and test functions must clearly describe the behavior under test (e.g. `TestCLI_PrecedenceMatrix`, `TestFailover_Stress`).

### Pre-PR Checklist
Before opening a Pull Request or pushing code:
- [ ] Code is formatted with `make fmt`.
- [ ] Linters pass with zero warnings via `make lint`.
- [ ] All tests pass without data races via `make test-race`.
- [ ] Static binary compiles cleanly via `make build-static`.
- [ ] All tests and source files use clean, idiomatic Go naming (zero milestone markers like M1-M5 or challenger labels).
- [ ] Fill out all sections of `.github/pull_request_template.md`.
- [ ] Ensure documentation is kept synchronized (`README.md` and `README.pt-BR.md` for user-facing changes).
