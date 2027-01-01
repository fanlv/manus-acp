# manus-acp

[中文使用说明](README.zh-CN.md)

Use [Manus API v2](https://open.manus.im/docs/v2/introduction) from Sophia or another
[Agent Client Protocol](https://agentclientprotocol.com/) client. This unofficial
Go adapter runs as an ACP agent over stdio. Each session maps to one Manus task.

## Get started

1. Open **Settings → AI Providers → AI provider accounts** in [Sophia](https://github.com/fanlv/sophia).
   Choose the execution environment and install **Manus**. Skip this step if you installed it from a terminal.
2. Expand **Manus** and save a [Manus API key](https://open.manus.ai/docs/v2/authentication)
   under **Account information**. The availability check tests the ACP connection without creating a billable task.
3. Start a new chat with Manus. The default target is the cloud sandbox.

When an update is available, click **Upgrade**. To remove the program, choose
**Manus → ⋯ → Uninstall** in the same environment and confirm the path.

Use a Sophia server that includes the [Manus integration](https://github.com/fanlv/sophia/commit/588a4511ec49b2efafe4410f62c3009b1a74c73e).
Remote execution also requires `sophia-daemon-v0.2.2` or later. If GitHub downloads
time out, install from a terminal with a working proxy, then enable `https_proxy`
for Manus under **Settings → AI Providers → Environment** for future updates.

### Install or upgrade from a terminal

Run this on the machine where Sophia launches the agent. The script supports
macOS and Linux on ARM64 and x86-64. It verifies the release checksum and
version, then installs under your home directory without sudo or shell changes.

```sh
curl -fsSL https://github.com/fanlv/manus-acp/releases/latest/download/install.sh | sh
"$HOME/.local/bin/manus-acp" --version
```

To pin a version, download [install.sh](https://github.com/fanlv/manus-acp/releases/latest/download/install.sh) and run `sh install.sh --version 0.1.0`.
To uninstall, run `sh install.sh --uninstall` or remove the binary offline.
Both keep `~/.manus-acp/sessions` and credentials. Clear saved keys separately in Sophia.

```sh
rm -f "$HOME/.local/bin/manus-acp"
```

On older Sophia versions, add a custom ACP provider. Use the absolute path
printed by `echo "$HOME/.local/bin/manus-acp"` as the program and leave arguments
empty. Set `MANUS_API_KEY` or point `MANUS_API_KEY_FILE` at a single-line key
file outside the workspace. Keep it readable only by your user. The key file
takes precedence over `MANUS_API_KEY`, which overrides the saved account key.

The executable speaks newline-delimited ACP JSON over stdin/stdout. Model
discovery is local. Device discovery makes a read-only request when a key is
configured. The first prompt creates a Manus task and may use credits.
Subsequent prompts continue that task. [Manus events](https://open.manus.ai/docs/v2/task-lifecycle)
are polled and translated into text, plans, tool calls and attachment links.

## Choose where the task runs

The machine launching `manus-acp` and the machine running the task can differ.
With no device selected, Manus uses its cloud sandbox. Your local working
directory is never mirrored automatically.

Before the first prompt choose **Manus device** in Sophia's model picker.
The CLI advertises `execution_device` in ACP `configOptions` with category
`mode`. Choose the sandbox, an online cloud computer, or an authorized
folder on an online Desktop. The adapter rechecks the selection before
creating the task. Start a new session to switch devices.

Use `--device-id` to pin the target and hide the picker. Use
`--discover-devices=false` to disable discovery. Go embedders can enable
the picker with `Config.DiscoverDevices`.

```sh
# With credentials in the environment, inspect devices without starting a task.
"$HOME/.local/bin/manus-acp" --list-devices
```

| Target | Provider arguments |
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
See [task.create](https://open.manus.im/docs/v2/task.create) for the device rules.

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

In Sophia, open **Settings → AI Providers → Manus API Key → Refresh usage**
for the account, spendable balance and ten recent changes. These queries
run on the selected execution host. Standalone commands need their own
`MANUS_API_KEY` or `--api-key-file`.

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

## Using Manus projects and workflows in Sophia

With an updated Sophia and adapter on the execution host, select a **Manus
project** in the Agent settings to reuse that project's instructions and files.
Listing projects does not create a task. New jobs keep the selected project
even after an Agent edit. Leaving the selector at its default uses the
adapter's `--project-id` when configured.

During a turn, expand **Plan** in the conversation to see the active and
completed steps. Answer questions using the suggested choices or free text.
Review the actual command and directory before allowing a terminal or
high-credit operation once. Manus does not include a credit estimate in the
notice. Review unsupported actions in Manus and refresh the card afterwards.

For a Graph Prompt node, declare output variables such as `report` as usual.
Sophia requests [structured output](https://open.manus.ai/docs/v2/structured-output)
with a required string for each variable. A downstream node can reference
`{{report}}`. Failed extraction fails the step, even if Manus supplied defaults.

## Conversations and approvals

- `session/resume` reopens a local session without replay. `session/load` replays
  history from Manus. Use the same state directory, working directory, project,
  API endpoint and execution target. Use separate state directories for separate
  accounts. State files contain task IDs, event IDs, configuration, status and the latest reported task cost.
  API keys and message bodies stay out of these files.
- `session/cancel` stops the active Manus task. A later prompt can continue it.
  After an interrupted poll, send `/manus sync` as the entire message to fetch
  progress without resubmitting. If task creation times out before returning an
  ID, check Manus before retrying. Writes are never automatically retried.
- Clients without the interactive cards can answer questions in ordinary
  chat. For a terminal command, inspect the
  displayed command and directory, then send `/manus approve <event-id>` to
  approve it once. The adapter never asks an auto-approving ACP client to decide.
  For other actions, open the supplied Manus link, review there and send
  `/manus sync`. An ordinary instruction skips a pending action.

## Attachments

In Sophia versions that support [ACP resource links](https://agentclientprotocol.com/protocol/v1/content),
attach files or images to the message as usual. Sophia passes the selected files
as `resource_link` blocks and restricts the adapter to its upload directory.
For remote execution, the updated Sophia daemon stages the files on the
execution host and sets the attachment directory there.

The adapter [uploads the files to Manus](https://open.manus.ai/docs/v2/file.upload)
and sends their IDs with the task or follow-up message, including when targeting
Desktop. No public link to Sophia is required. Paths typed into a message do
not trigger uploads.

Generated files arrive as HTTPS `resource_link` blocks. Sophia saves them
with the conversation on the server, including files from remote tasks.
Automatic copies are limited to 64 MiB per file and 256 MiB per turn.
If a copy fails, Sophia retains the temporary download link, which can expire.

If the adapter or daemon lacks support for a restricted attachment directory,
Sophia sends embedded resources instead, up to 20 MiB per file and 40 MiB per
turn. Upgrade both to use file links for larger uploads.

Other ACP clients can send inline images, audio, embedded resources and HTTPS
links. Local `file://` links are disabled by default. Set `--file-link-root`
to an absolute directory to allow regular files inside it. This takes
precedence over `--allow-file-links`, which permits files in the session's
working directory.

## Use from Go

Create one agent per ACP connection. The CLI uses the same exported API.

```go
package main

import (
    "context"
    "errors"
    "log"
    "os"

    acp "github.com/caelis-labs/acp-go-sdk"
    "github.com/caelis-labs/acp-go-sdk/transport/stdio"
    manusacp "github.com/fanlv/manus-acp"
)

func main() {
    agent, err := manusacp.New(manusacp.Config{APIKey: os.Getenv("MANUS_API_KEY")})
    if err != nil {
        log.Fatal(err)
    }
    err = stdio.ServeAgent(context.Background(), agent, acp.ConnectionOptions{})
    if err != nil && !errors.Is(err, acp.ErrPeerClosed) {
        log.Fatal(err)
    }
}
```

## Build and release

With Go 1.25 or later, run `go build -trimpath -o bin/manus-acp ./cmd/manus-acp`.
Run `go test -race ./...` and `go vet ./...`. The tests use local HTTP servers
and the Go ACP SDK. They require no Manus account and create no billable tasks.
To check a release locally, run `sh scripts/build-release.sh v0.1.0` followed by
`sh scripts/check-install.sh`. Pushing a stable `vX.Y.Z` tag triggers the release
workflow for macOS, Linux and Windows on ARM64 and x86-64.
