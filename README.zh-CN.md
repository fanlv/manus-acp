# manus-acp

[English](README.md)

`manus-acp` 是用 Go 编写的独立 Manus API v2 非官方适配器。它作为 ACP Agent，通过标准输入输出与客户端通信。每个 ACP 会话对应一个 Manus 任务。[Manus API v2](https://open.manus.ai/docs/v2/introduction) · [ACP 协议](https://agentclientprotocol.com/)

## 安装

在启动适配器的机器上安装。脚本支持 macOS、Linux 和 Windows 的 ARM64 与 x86-64 架构，校验 SHA-256 和版本后，将可执行文件安装到当前用户的主目录下。

macOS 或 Linux 上运行以下命令。

```sh
curl -fsSLO https://github.com/fanlv/manus-acp/releases/latest/download/install.sh
sh install.sh
"$HOME/.local/bin/manus-acp" --version
```

Windows 上使用 PowerShell。

```powershell
Invoke-WebRequest -UseBasicParsing https://github.com/fanlv/manus-acp/releases/latest/download/install.ps1 -OutFile install.ps1
.\install.ps1
& (Join-Path $HOME '.local\bin\manus-acp.exe') --version
```

## 查看版本和升级

以下命令都不需要 Manus API 密钥。如果安装目录不在 PATH 中，请使用上面的可执行文件路径。

| 命令 | 用途 |
| --- | --- |
| `manus-acp --version` | 离线显示本机版本，例如 `manus-acp 0.2.1` |
| `manus-acp latest-version` | 只输出最新稳定版的版本号，例如 `0.2.1` |
| `manus-acp upgrade` | 有更新时升级当前可执行文件，保留会话和凭据 |

`latest-version` 优先从 GitHub 最新发布页的跳转地址读取版本，失败时改查 GitHub Releases API。只有实际升级才会下载发布附件。程序会先校验 SHA-256 和新程序的版本号，再替换原文件。若无法连接附件域名，可在启动环境中设置 `HTTPS_PROXY`。

尚未提供 `upgrade` 的旧版或本地 `dev` 构建可重新运行安装脚本。指定版本可用 `sh install.sh --version 0.2.0` 或 `.\install.ps1 -Version 0.2.0`。卸载可用 `sh install.sh --uninstall` 或 `.\install.ps1 -Uninstall`。

## 接入 ACP 客户端

在客户端添加使用 stdio 的 ACP Agent。启动程序填写可执行文件的绝对路径。参数留空时使用 Manus 云端沙箱。任务使用 Manus 端的工具，`mcpServers` 请传空列表。传入非空列表会收到 ACP 参数错误。

在适配器启动环境中设置 `MANUS_API_KEY`，也可以用 `MANUS_API_KEY_FILE` 指定本机密钥文件的绝对路径，后者优先。密钥文件只放一行密钥，保存在工作区外，仅允许本人读写。可以用同一份凭据在终端运行可执行文件并传入 `--account` 来验证密钥。[Manus API 鉴权说明](https://open.manus.ai/docs/v2/authentication)

适配器通过 stdio 收发以换行分隔的 ACP JSON。发送第一条消息时创建 Manus 任务，可能消耗积分。后续消息继续同一个任务。适配器轮询 Manus 事件，通过 `session/update` 发送回复、计划、工具调用和产物链接。[Manus 任务生命周期](https://open.manus.ai/docs/v2/task-lifecycle)

`tool_call` 更新中的 `title` 用于显示，Manus 工具名保存在 `_meta["io.github.fanlv.manus-acp/toolName"]`。

## 选择执行位置

适配器由 ACP 客户端启动。Manus 默认在云端沙箱运行任务，也可以使用云电脑或 Desktop。向云端沙箱传文件请使用附件。

支持 ACP `configOptions` 的客户端可以显示「执行设备」选项（`execution_device`，类别为 `mode`）。发送首条消息前，可选沙箱、在线云电脑或在线 Desktop 的已授权目录。任务创建前会再次核验设备与目录。

使用 `--device-id` 可以固定目标并隐藏选择器。使用 `--discover-devices=false` 可以关闭设备查询。Go 嵌入方可设置 `Config.DiscoverDevices` 开启此选项。

在已配置凭据的终端运行以下命令，查看 [Manus 设备列表](https://open.manus.ai/docs/v2/device.list)。

```sh
"$HOME/.local/bin/manus-acp" --list-devices
```

选择 `state` 为 `online` 的设备，在 ACP Agent 的启动参数中分别填写选项与值。

| 目标 | 参数 |
| --- | --- |
| 临时云端沙箱 | 留空 |
| 持久化云电脑 | `--device-id <云电脑 ID>` |
| 电脑上的 Manus Desktop | `--device-id <设备 ID> --working-directory <已授权目录>` |
| Desktop 独立 Git 工作树 | 在上一行基础上加 `--worktree`，授权目录须为 Git 仓库根目录 |

Desktop 需要在目标电脑上允许这把 API Key，并添加项目目录。目录要与 `folders[].path` 完全一致。省略 `--working-directory` 时，Desktop 使用 ACP 工作目录，云电脑使用其默认工作区。设备离线或 Desktop 目录不匹配时会报错。切换设备、项目或工作目录时请新建会话。详见 [Manus 创建任务](https://open.manus.im/docs/v2/task.create)。

## 账号与积分

在终端配置 `MANUS_API_KEY` 或 `--api-key-file` 后即可查询账号和积分。以下 `manus-acp` 可用可执行文件的绝对路径替换。

```sh
manus-acp --account
manus-acp --usage
manus-acp --usage-history --limit 20
manus-acp --usage-history --limit 20 --cursor '<next_cursor>'
```

这些命令只读查询，输出 JSON 后退出。[账号信息](https://open.manus.ai/docs/v2/user.me) 包含用户 ID 和接口提供的个人资料。[可用积分](https://open.manus.ai/docs/v2/usage.availableCredits) 以 `total_credits` 为准。[积分明细](https://open.manus.ai/docs/v2/usage.list) 按时间倒序返回，负数表示消耗，正数表示返还或发放。每页 1–100 条，默认 20 条。`has_more` 为真时，用 `next_cursor` 继续查询。明细时间为 Unix 秒。

[任务详情](https://open.manus.ai/docs/v2/task.detail) 返回 `credit_usage` 时，适配器通过 ACP `usage_update.cost` 报告累计积分。用量通知和最终响应的 `_meta["io.github.fanlv.manus-acp/usage"]` 包含任务 ID、累计值和可算出的本轮变化。仅同步进度或缺少上轮基线时只显示累计值。接口未提供积分时留空。积分按各接口原值展示，不换算为现金。Manus 未提供 Token 计数，适配器将必填计数设为 0，并标记 `tokensAvailable: false`。

## 项目与 ACP 扩展

用 `--project-id` 或 `MANUS_PROJECT_ID` 指定 Manus 项目，可以使用该项目的指令和资料。后续消息沿用任务所属的项目。

ACP 客户端可调用 `_manus/projects` 获取项目列表，返回格式为 `{"projects":[{"id":"…","name":"…"}]}`。适配器在 `initialize` 响应的 `agentCapabilities.promptCapabilities._meta` 中声明任务扩展。要使用该扩展，可在 `session/prompt` 参数中传入以下 `_meta`。

```json
{
  "io.github.fanlv.manus-acp/task": {
    "projectId": "example-project-id",
    "outputs": ["report"]
  }
}
```

首条消息可用 `projectId` 覆盖默认项目。`outputs` 中的字段名须非空且不重复。响应中同名的 `_meta` 键会返回这些字段，值均为字符串。提取失败或结果字段不符时，本轮请求会报错。轮询中断后，可带上相同的 `outputs` 发送 `/manus sync` 取回结果。[Manus 结构化输出](https://open.manus.ai/docs/v2/structured-output)

实现 `_manus/confirm` 的客户端可在任务扩展中设置 `interactive: true`，接收含 `sessionId`、`url` 和 `kind` 的反向请求。`question` 可带 `description`、`options` 和 `multiple`。`terminalExecute` 和 `apiHighCreditNotice` 带有 `command`，也可能带 `directory`。遇到 `external` 时，使用 `url` 引导用户到 Manus。回答问题时返回 `{"action":"answer","text":"…"}`。核对命令或积分操作后返回 `{"action":"accept"}` 或 `{"action":"reject"}`。在 Manus 处理后可返回 `{"action":"sync"}` 刷新进度。

## 对话、授权与恢复

- `session/list` 通过 `task.list?sort=last_activity` 和 ACP 分页导入 API Key 可见的任务，包括网页、Desktop 和已归档任务，不包含已删除或无权访问的任务。保留已有本地 ACP ID 和回放游标。导入任务归属 `--working-directory`，未设置时使用首次列出它的客户端工作目录；不会同步文件或改变 Manus 原有执行环境。打开任务时才回放正文，列表和加载不会发送提示词或创建付费任务。

- 支持 `standard`、`lite`、`max` 和 `flex`。选择 Max 后可选 `medium`、`high`、`extra`、`ultra` 四档思考等级。Flex 需要在 Manus 中提前配置。
- 在普通对话中，直接回复 Manus 的提问。遇到终端命令时先核对命令和目录，再单独发送 `/manus approve <事件 ID>` 以批准本次操作。其他待确认动作可以打开消息中的 Manus 链接处理，然后单独发送 `/manus sync` 更新进度。直接发送普通指令会跳过待确认动作。
- 在客户端停止当前轮次会调用 `task.stop`。之后仍可续聊。轮询中断时，发送 `/manus sync` 恢复进度，不会重复提交提示词。如果创建任务超时且未取得任务 ID，请先在 Manus 查看是否已创建。
- 续聊收到回复却缺少结束事件时，适配器会等待连续 3 次轮询没有新事件，再用 `task.detail` 连续两次确认任务已结束。如果连续 5 次查到的状态都早于本轮回复，适配器会保留进度并提示发送 `/manus sync`。
- `session/resume` 恢复上下文，`session/load` 还会从 Manus 回放历史。默认在 `~/.manus-acp/sessions` 保存任务和事件 ID、目录、配置、状态、待确认的回复时间及最近一次任务累计积分，不存储密钥或对话正文。不同 Manus 账号请分开设置状态目录。

## 附件

适配器接收内联图片、音频和嵌入式资源，单个附件上限为 20 MiB。客户端也可以用 `resource_link` 发送 HTTPS 链接。CLI 的单条 ACP 消息上限为 64 MiB，包含 base64 编码和 JSON 的开销。[ACP 消息内容](https://agentclientprotocol.com/protocol/v1/content)

启用本地 `file://` 引用时，用 `--file-link-root` 或 `MANUS_FILE_LINK_ROOT` 指定适配器所在机器上的附件目录绝对路径。该配置优先于允许读取会话工作目录的 `--allow-file-links`。适配器读取 `resource_link` 明确引用的普通文件，上传后把文件 ID 随消息发送。Desktop 任务使用相同的上传流程。[Manus 文件上传](https://open.manus.ai/docs/v2/file.upload)

适配器通过 HTTPS `resource_link` 向客户端发送生成的文件。Manus 下载链接可能过期。

## 目录结构

| 路径 | 职责 |
| --- | --- |
| 根包 | Go 对外接口、ACP 请求入口、模型与设备选择 |
| [cmd/manus-acp](cmd/manus-acp) | 命令行参数、账号查询和 stdio 启动 |
| [internal/turn](internal/turn) | 提交消息、轮询、历史回放、交互确认、结构化结果和积分 |
| [internal/session](internal/session) | 会话状态、文件锁和原子保存 |
| [internal/content](internal/content) | ACP 与 Manus 消息转换、附件处理 |
| [internal/manus](internal/manus) | Manus API v2 HTTP 客户端和响应类型 |
| [integration](integration) | ACP 对话、可执行文件端到端测试和可选的真实接口测试 |
| [scripts](scripts) | 安装脚本、发布构建和离线安装测试 |

## 配置与开发

命令行参数优先于对应环境变量。使用 `"$HOME/.local/bin/manus-acp" --help` 查看参数。使用 Go 1.25 或更高版本时，在仓库根目录执行 `go build -trimpath -o bin/manus-acp ./cmd/manus-acp` 即可从源码构建。

Go 接入使用 [eino-contrib/acp](https://github.com/eino-contrib/acp)。每条连接创建一个 Agent，在启动前调用 `SetClientConnection` 绑定消息推送和交互确认。参见 [Go 嵌入示例](README.md#use-from-go)、[完整配置](README.md#configuration)和[发布流程](README.md#build-and-release)。

```sh
go test -race ./...
go vet ./...
```

默认使用本地模拟服务，无需密钥。联系真实接口前可先单独运行 `go test -count=1 -run '^TestBinaryE2E$' ./integration`。它会编译并启动适配器，在两轮对话之间重启进程。

要验证真实接口，先在环境中设置 `MANUS_API_KEY`，再运行下面的命令。**每次执行会在 Manus 新建一个 Lite 云端沙箱任务，可能消耗积分。** 测试使用官方 API，忽略已配置的项目和设备，依次检查合成文件上传、结构化结果、跨进程续聊、产物链接和同步去重。完整范围见[接口与字段核对表](docs/api-check.md)。

```sh
MANUS_ACP_LIVE_TEST=1 go test -count=1 -run '^TestLiveManusE2E$' ./integration
```
