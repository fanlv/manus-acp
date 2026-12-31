# manus-acp

[中文使用说明](README.zh-CN.md)

Use [Manus API v2](https://open.manus.im/docs/v2/introduction) from Sophia or another
[Agent Client Protocol](https://agentclientprotocol.com/) client. This unofficial
Go adapter runs as an ACP agent over stdio. Each session maps to one Manus task.

## Get started

Build with Go 1.25 or later from the repository root.

```sh
go build -trimpath -o bin/manus-acp ./cmd/manus-acp
./bin/manus-acp --version
```

In Sophia, add a custom ACP provider under **Settings → AI providers**.
Use the absolute path to `bin/manus-acp` as the program. Leave arguments
empty for the cloud sandbox. Set `MANUS_API_KEY` in the provider environment
or point `MANUS_API_KEY_FILE` at a single-line key file outside the workspace.
The file takes precedence. Keep it readable only by your user.

The executable speaks newline-delimited ACP JSON over stdin/stdout. Model
discovery is local. The first prompt creates a Manus task and may use credits.
Subsequent prompts continue that task. [Manus events](https://open.manus.ai/docs/v2/task-lifecycle)
are polled and translated into text, plans, tool calls and attachment links.

## Choose where the task runs

The machine launching `manus-acp` and the machine running the task can differ.
With no device selected, Manus uses its cloud sandbox. Your local working
directory is never mirrored automatically.

```sh
# With credentials in the environment, inspect devices without starting a task.
./bin/manus-acp --list-devices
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
| `--working-directory` | `MANUS_WORKING_DIRECTORY` | Device-specific |
| `--state-dir` | `MANUS_ACP_STATE_DIR` | `~/.manus-acp/sessions` |
| `--worktree` | — | Off |
| `--allow-file-links` | — | Off |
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

## Conversations and approvals

- `session/resume` reopens a local session without replay. `session/load` replays
  history from Manus. Use the same state directory, working directory, project,
  API endpoint and execution target. Use separate state directories for separate
  accounts. State files contain task IDs, event IDs, configuration and status.
  API keys and message bodies stay out of these files.
- `session/cancel` stops the active Manus task. A later prompt can continue it.
  After an interrupted poll, send `/manus sync` as the entire message to fetch
  progress without resubmitting. If task creation times out before returning an
  ID, check Manus before retrying. Writes are never automatically retried.
- Answer questions in ordinary chat. For a terminal command, inspect the
  displayed command and directory, then send `/manus approve <event-id>` to
  approve it once. The adapter never asks an auto-approving ACP client to decide.
  For other actions, open the supplied Manus link, review there and send
  `/manus sync`. An ordinary instruction skips a pending action.
- Send inline images, audio, embedded resources or HTTPS resource links through
  ACP. `--allow-file-links` additionally enables uploads of explicit `file://`
  resource links to regular files inside the ACP working directory. Text paths
  stay text. Clients that only send text need another way to supply files,
  such as an authorized Desktop folder. Output download URLs can expire.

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

Run `go test -race ./...` and `go vet ./...`. The tests use local HTTP servers
and the Go ACP SDK. They require no Manus account and create no billable tasks.
