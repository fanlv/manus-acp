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

模型探测在本机完成。发送第一条消息时才创建 Manus 任务，可能消耗积分。此后在同一会话中继续发送消息即可续聊。客户端会按事件显示回复、计划、工具调用和产物链接。输出速度取决于 Manus 事件和轮询间隔。

## 选择执行位置

Sophia 的执行环境决定在哪里启动适配器。Manus 的执行位置决定任务使用哪台机器上的文件和工具。默认使用云端沙箱，本机项目目录不会自动同步到沙箱。

需要指定设备时，在已配置凭据的终端运行以下命令，查看 [Manus 设备列表](https://open.manus.ai/docs/v2/device.list)。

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

## 对话、授权与恢复

- 支持 `standard`、`lite`、`max` 和 `flex`。选择 Max 后可选 `medium`、`high`、`extra`、`ultra` 四档思考等级。Flex 需要在 Manus 中提前配置。
- Manus 提问时直接回复。需要执行敏感终端命令时，请核对命令和目录。确认后单独发送 `/manus approve <事件 ID>`，只批准这一次。适配器不会调用 Sophia 的自动授权逻辑。
- 其他待确认动作可在回复中的 Manus 链接处理，处理完单独发送 `/manus sync` 取回进度。直接发送普通指令会跳过待确认动作。
- 在客户端停止当前轮次会调用 `task.stop`。之后仍可续聊。轮询中断时，发送 `/manus sync` 恢复进度，不会重复提交提示词。如果创建任务超时且未取得任务 ID，请先在 Manus 查看是否已创建。
- `session/resume` 恢复上下文，`session/load` 还会从 Manus 回放历史。默认在 `~/.manus-acp/sessions` 保存任务和事件 ID、目录、配置及状态，不存储密钥或对话正文。不同 Manus 账号请分开设置状态目录。

## 附件

支持 ACP 内联图片、音频、嵌入式资源和 HTTPS 资源链接。启用 `--allow-file-links` 后，还可以上传显式 `file://` 资源链接指向的工作目录内普通文件。纯文本中的路径不会触发读取或上传。Sophia 当前以文本发送提示词，访问项目文件时可选择已授权的 Desktop 目录。产物下载链接可能过期。

## 配置与开发

命令行参数优先于对应环境变量。使用 `"$HOME/.local/bin/manus-acp" --help` 查看参数。使用 Go 1.25 或更高版本时，在仓库根目录执行 `go build -trimpath -o bin/manus-acp ./cmd/manus-acp` 即可从源码构建。完整配置、Go 嵌入示例和发布流程见 [英文说明](README.md#configuration)。

```sh
go test -race ./...
go vet ./...
```

测试使用本地模拟 Manus 服务和实际 ACP 协议，不需要密钥，也不会消耗积分。
