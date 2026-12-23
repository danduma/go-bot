# 插件事件触发后台工作

后台个人 Agent 沿用通用 system 组装、基础上下文和 AgentLoop，通过后台推进工具安排后续工作、通过 send_to_main 联系主会话，并正常结束。插件事件输入仅接入 GitHub PR 和 Gmail 上游已有的原生事件接收能力。其他插件不变，不增加自建业务轮询、通用 webhook 或事件重启补偿。

## 输入与调度

- 用户交流继续使用 10 分钟稳定窗口和 30 分钟变化触发间隔；AI 自选时间、初始化及恢复规则保持独立。
- 插件调用 `ctx.host.proactive.notify({type, occurredAt?, data})`。data 是事实对象，整个输入最多 32 KiB，不需要 AI 生成 summary。
- Host 从启用的实例绑定补充 `source.kind=plugin`、pluginId、instanceId 和 receivedAt，插件不能自行填写来源、账号或目标会话。
- 插件事件不经过交流窗口或原变化触发间隔。后台空闲时立即获得运行机会；忙碌时留给后续轮次，同一后台 Agent 串行执行。
- 当前运行期最多接纳 64 个待处理事件，使用普通后台 next-turn inbox 接纳，再作为 `user/message` 进入上下文。这个消息角色与 runtime-context 相同，但来源和语义不同：插件是一次事件，runtime-context 是当前背景快照。
- 接纳返回 accepted，不代表后台工作或用户投递已完成；disabled、not-ready、queue-full 返回明确原因，不隐式开启服务。

运行时仍收集账号记忆、最近七天的有界交流摘录、最多二十个定时任务、主会话状态、后台历史和当前推进安排，以及可用工具/Skills/授权入口。插件来源也写进模型可见的结构化文本。外部事实不能授予新权限；后台按需推进工作、维护相关内容，并通过 send_to_main 联系主会话。

## 插件范围

业务实现位于相邻 kami-plugins 仓库，不随本次修改其他插件。

GitHub 注册 `pull_request_events` 工具，支持 watch/unwatch/list，针对明确的 github.com PR URL 运行 `gh event listen --follow`，覆盖上游支持的评审、状态、head、冲突和检查完成事件。每个插件激活期最多二十个监听；上游事件 ID 在运行期去重。未接入全账号通知、Issue 或其他事件；不做轮询替代。停用或断开账号会结束监听。

Google Workspace 新增独立的 Gmail notifications 授权入口。用户通过原生 OAuth 授予 Gmail modify 与 Pub/Sub 权限；插件从桌面客户端 JSON 读取项目，自动创建专用 topic、Pull subscription，通过原生初始化授予 Gmail 发布权限，无需手填资源名称；普通账号连接默认 scopes 不扩大。原生 `gws gmail +watch` 需要 Gmail modify，即使事件只提取元数据。使用原生 `+watch --project --once` 创建资源，解析并保存资源引用，调用原生 Gmail watch 后启动 `+watch --subscription --msg-format metadata`。后台仅接收 INBOX 新邮件的 ID、线程、选定邮件头和有界 snippet。Gmail watch 定时续期不属于业务轮询。断开 Gmail notifications 会停止邮箱 watch 并保留账号；断开账号会停止本地接收。Calendar、Drive 等不接通知。

启用前需要部署支持对应命令的 gh/gws，以及具有权限的实际账号。测试使用隔离 CLI 和模型服务覆盖接纳、事件映射、进程退出、取消、去重及调度，不把模拟验证称作真实云端账号验收。
