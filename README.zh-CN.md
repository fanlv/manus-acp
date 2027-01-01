# manus-acp

[English](README.md)

用 Sophia 或其他支持 [ACP](https://agentclientprotocol.com/) 的客户端操作 [Manus API v2](https://open.manus.im/docs/v2/introduction)。这个非官方适配器用 Go 编写，通过标准输入输出与客户端通信。每个 ACP 会话对应一个 Manus 任务。

## 在 Sophia 中使用

1. 打开 [Sophia](https://github.com/fanlv/sophia) 的「设置 → AI 提供商 → AI 提供商账户」，选择执行环境，找到 **Manus** 并点击「安装」。如果已通过终端安装，可以直接展开 Manus。
2. 在「账号信息」中输入 [Manus API Key](https://open.manus.ai/docs/v2/authentication)，点击「保存」。通过「⋯ → 检查可用性」可以验证 ACP 连接。这个检查不会创建 Manus 任务，也不会验证密钥余额。
3. 新建对话，选择 Manus。默认在云端沙箱执行。发送首条消息时会创建任务，可能消耗积分。

有新版本时点击「升级」。卸载时在同一执行环境点「Manus → ⋯ → 卸载」，核对路径后确认。程序卸载后仍可在「账号信息」里单独删除密钥。

内置 Manus 需要包含 [Manus 接入改动](https://github.com/fanlv/sophia/commit/588a4511ec49b2efafe4410f62c3009b1a74c73e) 的 Sophia 后端。远端执行环境还需要 `sophia-daemon-v0.2.2` 或更高版本。如果 GitHub 下载超时，可以先在配置好代理的终端安装，再到「设置 → AI 提供商 → 环境变量」为 Manus 启用 `https_proxy`，供后续检查版本和升级使用。

## 在终端安装或升级

在启动适配器的机器上运行。支持 Apple Silicon 和 Intel Mac，以及 ARM64 和 x86-64 Linux。安装脚本会校验 SHA-256 和版本，再替换当前用户的可执行文件。无需 sudo，也不会修改 shell 配置。

```sh
curl -fsSL https://github.com/fanlv/manus-acp/releases/latest/download/install.sh | sh
"$HOME/.local/bin/manus-acp" --version
```

指定版本时，下载 [install.sh](https://github.com/fanlv/manus-acp/releases/latest/download/install.sh) 后运行 `sh install.sh --version 0.1.0`。卸载可运行 `sh install.sh --uninstall`，或直接执行下面的离线命令。两种方式都会保留 `~/.manus-acp/sessions` 和凭据。

```sh
rm -f "$HOME/.local/bin/manus-acp"
```

### 旧版 Sophia 手动接入

进入「设置 → AI 提供商」，添加自定义 ACP 提供商。

| 设置 | 建议填写 |
| --- | --- |
| 名称 | `Manus` |
| 启动程序 | `echo "$HOME/.local/bin/manus-acp"` 输出的绝对路径 |
| 参数 | 使用默认云端沙箱时留空 |
| 环境变量 | 设置 `MANUS_API_KEY_FILE`，值为存放 [Manus API Key](https://open.manus.ai/docs/v2/authentication) 的文件绝对路径。也可以直接设置 `MANUS_API_KEY` |

密钥文件只放一行密钥，保存在工作区外，仅允许本人读写。优先级从高到低为密钥文件、环境变量中的密钥、Sophia 账号中保存的密钥。远端执行环境需要能找到对应的程序和密钥文件。

模型列表由本机生成。配置密钥后，适配器还会只读查询设备。发送第一条消息时才创建 Manus 任务，可能消耗积分。此后在同一会话中继续发送消息即可续聊。客户端会按事件显示回复、计划、工具调用和产物链接。输出速度取决于 Manus 事件和轮询间隔。

## 选择执行位置

Sophia 的执行环境决定在哪里启动适配器。Manus 的执行位置决定任务使用哪台机器上的文件和工具。默认使用云端沙箱，本机项目目录不会自动同步到沙箱。

新建对话时，打开模型配置里的「Manus 执行设备」。可选沙箱、在线云电脑或在线 Desktop 的已授权目录。适配器使用 ACP `configOptions` 的 `execution_device` 选项，类别为 `mode`。任务创建前会再次核验设备与目录。设备离线或目录未授权时提交失败。切换设备需新建会话。

使用 `--device-id` 可以固定目标并隐藏选择器。使用 `--discover-devices=false` 可以关闭设备查询。Go 嵌入方可设置 `Config.DiscoverDevices` 开启此选项。

在已配置凭据的终端运行以下命令，查看 [Manus 设备列表](https://open.manus.ai/docs/v2/device.list)。

```sh
"$HOME/.local/bin/manus-acp" --list-devices
```

选择 `state` 为 `online` 的设备，在 Sophia 的启动参数中分别填写选项与值。

| 目标 | 参数 |
| --- | --- |
| 临时云端沙箱 | 留空 |
| 持久化云电脑 | `--device-id <云电脑 ID>` |
| 电脑上的 Manus Desktop | `--device-id <设备 ID> --working-directory <已授权目录>` |
| Desktop 独立 Git 工作树 | 在上一行基础上加 `--worktree`，授权目录须为 Git 仓库根目录 |

Desktop 需要在目标电脑上允许这把 API Key，并添加项目目录。目录要与 `folders[].path` 完全一致。省略 `--working-directory` 时，Desktop 使用 ACP 工作目录，云电脑使用其默认工作区。设备离线或 Desktop 目录不匹配时会报错。切换设备、项目或工作目录时请新建会话。详见 [Manus 创建任务](https://open.manus.im/docs/v2/task.create)。

## 账号与积分

在 Sophia 中进入「设置 → AI 提供商 → Manus API Key」，点击「刷新用量」，查看当前账号、可用积分和最近十条积分变动。查询使用所选执行环境的凭据。在终端单独运行时，请配置 `MANUS_API_KEY` 或 `--api-key-file`。

```sh
manus-acp --account
manus-acp --usage
manus-acp --usage-history --limit 20
manus-acp --usage-history --limit 20 --cursor '<next_cursor>'
```

这些命令只读查询，输出 JSON 后退出。[账号信息](https://open.manus.ai/docs/v2/user.me) 包含用户 ID 和接口提供的个人资料。[可用积分](https://open.manus.ai/docs/v2/usage.availableCredits) 以 `total_credits` 为准。[积分明细](https://open.manus.ai/docs/v2/usage.list) 按时间倒序返回，负数表示消耗，正数表示返还或发放。每页 1–100 条，默认 20 条。`has_more` 为真时，用 `next_cursor` 继续查询。明细时间为 Unix 秒。

[任务详情](https://open.manus.ai/docs/v2/task.detail) 返回 `credit_usage` 时，适配器通过 ACP `usage_update.cost` 报告累计积分。用量通知和最终响应的 `_meta["io.github.fanlv.manus-acp/usage"]` 包含任务 ID、累计值和可算出的本轮变化。仅同步进度或缺少上轮基线时只显示累计值。接口未提供积分时留空。积分按各接口原值展示，不换算为现金。Manus 未提供 Token 计数，适配器将必填计数设为 0，并标记 `tokensAvailable: false`。

## 在 Sophia 中使用项目和工作流

更新 Sophia 和执行环境中的适配器后，在 Agent 设置中选择「Manus 项目」，即可复用该项目的资料和指令。加载项目列表不会创建任务。修改绑定只影响新建的任务。选择「使用适配器默认设置」时，沿用适配器的 `--project-id` 配置。

聊天中展开「执行计划」可以查看当前步骤及已完成事项。提问卡片支持单选、多选和文字补充。终端命令和高积分操作会展示实际命令及可用的工作目录，请核对后决定是否仅允许本次操作。Manus 的高积分提醒没有提供预计积分数。其他操作可在 Manus 中处理，再回到卡片点击刷新。

Graph 的 Prompt 节点可直接声明输出变量，例如 `report`。Sophia 会通过 Manus [结构化输出](https://open.manus.ai/docs/v2/structured-output) 为每个变量提取必填字符串。下游节点通过 `{{report}}` 引用。提取失败时节点报错，接口返回的默认值不会传给下游。

## 对话、授权与恢复

- 支持 `standard`、`lite`、`max` 和 `flex`。选择 Max 后可选 `medium`、`high`、`extra`、`ultra` 四档思考等级。Flex 需要在 Manus 中提前配置。
- 未支持交互卡片的客户端可在 Manus 提问时直接回复。需要执行敏感终端命令时，请核对命令和目录。确认后单独发送 `/manus approve <事件 ID>`，只批准这一次。适配器不会调用 Sophia 的自动授权逻辑。
- 未支持交互卡片时，其他待确认动作可在回复中的 Manus 链接处理，处理完单独发送 `/manus sync` 取回进度。直接发送普通指令会跳过待确认动作。
- 在客户端停止当前轮次会调用 `task.stop`。之后仍可续聊。轮询中断时，发送 `/manus sync` 恢复进度，不会重复提交提示词。如果创建任务超时且未取得任务 ID，请先在 Manus 查看是否已创建。
- `session/resume` 恢复上下文，`session/load` 还会从 Manus 回放历史。默认在 `~/.manus-acp/sessions` 保存任务和事件 ID、目录、配置、状态及最近一次任务累计积分，不存储密钥或对话正文。不同 Manus 账号请分开设置状态目录。

## 附件

在支持 [ACP 文件引用](https://agentclientprotocol.com/protocol/v1/content) 的 Sophia 版本中，直接在消息里添加文件或图片即可。Sophia 通过 `resource_link` 传递本轮附件，并把适配器的读取范围限制在上传目录。选择远端执行环境时，支持该功能的 Sophia daemon 会先把文件放到执行机器的附件目录。

适配器通过 [Manus 文件接口](https://open.manus.ai/docs/v2/file.upload) 上传附件，再用文件 ID 创建或继续任务。选择 Desktop 时，附件也会上传到 Manus。无需公开 Sophia 的下载地址。在正文中输入路径不会触发适配器上传。

任务产物通过 HTTPS `resource_link` 返回。Sophia 把产物保存到服务器上的对应会话目录，远端任务也一样。自动保存上限为单文件 64 MiB、每轮合计 256 MiB。保存失败时保留可能过期的 Manus 临时下载链接。

如果适配器或远端 daemon 不支持指定附件目录，Sophia 会改用 ACP 内嵌资源，单文件上限 20 MiB，每轮合计上限 40 MiB。发送更大的附件需要升级适配器和相应的 daemon。

其他 ACP 客户端可以发送内联图片、音频、嵌入式资源和 HTTPS 链接。默认关闭本地 `file://` 链接。用 `--file-link-root` 或 `MANUS_FILE_LINK_ROOT` 指定绝对目录后，只允许读取该目录内的普通文件。该配置优先于允许读取会话工作目录的 `--allow-file-links`。

## 配置与开发

命令行参数优先于对应环境变量。使用 `"$HOME/.local/bin/manus-acp" --help` 查看参数。使用 Go 1.25 或更高版本时，在仓库根目录执行 `go build -trimpath -o bin/manus-acp ./cmd/manus-acp` 即可从源码构建。完整配置、Go 嵌入示例和发布流程见 [英文说明](README.md#configuration)。

```sh
go test -race ./...
go vet ./...
```

测试使用本地模拟 Manus 服务和实际 ACP 协议，不需要密钥，也不会消耗积分。
