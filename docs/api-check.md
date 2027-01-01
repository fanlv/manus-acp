# Manus API v2 接口与字段核对表

核对范围为 `manus-acp` 调用的 13 个 [Manus API v2](https://open.manus.ai/docs/v2/openapi_v2.json) 接口和一次预签名 PUT。表中只列适配器读写的字段。实测覆盖列说明实际走过的路径，未出现的可选字段通过规范和本地样例核对。

## 请求与响应

API 请求使用 `x-manus-api-key`，POST 发送 JSON。公共响应读取 `ok` 和 `request_id`，失败时读取 `error.code` 和 `error.message`。分页响应读取 `has_more` 和 `next_cursor`。预签名上传单独发出，禁止携带 API 密钥。

| 接口 | 请求字段 | 响应字段 | 实测覆盖 |
| --- | --- | --- | --- |
| GET `user.me` | 无 | `user_id`, `name`, `email`, `avatar_url` | 账号查询，头像可省略 |
| GET `usage.availableCredits` | 无 | `total_credits`, `free_credits`, `periodic_credits`, `addon_credits`, `pro_monthly_credits`, `event_credits`, `refresh_credits`, `max_refresh_credits`, `next_refresh_time`, `refresh_interval`, `current_period_end` | 查询余额，部分额度与刷新字段仅在本地样例出现 |
| GET `usage.list` | `limit`, `cursor` | 分页，`data[]` 中的 `task_id`, `title`, `credits`, `created_at`, `type`, `collaborate_infos[].{user_id,user_name,credits}` | 两页记录和协作者，CLI 输出整数时间 |
| GET `device.list` | `limit`, `cursor` | 分页，`data[]` 中的 `device_id`, `name`, `kind`, `state`, `folders[].path` | 分页查询。绑定设备和工作目录用本地模拟 |
| GET `project.list` | 无 | `data[].{id,name}` | Sophia ACP 扩展列出项目，项目绑定用本地模拟 |
| POST `file.upload` | `filename` | `file.id`, `upload_url` | 合成文本文件 |
| PUT 预签名地址 | 文件原始字节，`Content-Length` | 检查 2xx | 实际上传 7 字节，校验上传结果 |
| GET `file.detail` | `file_id` | `file.status`, `file.error_message` | 实际收到 `uploaded`，错误分支用本地模拟 |
| POST `task.create` | `message.content[]`, `agent_profile`, `project_id`, `interactive_mode`, `async_title`, `structured_output_schema`, `execution_environment.{device_id,working_directory,worktree}` | `task_id` | Lite 云端沙箱，附件和结构化输出 |
| POST `task.sendMessage` | `task_id`, `message.content[]`, `agent_profile`, `structured_output_schema` | `status` | 续聊收到 `delivered`。待审核、缺失和未知状态用本地模拟 |
| GET `task.detail` | `task_id` | `task.{status,has_running_background_jobs,credit_usage,updated_at,last_activity_at}` | 运行、完成和可选积分缺省，后台作业用本地模拟 |
| GET `task.listMessages` | `task_id`, `order`, `limit`, `verbose`, `start_event_id` 或 `cursor` | 分页，`messages[]` 见下表 | 升序、按 ID 定位、翻页、历史加载和同步去重 |
| POST `task.stop` | `task_id` | 公共响应 | 已完成的测试任务返回成功，运行中取消用本地模拟 |
| POST `task.confirmAction` | `task_id`, `event_id`, `input` | `confirmed` | 对测试任务的不存在事件提交拒绝，返回 HTTP 404。有效审批仅本地模拟 |

## 消息与事件

- 发送的每个内容块带 `type`。文本用 `text`。文件用 `file_id`、`file_url` 或 `file_data` 之一，并按来源附加 `filename`、`mime_type`。内嵌音频用 `voice`。真实上传覆盖 `file_id`，内嵌内容和外部 URL 用本地样例验证。
- [结构化输出](https://open.manus.ai/docs/v2/structured-output)使用对象模式，`properties` 中每个字段为字符串，全部放入 `required`，`additionalProperties` 为 `false`。
- [确认事件](https://open.manus.ai/docs/v2/task-lifecycle/confirmation-events)中，单次终端批准用 `input.accept=true`，跳过终端命令用普通消息。高积分操作用 `input.action` 的 `accept` 或 `reject`。提问通过 `task.sendMessage` 回答。

| 事件 | 读取的字段 |
| --- | --- |
| 所有事件 | `id`, `type`, `timestamp`。按 ID 去重，忽略未支持事件的内容 |
| `user_message` 和 `assistant_message` | `content`, `attachments[].{filename,content_type,url,path}` |
| 仅 `assistant_message` | `delivery_kind`, `question_expectation.{options,selection_mode}` |
| `status_update` | `agent_status`, `status_detail.{waiting_for_event_id,waiting_for_event_type,waiting_description}` |
| `error_message` | `error_type`, `content` |
| `tool_used` | `tool`, `action_id`, `status`, `brief`, `description`, `message.action`, `params`。仅终端审批读取 `params.command` 和 `params.cwd` |
| `plan_update` | `steps[].{title,status}` |
| `structured_output_result` | `success`, `value`, `error` |
| `user_stop` | 仅用事件类型判断取消 |

## 时间字段

实测下列字段在规范中为整数，线上返回过十进制字符串。保留原单位，兼容两种表示。缺省或 `null` 表示未知时间，小数、非数字和超出 int64 范围的值报错。

| 字段 | 处理 |
| --- | --- |
| `task.listMessages.messages[].timestamp` | 毫秒，仅在与任务快照比较时换算为秒 |
| `task.detail.task.updated_at`, `task.detail.task.last_activity_at` | 秒 |
| `usage.list.data[].created_at` | 保持服务端单位，CLI 输出整数供 Sophia 解码 |
| `project.list.data[].created_at`, `task.detail.task.created_at`, `task.listMessages.messages[].plan_update.steps[].started_at` | 当前不读取 |

## 复测

默认执行 `go test -race ./...`。其中 `TestBinaryE2E` 使用本地 HTTP 服务和真实适配器进程。按[开发说明](../README.zh-CN.md#配置与开发)单独运行 `TestLiveManusE2E` 可验证真实云端沙箱，可能消耗积分。它检查回传的 ACP 文件链接，未下载产物。Sophia 后端 ACP 客户端的联调单独进行，仓库测试无需安装 Sophia。
