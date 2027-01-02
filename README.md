# manus-acp

[中文使用说明](README.zh-CN.md)

`manus-acp` is a standalone, unofficial Go adapter for Manus API v2. It runs
as an Agent Client Protocol (ACP) agent over standard input and output. Each
ACP session maps to one Manus task. [Manus API v2](https://open.manus.ai/docs/v2/introduction)
· [Agent Client Protocol](https://agentclientprotocol.com/)

## Install

Install on the machine that launches the adapter. The release scripts support
ARM64 and x86-64 on macOS, Linux and Windows. They verify the checksum and version,
then install the executable under your home directory.

On macOS or Linux, download and run the installer.

```sh
curl -fsSLO https://github.com/fanlv/manus-acp/releases/latest/download/install.sh
sh install.sh
"$HOME/.local/bin/manus-acp" --version
```

On Windows, run the PowerShell installer.

```powershell
Invoke-WebRequest -UseBasicParsing https://github.com/fanlv/manus-acp/releases/latest/download/install.ps1 -OutFile install.ps1
.\install.ps1
& (Join-Path $HOME '.local\bin\manus-acp.exe') --version
```

## Check versions and upgrade

These commands work without a Manus API key. If the installation directory
is outside your PATH, use the executable path shown above.

| Command | Result |
| --- | --- |
| `manus-acp --version` | Prints the installed version offline, for example `manus-acp 0.2.1` |
| `manus-acp latest-version` | Prints just the latest stable version, for example `0.2.1` |
| `manus-acp upgrade` | Updates the current executable only if a newer release is available |

`latest-version` reads the GitHub Latest redirect and falls back to the GitHub
Releases API. Only an upgrade downloads release assets. It verifies the SHA-256
checksum and the new binary's version before replacing the executable. If the
asset host is unreachable, configure `HTTPS_PROXY` in the launch environment.
Existing sessions and credentials are preserved.

For older versions without `upgrade` or local `dev` builds, rerun the installer.
Use `sh install.sh --version 0.2.0` or
`.\install.ps1 -Version 0.2.0` to pin a release. Use `sh install.sh --uninstall`
or `.\install.ps1 -Uninstall` to remove the executable.

## Connect an ACP client

Register a stdio agent in your ACP client. Set the command to the absolute
path of the installed executable and leave arguments empty for the default
cloud sandbox. Tasks use Manus-side tools. Send an empty `mcpServers` list.
A nonempty list returns an ACP invalid parameters error.

Set `MANUS_API_KEY` in the agent's environment or use `MANUS_API_KEY_FILE`
to point to an absolute path on the machine launching the agent. The key file
takes precedence. Store one key per file outside the workspace and restrict
access to your user account. Run the installed executable with `--account`
and the same credentials to verify the key in a terminal.
[Manus API authentication](https://open.manus.ai/docs/v2/authentication)

The agent speaks newline-delimited ACP JSON. The first prompt creates a Manus
task and may use credits. Subsequent prompts continue that task. The adapter
polls Manus events and sends text, plans, tool calls and attachment links
through `session/update`. [Manus task lifecycle](https://open.manus.ai/docs/v2/task-lifecycle)

## Choose where the task runs

The machine launching `manus-acp` and the machine running the task can differ.
With no device selected, Manus uses its cloud sandbox. Your local working
directory is never mirrored automatically.

Clients that display ACP `configOptions` can show an **Execution device**
selector (`execution_device`, category `mode`). Before the first prompt,
choose the sandbox, an online cloud computer, or an authorized folder on an
online Desktop. The adapter rechecks the selection before creating the task.

Use `--device-id` to pin the target and hide the picker. Use
`--discover-devices=false` to disable discovery. Go embedders can enable
the picker with `Config.DiscoverDevices`.

```sh
# With credentials in the environment, inspect devices without starting a task.
"$HOME/.local/bin/manus-acp" --list-devices
```

| Target | Agent arguments |
| --- | --- |
| Manus cloud sandbox | Leave empty |
| Persistent cloud computer | `--device-id <id>` |
| Manus Desktop | `--device-id <id> --working-directory <exact-folder-path>` |
| Desktop Git worktree | Add `--worktree` for an authorized Git root |

Choose an online device from [device.list](https://open.manus.ai/docs/v2/device.list).
For Desktop, allow the API key on the device and add the exact folder in Manus
Desktop. Omitting `--working-directory` uses the ACP working directory on
Desktop and the default workspace on a cloud computer. An invalid device or
Desktop directory fails the request. Start a new session to change targets.
[Manus task creation](https://open.manus.ai/docs/v2/task.create)

## Configuration

Flags override the corresponding environment variables.

| Flag | Environment | Default |
| --- | --- | --- |
| `--api-key-file` | `MANUS_API_KEY_FILE` | Use `MANUS_API_KEY` |
| `--profile` | `MANUS_AGENT_PROFILE` | `standard` |
| `--project-id` | `MANUS_PROJECT_ID` | No Manus project |
| `--device-id` | `MANUS_DEVICE_ID` | Cloud sandbox |
| `--discover-devices` | — | On in the CLI |
| `--working-directory` | `MANUS_WORKING_DIRECTORY` | Device-specific |
| `--state-dir` | `MANUS_ACP_STATE_DIR` | `~/.manus-acp/sessions` |
| `--worktree` | — | Off |
| `--allow-file-links` | — | Off |
| `--file-link-root` | `MANUS_FILE_LINK_ROOT` | Off |
| `--poll-interval` | — | `2s` |
| — | `MANUS_API_BASE_URL` | `https://api.manus.ai/v2` |

Use absolute paths for the key file and state directory. Only override the API
base URL with a trusted endpoint. It receives the API key. HTTP is restricted to
loopback for testing. Multiple sessions share the account's
[request limits](https://open.manus.ai/docs/v2/rate-limits).

The ACP `model` selector supports `standard`, `lite`, `max` and `flex`. Max adds
the `thought_level` selector with `medium`, `high`, `extra` and `ultra`.
The initial profile can also be `max-high` or another `max-<level>` value.
Flex requires a configured Manus Flex account.

## Account and credit usage

Set `MANUS_API_KEY` or use `--api-key-file` to query account and credit usage.
Here `manus-acp` refers to the installed executable on your `PATH` or its
absolute path.

```sh
manus-acp --account
manus-acp --usage
manus-acp --usage-history --limit 20
manus-acp --usage-history --limit 20 --cursor '<next_cursor>'
```

The commands print JSON and exit without starting a task.
[Account](https://open.manus.ai/docs/v2/user.me) includes the user ID and
available profile fields. Use `total_credits` from
[available credits](https://open.manus.ai/docs/v2/usage.availableCredits)
for the spendable balance. [History](https://open.manus.ai/docs/v2/usage.list)
returns signed changes, newest first. Negative values indicate spending.
Use `next_cursor` when `has_more` is true. Page size is 1–100, default 20.
History timestamps are Unix seconds.

When [task.detail](https://open.manus.ai/docs/v2/task.detail) returns a final
`credit_usage`, the adapter reports cumulative `cost` in `credits` through
ACP `usage_update`. Both that update and the final prompt response carry
`_meta["io.github.fanlv.manus-acp/usage"]` with the task ID, total and,
when a baseline is available, the change this turn. Zero token counters
with `tokensAvailable: false` indicate Manus provides no token counts.
Sync and older sessions without a baseline report only the total. Values
use the original API units without conversion to money.

## Projects and ACP extensions

On each `tool_call` update, `title` holds the display text. The Manus tool
name is available in `_meta["io.github.fanlv.manus-acp/toolName"]`.

Set `--project-id` or `MANUS_PROJECT_ID` to use a Manus project's instructions
and files. The task keeps its project across follow-up prompts.

ACP clients can call `_manus/projects` to list available projects as
`{"projects":[{"id":"…","name":"…"}]}`. The adapter advertises the task
extension in `agentCapabilities.promptCapabilities._meta` in the `initialize`
response. To use the extension, include the following `_meta` in
`session/prompt` parameters.

```json
{
  "io.github.fanlv.manus-acp/task": {
    "projectId": "example-project-id",
    "outputs": ["report"]
  }
}
```

Set `projectId` on the first prompt to override the configured project. Each
name in `outputs` must be nonempty and unique. The prompt response returns
exactly those fields as strings under the same `_meta` key. Failed extraction
or a mismatched result returns a prompt error. After a polling interruption,
send `/manus sync` with the same `outputs` to recover the result. [Manus structured output](https://open.manus.ai/docs/v2/structured-output)

Clients that implement `_manus/confirm` may also set `interactive: true` in
the task extension. The reverse request includes `sessionId`, `url` and `kind`.
A `question` may include `description`, `options` and `multiple`. A
`terminalExecute` or `apiHighCreditNotice` includes `command` and may include
`directory`. For an `external` interaction, direct the user to `url`.
Return `{"action":"answer","text":"…"}` for a question,
`{"action":"accept"}` or `{"action":"reject"}` for a reviewed command or
credit notice, or `{"action":"sync"}` to refresh after handling a wait in Manus.

## Conversations and approvals

- `session/list` imports all tasks visible to the API key, including web and
  Desktop tasks and archived tasks, using `task.list?sort=last_activity` and
  ACP pagination. Deleted or inaccessible tasks are excluded. Existing local
  ACP IDs and replay cursors are preserved. Imported tasks are associated with
  `--working-directory`, or the listing client's working directory if unset;
  this does not mirror files or change
  the task's execution environment. Open a task to replay its history. Listing
  and loading do not submit prompts or create paid tasks.
- `session/resume` reopens a local session without replay. `session/load` replays
  history from Manus. Use the same state directory, working directory, project,
  API endpoint and execution target. Use separate state directories for separate
  accounts. State files contain task IDs, event IDs, configuration, status,
  the latest reported task cost and the time of a pending reply. API keys and
  message bodies stay out of these files.
- If a follow-up reply arrives without a stop event, the adapter waits for
  three polls with no new events, then checks `task.detail` twice to confirm
  completion. If five consecutive checks predate the reply, the adapter keeps
  the session open and prompts you to send `/manus sync`.
- `session/cancel` stops the active Manus task. A later prompt can continue it.
  After an interrupted poll, send `/manus sync` as the entire message to fetch
  progress without resubmitting. If task creation times out before returning an
  ID, check Manus before retrying. Writes are never automatically retried.
- In ordinary chat, reply directly to answer a question. For a terminal
  command, verify the displayed command and directory, then send
  `/manus approve <event-id>` to approve it once. Review other actions through
  the supplied Manus link and send `/manus sync` to refresh. An ordinary
  instruction skips a pending action.

## Attachments

The adapter accepts inline images, audio and embedded resources up to 20 MiB
per attachment. Clients can also send HTTPS URLs as resource links. The CLI's
ACP message limit is 64 MiB including base64 encoding and JSON.
[ACP content blocks](https://agentclientprotocol.com/protocol/v1/content)

To enable local `file://` resource links, set `--file-link-root` or
`MANUS_FILE_LINK_ROOT` to the absolute path of an attachment directory on the
machine running the adapter. This takes precedence over `--allow-file-links`,
which grants access within the session's working directory. The adapter reads
explicit links to regular files, uploads them to Manus, and sends their IDs
with the prompt. The same upload flow applies to Desktop tasks.
[Manus file uploads](https://open.manus.ai/docs/v2/file.upload)

The adapter sends generated files to the client as HTTPS `resource_link`
blocks. Manus download URLs can expire.

## Use from Go

`*manusacp.Agent` implements `acp.Agent` and `acp.ExtMethodHandler` from
[github.com/eino-contrib/acp](https://github.com/eino-contrib/acp).
Create one agent per connection. Call `SetClientConnection` before `Start` so
the agent can stream updates and request confirmations from the client.

```go
package main

import (
    "context"
    "errors"
    "io"
    "log"
    "os"

    "github.com/eino-contrib/acp"
    "github.com/eino-contrib/acp/conn"
    "github.com/eino-contrib/acp/transport/stdio"
    manusacp "github.com/fanlv/manus-acp"
)

func main() {
    // Disable wire traces before reading prompts or attachments.
    acp.SetLogger(nil, acp.LevelWarn)
    agent, err := manusacp.New(manusacp.Config{APIKey: os.Getenv("MANUS_API_KEY")})
    if err != nil {
        log.Fatal(err)
    }
    transport := stdio.NewTransport(os.Stdin, os.Stdout, stdio.WithMaxMessageSize(64<<20))
    client := conn.NewAgentConnectionFromTransport(agent, transport)
    agent.SetClientConnection(client)
    defer client.Close()
    if err := client.Start(context.Background()); err != nil {
        log.Fatal(err)
    }
    <-client.Done()
    if err := client.Err(); err != nil && !errors.Is(err, io.EOF) {
        log.Fatal(err)
    }
}
```

## Repository layout

| Path | Responsibility |
| --- | --- |
| Root package | Public Go API, ACP entry points, model and device selection |
| [cmd/manus-acp](cmd/manus-acp) | CLI flags, account queries and stdio startup |
| [internal/release](internal/release) | GitHub release discovery and verified CLI upgrades |
| [internal/turn](internal/turn) | Prompt submission, polling, replay, confirmations, results and credits |
| [internal/session](internal/session) | Session state, file locks and atomic saves |
| [internal/content](internal/content) | ACP and Manus message conversion, attachment handling |
| [internal/manus](internal/manus) | Manus API v2 HTTP client and response types |
| [integration](integration) | ACP conversations, binary round trips and an opt-in live test |
| [scripts](scripts) | Installers, release builds and offline installation tests |

## Build and release

With Go 1.25 or later, run `go build -trimpath -o bin/manus-acp ./cmd/manus-acp`.
Run `go test -race ./...` and `go vet ./...`. By default tests use local HTTP
servers. `TestBinaryE2E` builds the CLI and restarts it between turns.

To run the same conversation against Manus, set `MANUS_API_KEY` in your
environment and run the following command. **Each run creates a Lite sandbox
task and may consume credits.** It uploads a synthetic text file, checks the
structured reply, resumes the session, asks for a file and checks sync for
duplicates. It uses the official API and ignores configured projects and devices.

```sh
MANUS_ACP_LIVE_TEST=1 go test -count=1 -run '^TestLiveManusE2E$' ./integration
```

To check a release locally, run `sh scripts/build-release.sh v0.2.0` followed by
`sh scripts/check-install.sh`. Pushing a stable `vX.Y.Z` tag triggers the release
workflow for macOS, Linux and Windows on ARM64 and x86-64.
