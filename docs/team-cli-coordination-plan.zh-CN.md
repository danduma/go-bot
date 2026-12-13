# Team 完整设计：共享群聊、持久协调者与统一 CLI

本文说明当前 Team 实现、模块边界及验证方式。

本文汇总本轮讨论，统一定义协调者、通信协议、存储和客户端行为，不按产品阶段拆分。Team 按未上线新功能开发，不迁移旧 Team 数据；旧版预创建私聊、@所有人、无目标消息不执行等实现直接替换。本文记录实现协议和验证结果；不代表已发布到正式环境。

## 1. 核心模型

Team 有一份公开群聊记录、一名协调者和若干成员 Bot。协调者和每名成员都有独立、持续的执行会话。用户可以动态创建与某个 Bot 的私聊，每个私聊绑定自己的执行会话。

协调者属于 Team 应用层，复用现有 NativeRuntime、AgentLoop、会话持久化和专用 preset，不新增 Agent 框架。成员通过独立的 enginebridge 使用 Native Host 或未来其他引擎。Native Host 作为执行引擎，与未来 Codex、Claude Code 处于同一层级。

协调者和成员都可以用自己现有的 Shell 工具调用统一 CLI。CLI 只是访问 Team 服务的入口，消息存储、寻址、投递和事件通知仍由 Go TeamService 执行。无需再装配专门的 send_to_bot 模型工具。

对象关系固定如下：Team 拥有 Bot 定义和 Conversation；群聊拥有 Coordinator；每个 Bot 在每个 Conversation 中各有独立 Binding；Mail 有明确收发身份和 replyTo；Question 关联一封问题 Mail；Delivery/Run 只记录输入投递及引擎执行事实。

```text
Team T / 群聊 G
  Coordinator             → Native 会话 C
  Bot A 在 G 中           → A-G
  Bot B 在 G 中           → B-G
  用户创建的 A 私聊 D1    → A-D1
  用户创建的 A 私聊 D2    → A-D2
```

相同引擎类型不复用 Bot 会话；同一 Bot 的群聊和私聊不共享上下文。绑定按需创建，页面打开不重建绑定。协调者的业务归属在 Team，复用共享 Native 运行时代码不改变成员执行引擎的分层。

本文具体对接现有 Native Host，定义各引擎应满足的完整协议，不要求同时接入外部产品。恢复 Orca 的「提示说明 CLI → Agent 调用自己的 Shell → CLI 联系宿主 → 宿主路由消息」机制，不复制它的 Run/Task/Dispatch、DAG、任务完成命令或决策门系统。已有 Run 继续表示一次引擎执行尝试，不升级为协作任务实体。保留 ask 的问题、答案和等待机制；问题不是协作任务。

## 2. 公开群聊不等于协调者会话

| 数据 | 所属 | 用途 |
| --- | --- | --- |
| 公开群消息 | Team | 各端展示、历史读取、公开消息增量 |
| 内部信件 | Team | 协调者和成员之间的定向通信与关联 |
| 协调者执行上下文 | 现有 Native 运行时 | 推理、工具结果、压缩和持续执行 |
| 成员执行上下文 | 各执行引擎 | 各成员自己的完整执行历史 |

前端读取 Team 的公开记录，不能拿协调者原生 transcript 充当群历史。协调者执行时的工具、推理、收到的内部信件以及普通轮次结束文本，默认不写入公开群聊。

推荐公开输出规则：

1. 用户发到群里的消息总是公开保存。
2. 协调者通过 `team post` 明确公开进展、问题或答复；其引擎最终文本不自动公开，避免等待说明、内部处理结语混入群聊。
3. 成员的最终回复沿用现有投影，保存为该 Bot 的公开气泡；成员可用 `team post` 额外公开阶段发现。成员推理、工具输出不自动公开。
4. `team send` 始终是内部信件，不能仅因为发送者是协调者就成为群消息。
5. `team post` 只发布，不自动唤醒所有人。成员最终回复中的 @成员会触发接力，投递到对方原群内会话。CLI 联系与最终 @ 是两次独立意图，不因同轮联系过就抑制最终 @。

成员与协调者的公开输出策略不同，是 Team 的投影规则，不是引擎协议差异。向用户 ask 产生公开问题卡片及其引用；内部 ask 不因需要回答就自动成为公开消息。

## 3. 用户路由与按需私聊

| 操作 | 保存及投递 |
| --- | --- |
| 普通群消息 | 保存公开记录，只唤醒协调者 |
| @A 的群消息 | 保存公开记录，直接投递 A 的群内会话 |
| @A @B | 保存一条公开记录，分别投递两名成员 |
| 创建 Team、添加 Bot | 保存定义，不预创建私聊 |
| 用户新建与 A 的私聊 | 新建 direct Conversation，首次发送时创建独立底层绑定 |
| 打开已有私聊 | 继续原 Conversation 和原绑定 |
| 回答公开 ask 卡片 | 回答指定 questionId，保存公开回答并投递提问者 |

取消 @所有人。前端提交成员 ID，后端验证当前成员；显示名称不充当持久寻址键。同一个 Bot 可以有多个独立私聊。

输入框不解释无 @ 时的协调者路由。普通消息按后端默认逻辑处理；只有明确选中成员时显示收件人。

@A 的消息不先送协调者处理。对应成员的普通回复也不额外唤醒协调者总结；协调者下次执行可获得这些新增公开背景。A 若明确向协调者发信，则正常唤醒协调者。

同一私聊重新打开保留原 ID、消息和绑定，不因页面切换重建上下文。

## 4. CLI：通信命令与协作 Skill

CLI 由独立的 `cmd/go-bot` 编译，镜像安装为 `/usr/local/bin/go-bot`。Host 保持独立入口，二者通过本地 Socket 通信。CLI 解析独立于 AgentLoop。

| 命令 | 职责 | 是否启动 Agent |
| --- | --- | --- |
| `team members` | 返回当前 Team、群、自己的身份、协调者及最新成员名单 | 否 |
| `team send` | 主动向协调者或指定成员发信 | 是，通知指定收件人 |
| `team ask` | 创建有答案状态的问题，可等待或恢复等待 | 是，通知目标回答者 |
| `team reply` | 按消息 ID 回信；原消息为 ask 时记录答案 | 是，通知原发起者 |
| `team check` | 领取待处理新信，或等待新信 | 否，不自行创建执行 |
| `team inbox` | 只读查询自己的内部通信历史、回复及问题状态 | 否 |
| `team post` | 以当前身份发布公开群消息 | 否 |
| `team skills get team-collaboration [--reference name]` | 按需读取 Team 协作 Skill；无需连接、凭据或原生 Skill 工具 | 否 |

### 4.1 成员发现

```sh
go-bot team members --json
```

结果包含 teamId、conversationId、self、coordinator、members；成员包含稳定 ID、名称、title 和用户身份字符串，仅列当前有效成员；self 的身份已在说明正文给出，不在成员表重复。身份描述不能证明其实际工具能力。工具能力仍由引擎决定。

### 4.2 send：普通内部消息

```sh
go-bot team send --to bot:bot-a --text-file ./brief.txt --json
go-bot team send --to coordinator --text '现有接口有一项限制，请结合处理。' --json
```

`--to` 使用 `coordinator` 或 `bot:<稳定ID>`，发送者由真实会话身份确定。未知、歧义、失效成员明确报错。正文支持 text 或 text-file，二者互斥。

分工、补充要求、发现、普通提问、结果都是普通正文，不增加任务业务枚举。需要明确关联原消息时使用 reply；需要系统管理答案状态和等待时使用 ask。不根据正文问号自动判断 Question 状态。

返回 `id`、`to` 和 `delivery: queued` 等投递回执，含义是 Team 已保存并安排投递，不是模型已经阅读或完成。发送方无需阻塞等待对方回答。

### 4.3 ask：问题与答案状态

```sh
go-bot team ask --to coordinator --question '是否只需要覆盖 Web？' --json
go-bot team ask --to bot:bot-b --question '接口是否支持分页？' --json
go-bot team ask --to user --question '需要覆盖哪些平台？' --options 'Web,移动端,两者' --json
go-bot team ask --resume msg-question-1 --wait --timeout-ms 30000 --json
```

ask 创建一封问题信件和关联的 Question，questionId 使用原问题消息 ID。Question 保存 asker、recipient、question、可选 options、state、answerMessageId、来源及绑定 epoch。它不包含任务分解、执行目标状态或依赖图。

成员省略 --to 时默认 coordinator；协调者必须明确回答者，不能默认问自己。只有协调者可向 user 提出公开问题，成员需要用户决定时先问协调者。私聊的用户交互保持在私聊范围，不借群 CLI 进入群协作。

新问题默认立即返回 Question（`id` 为问题 ID，`state` 为 `pending`）。Agent 可以结束当前轮或继续处理其他消息，回答到达后由 Host 唤醒原会话。pending 不锁住整个 Team、其他成员或所有输入。

--wait 等待回答；--resume 继续等待已有问题，不重新发送。超时只返回 timedOut，问题仍 pending。等待期间有需要当前 Agent 处理的新信时，返回 pending/interruptedByMail，让模型先处理新信，避免两边互相阻塞等答复。

Question 状态为 pending、answered、cancelled。只允许指定回答者或合法用户界面回答，验证选项；首次有效回答在同一事务中保存答案和回信，再通知提问者。重复回答返回 already_answered，不再投递。参与者移除、提问者绑定重置或用户取消问题时记录 cancelled 和原因。超时不取消，普通执行轮次结束也不取消。

### 4.4 reply：关联原消息

```sh
go-bot team reply --id msg-question-1 --text '是，只覆盖 Web，请继续。' --json
go-bot team reply --id msg-brief-1 --text-file ./result.txt --json
```

服务端读取原消息、校验回答权限并确定收件人，保存真实作者和 replyTo。原消息是普通 send 时，reply 是普通回信，可以继续往返或分次报告；原消息是 ask 时，reply 走 Question 回答事务并更新 answered。

向用户的 ask 在群聊展示问题卡片。用户通过 Team API 回答，走相同 Question 服务，保存 user 作者的公开回答与内部投递，不伪造协调者或 Bot。卡片状态持久化并同步 Web、Desktop、Mobile。

普通群消息不会凭内容相似自动解决某个 pending 问题；用户通过卡片或带 questionId 的回答操作完成关联。成员最终文本也不能绕过 reply 直接将问题标记 answered。问题回答者执行失败时先通知提问者，问题不被伪造为已回答。

### 4.5 check 和 inbox：领取与查询

```sh
go-bot team check --json
go-bot team check --wait --timeout-ms 30000 --json
go-bot team check --peek --json
go-bot team inbox --after 12 --limit 20 --json
go-bot team inbox --id msg-question-1 --json
```

check 默认领取最早的待处理 FIFO 批次，领取及交付标记由服务端事务更新；--peek 只看不领；--wait 等新信或超时。每封信自带 ID、真实作者和关联信息，不要求模型猜测整批消息的父关系。

inbox 查询当前身份发出和收到的内部通信，包括原问题、回复与状态。不修改领取、投递覆盖或问题状态，不查询其他成员私有信件，也不承担公开群历史查询。

每个绑定明确选择接收协议：push 由适配器将完整消息送入执行上下文，push 信件自入队起就不被 check 再次领取。Native 已接入 push；check 只消费标记为 pending 的 pull 邮件。未来引擎适配器若采用 pull，需要提供相应通知及 pending 入队路径；当前未接入 Codex/Claude Code。两种接收方式不能竞争消费同一消息。inbox 在两者下都可只读查询。

check 响应断开可能导致消息交付不明，不能宣称模型已读，也不自动再执行；原信仍能从 inbox 查回。CLI 交付状态与引擎 accepted/applied 分开，不承诺跨进程到模型上下文的 exactly-once。

### 4.6 post：公开发言

```sh
go-bot team post --text-file ./answer.txt --reply-to public-msg-9 --json
```

作者由调用身份确定，不提供可伪造 author/botId。reply-to 只关联公开消息，不唤醒作者。公开序号和内部邮箱序号分别管理。

CLI 不提供 history；公开背景自动增量进入引擎，用户通过前端已有 API 查看公开历史。所有写命令支持 text/question 或相应 file 参数、JSON 输出、大小限制和安全错误。

不增加 assign-task、complete-task、report-result 等业务任务命令。Agent 发送后可自然结束当前轮，Host 收信唤醒；无需模型运行 sleep/空轮询脚本。ask 是明确保留的通信能力，不是 send 的语法别名。

## 5. CLI 如何连接同一个 Go Host

```text
Agent 的现有 Shell 工具
  → go-bot team 命令（子进程）
  → 当前 Host 的本地 IPC 入口
  → TeamService 的 Go 方法
  → 协调者运行时 / enginebridge / Team 文件存储
```

Go 模块之间继续直接调用，不绕 HTTP。CLI 是独立子进程，无法直接调用宿主内存中的 Go 方法，因此增加进程间入口：当前 Linux Host 容器内采用 Unix domain socket，承载有版本的 JSON 请求/响应，不让 Team 内部互调 HTTP。IPC 传输属于连接适配，业务协议不绑定具体操作系统。

CLI 不直接写 Team 日志，也不直接调用底层引擎。服务端持有已有 Team 文件锁并统一完成写入、校验、排队、发布和事件通知。

CLI 是 `cmd/go-bot` 编译出的独立可执行文件，镜像构建时与 Host 分别编译并安装到 `/usr/local/bin/go-bot` 和 `/usr/local/bin/host`。Host 不包含 Team CLI 分流，不创建软链接，不额外修改 PATH。`make build` 也分别生成 `bin/go-bot` 与 `bin/host`。

会话执行环境只提供 `GO_BOT_ID`。普通成员使用其全局唯一 Bot ID；协调者使用 `coordinator:<teamId>` 这一唯一标识，CLI 的目标地址仍写 `coordinator`。CLI 从该普通标识构造请求，Host 查找成员当前群聊绑定；不签发或验证 Token，也不维护凭证表。Bot ID 用于本地路由，成员是否存在、群聊是否可用和业务动作是否允许仍由 TeamService 检查。

Socket 默认地址为 `/root/harness/.dsh/team.sock`，CLI 和镜像内 Host 使用同一路径；自定义数据目录时可使用 `--socket <path>`，Team 在完整基础说明中提供该参数。没有 Socket 环境变量。调用形式保持 `go-bot team send --to coordinator --text '...'`，无需用户或模型补 Team、群聊和发信人的命令参数。

`SessionOptions.Environment` 是通用的进程设置，由 Native 适配器随会话元数据持久化。Host 装配执行器时读取本地元数据，供 Shell 继承；不会回调 Team 或修改 Host 进程的全局环境。基础说明仍是 Team 组织的一整份 `SessionContext.Text`。恢复前安装最新说明，环境设置随底层会话恢复，不再存在 Client/ConfigureClient/会话令牌注册表。私聊不注入群聊 Bot ID。

## 6. 消息流与会话持续

### 普通群消息触发协调

1. 用户消息写入公开日志。
2. Team 保存引用该公开消息的投递记录，唤醒原协调者会话。
3. 协调者通过 CLI 发信给 A、B；Team 分别投递各成员原群内会话。
4. 协调者可以 post 一条必要进展，然后结束当前轮。
5. A 通过 ask 提问或 reply 回信；Team 唤醒协调者。
6. 协调者继续同一会话，通过 reply 回答 A，或 send 向 B 补充信息。
7. 协调者通过 post 发布对用户的答复。其执行会话仍保留，等待下一条输入。

### 成员与成员直接通信

同群成员使用 send/ask 指定另一个 Bot、通过 reply 回答，仍由 Team 路由，仍进入对方的群内绑定。没有模型直连或共享上下文，也不是另一套 Agent 模式。

CLI 保留同群成员寻址能力；默认 preset/指引要求成员优先向协调者报告，需要同伴协助时按协调者安排联系。成员直连不会自动抄送协调者全部正文，不额外引入一个协作运行模式。

### 运行中收到消息

每个会话只运行一个驱动循环。执行中在引擎支持的边界接收新增消息；空闲时唤醒原会话。Native 复用已有 next-step/SteerMessage 和驱动 kick，不重写模型循环。其他引擎不支持运行中接收时排到下一轮，不能声称即时处理。

不同成员独立排队，某成员等待或投递未确认不阻塞其他成员。协调者当前轮结束也不结束、销毁成员会话。投递先持久化再通知，驱动启动或恢复时重新检查待处理输入，避免通知早于空闲状态而丢失唤醒。

### 内部回信与执行结束

规范要求成员明确通过 reply 回答内部信件，不能假设引擎最终文本天然就是某封信的答复。replyTo 保留真实作者和来源，不把 Bot 的报告改写成用户指令。任意一轮引擎最终文本不会自动把 pending 问题变为 answered。

引擎明确失败或阻塞时，Team 向原发起者通知实际执行故障，不伪造 Bot 回信或问题答案。正常执行结束不要求成员回信，也不因缺少 reply 而发送自动完成通知。成员自主决定是否使用 send/reply；ask 只有显式有效回答才变为 answered，正常结束而未回答则保持 pending。成员公开最终回复不单独唤醒协调者，由其后续输入通过公开消息增量读取。

系统投递回执、已读通知不交给模型再回复；preset 要求不发送感谢和确认收到的往返信件。最终回复的 @ 接力与执行中的 CLI 发信独立处理，先 CLI 联系过的成员仍会被最终 @ 唤醒。接力识别排除代码和引用，保留真实发起者与原群消息来源。

## 7. 消息协议与增量

内部信件包含以下来源与关联字段，Question 另保存可等待的问答状态：

```json
{
  "id": "msg-17",
  "conversationId": "group-1",
  "from": {"kind": "bot", "id": "bot-a", "name": "产品助手", "revision": "2"},
  "to": "coordinator",
  "kind": "message",
  "replyTo": "msg-12",
  "rootPublicMessageId": "public-msg-9",
  "text": "发现一个需要处理的产品限制。",
  "createdAt": "2026-12-11T08:00:00Z"
}
```

Team 归属由目录与服务端调用身份确定；from、归属和时间由服务端填写。kind 区分 message、question、reply、system 等通信结构，不引入业务任务枚举。Question 保存 asker、recipient、问题结构、pending/answered/cancelled、answerMessageId、来源与 epoch。根公开消息引用是溯源，不是 Task ID；用户直接私聊不借该字段进入群。关键背景随输入提供，不能只给模型无法读取的公开 ID。

公开用户消息保存一次，协调者投递记录通过 `triggers` 引用它。成员最终公开回复引用对应结果来源。同一绑定已接收、尚待应用的输入也预留其公开来源；后续边界输入不重复装入这部分背景，取消前序输入则释放预留。组装引擎输入时按 source ID 合并，同一正文不因「公开增量＋内部引用」再注入一次；不按正文相同与否猜测重复。

每个会话绑定分别维护公开历史覆盖、内部投递记录及 binding epoch。每次仅投递尚未 applied 的新增内容，执行上下文历史继续留在引擎。inbox 查询可重复读取内部通信，并不重新创建引擎输入或推进 applied。

只有公开内容参加群历史增量。内部信件只能投递收件人，不能混入其他成员的公共背景补齐。公开新消息本身不唤醒所有成员；协调者主动转达执行中需要的信息。每次输入按冻结边界补齐尚未覆盖的公开消息，执行期间新增内容留待下次输入，不清空下层历史。

投递结果不明继续沿用 unknown，不自动重发或假定失败。不要求 Host 接收幂等键、返回原执行或缓存原结果。CLI 发信先写入 Team；请求响应断开时不能通过自动重试再创建一封新信。技术性的来源合并和投递覆盖不改变这一约定。

## 8. 协调者 preset 和动态身份

固定 preset 只负责协调者的工具装配，提供 Shell 及必要普通能力，不强制给协调者复制所有成员能力。协调职责、CLI 用法、公开/内部区别、ask/reply 和等待规则统一由 Team 的完整会话说明提供。团队分派统一通过 CLI，原生 subagent 工具不代表 Team 成员。

Team 生成的会话说明提供 teamId、conversationId、self、coordinator、成员 ID、名称、title 和用户身份字符串，不携带引擎句柄或定义库 ID。保存相关信息后，Team 主动更新已有执行会话的完整说明，不重新选择已锁定的 preset，也不重新拼装整段执行历史。Host 不回调 Team 获取成员信息。

成员收到自己的身份、协调者地址、当前群和消息来源，以及 CLI 使用说明。成员身份仍是用户输入的字符串，不为每名成员创建固定 Host preset。身份说明不赋予不存在的工具或权限。

本次输入明确标注 user、coordinator、bot、system 的真实来源，区分当前消息与引用背景。动态成员表以当前版本为准，历史信件保留发送时名称和身份修订。协调者 preset 不自动启用跨个人会话的 memory/session_search；启用相关能力必须在存储和查询接口落实归属过滤，不能只靠提示词宣称私聊隔离。

## 9. 通用引擎边界

TeamService 不处理原生日志、工具调用 JSON 或外部进程协议。enginebridge 提供以下通用能力：

1. 输入投递时机及回执：支持普通排队或运行边界投递，查询 accepted/applied，并说明是否支持空闲唤醒。一个输入不等于一个新的独立模型轮次，next-step 的回执不能冒充新的模型轮次。
2. 通用进程环境：创建时通过 SessionOptions.Environment 提供环境设置。适配器按引擎机制持久化和装配，通用字段不识别 Team 或 Bot。
3. 基础说明配置：SessionContext.Text 承载上层已生成的整份说明，创建时随 SessionOptions.Context 提交，已有会话通过 UpdateContext 更新。ResumeConfigured 在恢复执行前安装最新完整说明。引擎不合并内容、不回调上层取新信息；更新说明不提交执行输入。

Native 适配器复用现有接收、SteerMessage、kick、preset/context 和执行器环境能力，增加必要的公开包装与会话局部连接装配；不能宣称当前 Submit 已能完成运行中投递。NativeLoop 的上下文、压缩、工具循环不改成 Team 专用逻辑。

协调者的 Native 运行时由 Host 组合入口创建并交给 Team，Team 只管理其业务绑定。成员通过 Registry 使用相应引擎。协调者 CLI 与成员 CLI 都接回同一个 TeamService，没有平行的一套编排服务。

独立 DeliveryRef 关联消息及 binding epoch，记录交付方式、时机、accepted/applied/unknown 和实际 ExecutionRef；运行中追加输入可以属于已有执行，不能要求每封消息都有独立最终输出。通用桥接类型保留来源但不依赖 Team 的 Mail 或 Question 类型。

各引擎需要能执行 CLI、连接宿主并保留调用者归属；引擎禁用 Shell 或环境不可达时明确不支持主动 CLI 通信，不能靠提示词假装接通。ask/Question 在 Team 中实现，不要求引擎提供原生提问工具。具体外部产品、远程传输或操作系统连接实现属于适配器，不进入 Team 业务协议。

## 10. 文件持久化与前端

公开消息只追加新记录，不在每次状态写入时重新比较历史正文；只检查新增消息的编号连续性。

沿用每个 Team 独立目录和 append-only journal，新增协调者绑定、内部信件、Question、邮箱顺序和投递记录等操作，不新增数据库或平行写入文件。Team 不创建 assets、附件暂存或产物目录；用户附件只保存原有附件模块返回的引用。

协调者和成员的执行历史仍由对应运行时按自身机制持久化。Team 业务日志保存句柄和归属，不重复复制完整执行上下文；协调者的 Harness 存储根按下文独立装配。Bot ID 为本地路由标识，不存在运行中的 CLI 凭证。

### 协调者事实文件的物理存储边界

协调者复用 Harness 的文件格式、读写和恢复代码，但装配独立的 NativeStorage/FileStore.Root，不使用个人 Host 会话的 `.dsh/sessions` 根目录。目标布局如下（projectKey 为现有 FileStore 根据工作目录生成的键）：

```text
.dsh/sessions/<projectKey>/<personalSessionId>/session.v4.jsonl
.dsh/teams/<teamId>/coordinator/sessions/<projectKey>/<coordinatorSessionId>/session.v4.jsonl
.dsh/teams/<teamId>/journal/...        # Team 业务事实，不是协调者执行日志
```

coordinator 由复用的 Harness 存储实现独占管理，TeamService 不读取或改写其执行事实，也不在业务日志重复保存工具和推理内容。物理位于 Team 文件夹内不改变存储实现的归属。

Host 组合入口为协调者建立专用存储及恢复连接，恢复时使用保存的协调者绑定和同一存储根；不能调用只搜索个人根目录的默认会话定位流程。单独调整工作目录或选择 preset 不会改变现有硬编码存储根，必须显式注入 Root。协调者若启用原生子 Agent，其事实文件继承该独立存储域。

个人会话列表、最近会话、个人检索和常规归档只扫描自己的存储域，不递归把 Team coordinator 目录纳入。原有归属标记继续用于 API、事件和访问控制，但不能用标记代替物理目录隔离。协调者已装配独立根目录；成员 Native 会话仍由其引擎持久化，并通过 owner scope 从个人会话列表与事件中排除。

问答状态、答案信件和待投递事实在同一 Team 事务中保存，提交后再通知；通知丢失由驱动启动/空闲检查发现持久待处理输入。公开消息与来源关联同样原子保存。

重启先恢复存储、协调者及成员绑定，再检查未完成投递、已有引擎执行和 pending 问题。answered/cancelled 不重新投递；unknown 不自动重放。群聊不提供统一“停止协作”前端入口，后端取消机制仍保留。错误和取消提示由实时 execution.notice 事件触发，前端显示 3 秒后移除；加载或刷新执行记录不生成提示。私聊保留单次执行取消能力。用户离开页面不触发停止。

各端群聊列表只展示公开记录。用户右侧、协调者和 Bot 左侧，各自名称/头像/气泡。协调者可作为固定公开发言身份，但不是群消息列表的数据源。内部信件如需查看，放在独立协作详情中，不伪装成公开发言。

侧边栏提供群聊、已有私聊和新建私聊；@ 菜单只列当前成员，无所有人。群聊消息区不展示协调者或成员的排队、工作状态、临时文本、推理和工具流，只展示已发布的公开记录。引擎交互问题和执行失败/重试提示放在输入框上方，协作动态面板独立显示流转状态；私聊保留执行过程展示。向用户 ask 展示可回答卡片及持久状态；各端通过同一 Question 服务回答。已有 Host SSE 继续承载公开消息、Question 状态、运行状态和 resync，无新增页面级网络订阅。

## 11. 代码职责与完整验收

| 模块 | 职责 |
| --- | --- |
| internal/team/domain、store/files | 协调者绑定、Mail、Question、Delivery 及原子日志操作 |
| internal/team/service | 成员、动态私聊、路由、邮箱、问答、增量与恢复 |
| Team 协调者装配 | 专用 preset、动态上下文、Native 会话与 CLI 连接 |
| CLI / IPC | 七个命令、会话调用身份、范围检查和版本化协议 |
| enginebridge | 通用会话配置、输入投递、回执和能力声明 |
| internal/engineadapters/nativehost | Native 接收、唤醒、局部执行环境及状态适配 |
| internal/host | 同进程组合、preset 注册、IPC 入口及恢复顺序 |
| Team API / 各端客户端 | 公开投影、问题卡片、动态私聊、成员选择及账号 SSE |

1. 按未上线新功能调整动态私聊、无 @ 的默认路由和成员选择；移除不再使用的旧设计，不做旧 Team 数据迁移。
2. 增加公开/内部消息分离、寻址、关联和文件操作；明确公开输出规则。
3. 增加七个 CLI 命令与本地 IPC、会话局部身份绑定；命令直接调用 TeamService。
4. 用现有 NativeRuntime 装配协调者 preset、动态上下文和 CLI 环境。
5. 扩展 Native 适配器的运行中投递、状态关联和成员 CLI 环境，完成双向通信。
6. 实现 Question 原子问答、check 消费与 inbox 只读查询、取消及重启恢复。
7. 接入公开投影和各端问题卡片、私聊及成员选择，沿用账号 SSE。

验收应覆盖：普通群消息只进协调者；@A 直达 A；私聊按需创建且隔离；协调者与成员持久续聊；A 经 CLI 提问、协调者回复后 A 继续；同群 A/B CLI 互通且不进入私聊；公开 post 不自动广播执行；协调者内部最终文本不泄露到群；公开引用与内部输入不重复；运行中与空闲接收；旧绑定失效；重启待投递恢复；未确认不自动重发；失败通知正确；已回信结束不重复唤醒；多成员互不阻塞；页面切换保持同一 SSE。

问答和邮箱还须覆盖：ask 默认 pending、答案唤醒、选项验证、指定回答者、重复答案拒绝、超时后 resume 不新建问题、等待被新信打断以避免互等、移除/重置取消问题、公开问题卡片跨端同步、普通 reply 不创建 Question、push/check 不竞争交付、check --peek 不消费、inbox 只读、丢失响应不假称已读、公开背景无需 history 自动补齐。

协调者存储须验证：运行后事实只写入其专用 Root；重启从相同 Root 续用；个人会话列表/最近会话/检索不发现协调者；子 Agent 若启用继承同一存储域；Team 业务日志不重复保存其工具和推理事实。

## 12. Orca 参考及借鉴范围

- [Worker CLI 指引](https://github.com/stablyai/orca/blob/main/src/main/runtime/orchestration/workers/launch/worker-dispatch-preamble.ts)：Agent 使用自己的 Shell 调用 CLI，提问或报告后回到空闲；其 Task/Dispatch 不作为本方案的业务模型。
- [CLI 发信](https://github.com/stablyai/orca/blob/main/src/cli/orchestration/messages/message-send-handler.ts)：命令调用 Orca 后端进行消息路由。
- [CLI 本地运行时连接](https://github.com/stablyai/orca/blob/main/src/cli/runtime/connection/local-runtime-send.ts)：客户端子进程联系正在运行的宿主。
- [Bot 请求路由](https://github.com/stablyai/orca/blob/main/src/main/runtime/rpc/methods/orchestration/messaging/bot-request-send.ts)：Bot 主动寻址及群内会话限制。
- [群聊输入](https://github.com/stablyai/orca/blob/main/src/main/bots/bot-group-turn-body.ts)：执行上下文与公开群聊历史分开，补充新增群聊背景。
- [Agent 回信约定](https://github.com/stablyai/orca/blob/main/src/shared/orchestration/mailbox/agent-status-rule.ts)：按消息 ID 回答，避免确认/感谢引发无意义往返。
- [通信命令定义](https://github.com/stablyai/orca/blob/main/src/cli/specs/orchestration.ts)：ask、reply、check 与 inbox 的不同语义。
- [ask 实现](https://github.com/stablyai/orca/blob/main/src/cli/orchestration/messages/question-handler.ts)：pending、wait、resume 和超时保留问题。
- [reply 实现](https://github.com/stablyai/orca/blob/main/src/main/runtime/rpc/methods/orchestration/messaging/reply-method.ts)：关联原消息、更新问题答案并投递回复。
- [模型输入外壳](https://github.com/stablyai/orca/blob/main/src/main/runtime/orchestration/mailbox/formatting/message-formatting.ts)：宿主生成署名、类型、正文边界及带消息 ID 的回复命令。
- [请求来源](https://github.com/stablyai/orca/blob/main/src/main/bots/bot-request-view.ts)：原用户需求及请求归属由宿主记录，不由发送者正文伪造。

模型提示采用固定角色规则、动态成员表和本次输入三层。内部信件用可读外壳标明消息 ID、真实发送者、收件人、类型、回复关系和原用户来源；正文按独立引用编码，尾部给出当前消息的 reply 命令。系统事件不附带要求回复的操作，避免回执循环。公开群背景和原用户需求明确为署名历史资料，不能误读成 Bot 自己的输出或新的用户授权。

本文采用统一 CLI、持久会话、问答、最终 @ 接力和消息唤醒。与 Orca 的区别是 CLI 联系不抑制最终 @ 接力。post、用户问题卡片、等待打断细则及前端投影是本项目目标设计。Orca 的 Task/Dispatch 和跨机编排不作为本方案必需业务模型。


## 13. 实现边界检查

- TeamService 和 CLI 只依赖通用 enginebridge，不引入 Host、Harness 或 Native 适配器。依赖检查脚本已加入这一边界。
- 协调者由 Host 装配专用 preset 和独立事实根；成员通过 Registry 选择引擎。当前只接入 Native Host。
- IPC 按唯一 Bot ID 查找群聊绑定；执行器装配时从本地会话元数据读取通用进程环境。Team 主动提交完整会话说明；Host 的 ContextSource 只读取本地已接收文本。恢复先安装完整说明，再恢复执行；Bot ID 环境由底层持久化。
- Mail 使用 `id/seq/from/to/kind/text/replyTo/rootPublicMessageId`。`from` 包含发送时身份修订；Team 归属来自服务端连接。Question 的 `publicMessageId` 将面向用户的问题卡片放在对应公开消息的位置，回答通过内部回复关联唤醒协调者。
- 运行中消息使用 BoundarySession；public 覆盖在 applied 后确认，已接收的待应用输入预留其来源，避免并发边界输入重复携带背景。同一轮次的多个输入共用最终输出标识，公开气泡及最终 @ 接力只投影一次。这不抑制此前 CLI send 与最终 @ 两次独立联系。
- 文件日志写入只追加新公开消息，不比较全部历史正文；可选字段的 nil/空列表均合法。
- 已清除预创建私聊、@所有人、手工再次指派和单独群 SSE 等旧设计。未保留旧 Team 数据迁移。


## 14. 群聊协作动态面板

Web/Desktop 共用群聊右侧面板，私聊不显示。宽屏固定展开，窄屏通过群聊标题栏按钮打开，可随时收起。横向布局：左侧为“我”，中间为群聊图标，右侧按竖列排列协调者和所有成员；成员较多时可滚动。每个节点到群聊只保留一条固定连线；实际新增通信仅在这些固定路径上触发定向光点和流向标记，不按消息或收发组合叠加连线。所有动画沿“发送者 → 群聊 → 接收者”分两段移动，包括成员之间的通信。每条新通信固定播放一次 1 秒，前后各半程，结束移除光点；不等待 Agent 执行结束、不循环、不因同一通信的状态刷新重播。群聊节点只是视觉中转，不改变真正的消息路由、收件人、投递记录或执行机制。成员执行中显示脉冲，提问待答显示等待状态。

数据由已有群公开消息、Mail 和 Run 投影为最近 120 条 `flow` 元数据，只含发送者、收件人、类型、时间、投递/问题状态。没有新的业务日志或网络订阅，不发送私聊活动、内部正文、推理、工具数据或引擎句柄。初次打开不重播旧记录；运行状态和新流转通过既有账号 SSE 驱动刷新。可暂停动效，并尊重系统减少动态效果设置。


## 15. 成员与私聊入口分离

团队的“成员”区域独立添加与编辑 Bot，点击成员打开成员编辑，不创建会话。“私聊”区域单独提供新建入口，先选择当前团队已有成员，再调用创建私聊接口；取消选择不会写入数据。选择器不提供创建成员表单。Web/Desktop 共用实现，移动端使用相同入口语义。添加成员不预建私聊，已有私聊保持原会话 ID。

Native Host 的 Team 协调者与成员复用账号模型路由，包括已授权的 ChatGPT 套餐连接；新会话继承账号默认模型来源，既有会话保留原选择。Team 当前不提供每个成员独立模型选择 UI，实际套餐可用性取决于连接授权状态和返回的模型目录。

## 16. Team 协作 Skill 与启动说明

Team 层一次性生成完整会话说明，包含用户定义的身份与名称、基础协作规则和 Skill 入口、当前 self/协调者/成员名单。它通过通用 `SessionContext{Text}` 整体交给引擎，不拆成身份与 Guidance，不让引擎拼接业务内容。首次创建放在 `SessionOptions.Context`，保存相关信息时主动调用通用上下文更新接口；已有会话随即更新，未创建会话的 Bot 在首次执行时使用最新版。

Native Host 适配器的 `UpdateContext` 保存完整文本；Host 的 ContextSource 只读取本地 SessionContext.Text，由原生 runtime-context 机制在下一模型步骤消费，不回调 Team，不合并各部分。进程设置通过通用的 `SessionOptions.Environment` 在创建时传入并由引擎持久化，只包含当前群聊的 `GO_BOT_ID`。恢复通过 `ResumeConfigured` 在引擎启动驱动前装入最新完整说明，环境由底层会话恢复。私聊的完整说明只包含自身身份与私聊范围，不带群成员或群协作 CLI 规则。

普通消息、运行状态和 Team 事务序号不进入这份说明，也不触发配置推送。上下文不再带名为 rosterRevision 的总事务计数。保存后向各已存在会话独立推送，不新建未执行成员的会话、不提交消息；同一会话的配置安装串行化，避免并发保存用旧内容覆盖新内容。

详细协作文档按 Orca 的 Skill Guide 方式组织，由 Team CLI 独立提供：

```sh
go-bot team skills get team-collaboration
go-bot team skills get team-collaboration --reference coordinator
go-bot team skills get team-collaboration --reference member
go-bot team skills get team-collaboration --reference questions
```

主文件采用 SKILL.md 的 name/description 元数据与正文，references 包含 coordinator、member、messaging、questions、inbox、public、troubleshooting。协调者和普通成员均可用自身 Shell 读取，不依赖引擎原生 Skill 工具或目录。Skill 内容编入同一可执行文件，读取不连接 Socket、不校验 Token、不打开引擎或改写 Team 数据。业务命令返回 JSON，Skill 返回 Markdown；普通 --help 只解释参数和文档入口，不承载另一套详细文档命令。

描述参考 Orca 的 [协作指南](https://github.com/stablyai/orca/blob/1a28b47e2ffb56fba47aecd417e5245488d6b520/skill-guides/orchestration.md)、[Worker 命令说明](https://github.com/stablyai/orca/blob/1a28b47e2ffb56fba47aecd417e5245488d6b520/src/main/runtime/orchestration/workers/launch/worker-dispatch-preamble.ts) 和 [Bot 规则](https://github.com/stablyai/orca/blob/1a28b47e2ffb56fba47aecd417e5245488d6b520/src/main/bots/bot-preamble.ts)：按工作目的选择命令、用例靠近行为规则、结束当前轮等待唤醒、按消息 ID 回复、避免确认/感谢循环、长正文通过文件参数传入。语义以本项目实现为准，不引入 Task、Dispatch、worker_done、status 类型或重复唤醒抑制。

Skill 明确说明协调者 post 才公开、成员最终回复可 @ 接力且不受同轮 CLI 联系影响、post 本身不唤醒成员、ask 的 pending/answered/cancelled 与等待结果、仅协调者可问用户、inbox 只读与 check 领取的区别、Native push 无需轮询，以及写入结果未确认时不得自动重发。Harness 执行循环保持不变，桥接协议只承载上层已组织的完整说明与通用消息。

## 17. 消息输入不规定回复目标

通用桥接 Input 只包含 observations 消息列表，不提供 task、kind=respond 或要求 Agent 回应某些消息 ID 的独立字段。每条消息保留来源 ID、作者、时间、正文与可选 mentions。Agent 根据会话内容、自身身份和实际提及信息自主处理；Team 内部的触发来源记录仍用于路由、重试和追溯，不转成模型任务指令。

模型可见的用户作者 label 固定为 User，内部用户信件的 From 名称同样为 User；Bot 使用用户定义的成员名称，协调者为 Coordinator。该标签在 Team 层组织，避免第二人称 You 的指代歧义。Web/Desktop/Mobile 的用户消息气泡不显示用户署名，Bot 和协调者继续显示各自名称。

前端 @ 选择保留正文中的 @名称，并提交稳定 Bot ID。Team 按 ID 路由到对应成员的群内绑定，在公共消息 Observation 中附加被提及者的稳定 ID 与当前名称。Native Host 只通用地格式化 Author/Mentions 与原文，不将被 @ 的成员转换成 system/assistant 角色、引擎 preset 或原生子 Agent。私聊目标不伪装成群 @。

Bot 最终回复的 @ 由后端解析，按群成员名称匹配稳定 ID；解析结果用于接力路由，并同时保存到该公开回复的 Targets，使后续 Observation.Mentions 与实际接收者一致。两类 @ 仅入口不同。当前最终回复解析候选仍仅包含普通群成员，尚不支持 @ 协调者；成员联系协调者使用 CLI 的 coordinator 地址。

新增公开消息仍按每个绑定的覆盖记录增量投递。某个触发来源已在引擎历史或先前在途输入中时，只传同源消息引用，不重复正文；显式重试可重新提供原消息。内部信件保留原有署名、收件人、类型和关联信息，回复命令用条件表述，不强制成员回信。Native 将本批消息编码成普通 user 输入，不追加“Current task / Respond to observations”等指令；上下文持久化与执行步骤仍由 Harness 决定。


## 18. 原生文件交付与附件边界

成员引擎的执行结果只向 Team 提供最终文字。删除 Result 对 present 事件的扫描、资源导出和 Team finish 的产物复制；TeamService 不观察成员工具或文件。成员需要交接时自行通过 CLI 报告，协调者自己检查、整理并把最终文件放到本会话工作目录后调用原生 present。协调者 preset 开放 present；基础说明明确该交付方式。

用户选择附件时只保留本地待发送项，点击发送后通过 Team 消息入口以 multipart 一并提交正文、目标成员和文件，HTTP 层复用普通会话的上传限制及现有图片 Store 和 FileStore。Team 消息只持有不透明资源引用，桥接层把引用转换成引擎输入；不存在 Team 文件仓库或资产接口。

协调者 present 保存在自己的原生会话事实文件。Host 展示接口 `/v1/teams/{team}/conversations/{conversation}/presentations` 只读取这些事实，并复用普通聊天 publicChatEvent 的投影；不启动冷会话，不暴露协调者内部文字。文件通过对应协调者工作目录读取，与普通会话使用相同的路径与符号链接限制。重置后已保留的原生会话交付仍可读取。

账号原有 Host SSE 通过 `team.presentation` 发送展示失效通知，页面据此刷新交付视图，断线重连及重新进入页面同样重读。它不是 TeamService 事件、群聊消息、增量上下文或资产记录，也不会唤醒其他 Bot。Web/Desktop 使用普通会话相同的内容组件、图片预览与失败回退、文件下载和视频播放器；移动端复用本端普通会话组件。产物不包外层消息气泡，保留协调者署名与头像；普通文字继续使用气泡。


私聊同样使用该只读展示接口：群聊只解析协调者的原生会话，私聊只解析该私聊已记录的引擎引用；重置前的运行引用可用于读取旧交付，不新增产物存储。Host 原生私聊使用通用作用域 `team-direct`，个人会话列表仍排除所有 Team 作用域。SSE 对私聊只发原生 sessionId 的展示失效通知；群聊页面忽略这种通知，不观察成员群内 present。客户端只在切换会话、重连或 present 通知时刷新原生交付视图，普通消息更新不触发产物读取。


## 19. 独立 CLI 二进制与单一 Bot ID

入口分别为 `cmd/go-bot` 与 `cmd/host`；Team 客户端在 `internal/team/cli`，服务端在 `internal/team/ipc`，共享请求类型在 `internal/team/protocol`。CLI 不依赖 Host 启动、TeamService 或业务存储，Host 不导入 CLI 客户端；依赖检查固定这些边界。

IPC 请求携带 `botId`、`command` 与该命令参数，例如 `{version:1,botId:"成员ID",command:"send",to:"coordinator",text:"检查完成"}`。单一 `GO_BOT_ID` 不是 Token。Socket 默认使用约定地址，执行文件通过镜像的系统 PATH 查找。独立 CLI 的 Skill 文档和 help 不需要 Bot ID 或正在运行的 Host。


## 20. Team 共享工作区

每个 Team 的工作文件统一位于 `/root/harness/workspaces/teams/<teamId>/`，创建 Team 时建立。协调者、所有成员的群内会话及私聊会话均使用此目录作为初始 CWD 和文件工具工作区。重置或恢复执行会话不更换共享工作区，也不删除已有工作文件。不同 Team 使用不同目录。

TeamService 通过配置的工作区根目录组织路径，并使用通用 `enginebridge.SessionOptions.Workspace` 传给引擎。Native Host 适配器复用 `ActivateInWorkspace`；工作区由底层会话 Header 持久化，恢复时读取原 CWD。底层引擎无需识别 Team ID 或生成 Team 目录规则。

共享文件不共享执行上下文。每个成员的群内会话、每个私聊会话及协调者分别保留独立 sessionId。成员日志仍使用 `.dsh/sessions/<projectKey>/<sessionId>/session.v4.jsonl`；协调者日志使用 `.dsh/teams/<teamId>/coordinator/sessions/<projectKey>/<sessionId>/session.v4.jsonl`。projectKey 由底层按共享 CWD 生成，仅用于日志分组，不合并会话。

成员自行通过 CLI 报告工作文件路径；协调者直接读取同一工作区中的文件，按需调用普通 `present` 工具。展示和下载沿用现有会话机制，不复制工作文件、不新增 Team assets 或产物收集。本功能按新布局实现，不提供历史目录迁移。


## 21. 移动 App 协作动态

群聊标题栏提供“协作动态”图标，打开约占屏幕 70% 高度的底部面板；私聊不显示入口。采用与 Web/Desktop 相同的“我 → 群聊 → 右侧协调者和成员竖列”布局，每个节点只有一条固定连线。原生 SVG 绘制连线，原生驱动动画沿共享几何路径播放一次 1 秒光点；不绘制按收发组合叠加的新线。成员较多时图内可上下滚动，最近五次通信只显示双方、类型和时间。

复用现有 TeamView.flow 及账号 Host SSE；面板不创建订阅或网络连接，不改变通信、执行或工作区。打开与重新打开不重播历史动效；暂停、系统减少动态效果、进入后台时清理光点，恢复后仅播放新通信。关闭面板、Android 返回和会话切换均不取消 Agent 执行。面板遵循已有 Sheet 的安全区、关闭手势与辅助功能约定。


## 22. 预定义、实例与各端入口

静态 Bot 与 Team 定义分别位于 `internal/team/definitions/builtin/bots/` 和 `teams/`，通过 Go embed 随程序发布。账号自定义定义存储在 `.dsh/team-definitions/library.json`，与 `.dsh/teams/<teamId>/` 中的运行实例分开。定义本身不创建团队、工作区或引擎会话。

Bot 定义包含 `name`、`title`、`identity` 和可选 `avatarId`；Team 定义包含 `name`、`instructions` 和 `botDefinitionIds`，按 ID 引用内置或自定义 Bot。用户在 Team 定义编辑器中新增的 Bot 草稿与 Team 定义原子保存。已有引用的自定义 Bot 不能直接删除；内置定义不可编辑或删除。创建 Team 或添加成员时复制定义内容，实例获得自己的 ID，后续修改定义不改变已创建实例。`originDefinitionId` 只记录来源。群聊按 name 进行 @，title 独立显示；消息保留发布时作者名称及 title。

内置 Team 卡片直接创建运行团队，Bot 卡片选择一个已有 Team 添加成员，不提供“复制为自定义”。用户从空白编辑器新增自定义定义，并可再次编辑。创建运行 Team、动态添加成员时也可选择已有定义或进入新定义入口。Team 的删除操作与定义删除分离；默认保留共享工作区，可明确选择删除工作区。共享账号附件及可复用定义保留，清理失败的团队可再次删除。

Web/Desktop 的团队右上角 + 菜单提供“预定义”和“创建”。Team 侧边栏与普通会话共用调宽交互，拖动右边缘调整宽度，支持方向键、Home/End、双击复位与 Escape 取消。Team 独立保存宽度偏好，窗口缩小时保留聊天空间；成员区域可折叠展开，添加成员入口始终保留。Team 页面首次打开后按登录账号保留所选 Team、群聊或私聊、草稿、待发送附件、已加载消息、滚动位置及定义筛选状态，返回时通过同一账号 SSE 刷新。退出账号清除该账号的界面状态。文件扫描发现的不可读取 Team 只用于内部诊断，不作为公共列表占位项。

移动端侧边栏中 Spaces、Chats、Teams 分区；Chats 和 Teams 最多显示四项并分别滚动。点击具体 Team 直接进入群聊；Teams 标题的 + 菜单直接打开预定义或创建入口。群聊标题可查看成员，更多菜单提供成员、私聊、协作动态和团队管理。点击成员列表或消息气泡中的 Bot 头像弹出菜单，再发起私聊；已有私聊可以直接继续。

移动预定义库使用本端浅色页面、分段切换、搜索和来源筛选，Team 使用轻量圆角卡片和成员头像，Bot 显示头像、name、title 与身份摘要。主要动作直接创建团队或选择已有团队添加 Bot；详细内容和自定义编辑通过独立面板打开。

## 23. 验证方式

后端基本检查：`GOFLAGS=-p=2 make test vet check`。并发检查使用 `make race` 或针对 `enginebridge`、`internal/team/...`、`internal/sessionmeta`、Native 适配器、Host 与 HTTP API 运行 `go test -race`。普通测试不需要真实模型密钥，覆盖持久化恢复、增量去重、群聊和私聊隔离、独立执行队列、上下文主动更新、问答以及附件和展示边界。

三端分别运行 `npm --prefix frontend test`、`npm --prefix desktop test`、`npm --prefix mobile test`；Web/Desktop 使用各自 `run build`，移动端使用 `run typecheck`。Team Web 冒烟入口为 `desktop/scripts/team-smoke.cjs`、`team-definitions-smoke.cjs` 和 `team-state-smoke.cjs`；设置 `TEAM_NATIVE_DESKTOP=1` 可验证真实 Electron 窗口。这些脚本使用本地确定性模型与临时数据，不访问真实账号配置；`TEAM_FIXTURE_BINARY` 可指定已编译的测试 fixture。

Runtime 改动另需使用构建后的 Host 镜像做隔离 Docker 集成。已有集成测试通过 `RUN_DOCKER_INTEGRATION=1 go test ./tests/integration -run <测试名>` 启用，不应替换正在运行的用户 Host。模拟器预览、测试截图、镜像临时文件及本地账号数据不属于源码提交内容。
