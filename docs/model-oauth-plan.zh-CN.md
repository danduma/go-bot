# OpenAI 模型 OAuth 接入方案

状态：已实现并完成本地及真实 OpenAI 验收，2026-11-29。实现位于 codex/feat-model-oauth；尚未替换现有运行服务或发布客户端。客户端版本与移动 build number 未修改。

## 1. 产品与范围

在现有「设置 → 模型」增加「使用 ChatGPT 套餐」连接方式，保留 API key 连接。连接成功后，仍通过现有 endpointId + modelId 参与默认模型、会话选模、后台工作和定时任务。

采用 OpenAI 公开的 Sign in with ChatGPT 开源应用套餐授权流程。登录身份与套餐调用权限分别检查：有效登录不等于已经允许推理。首次注册使用 dynamic_agent_client 入口，保存服务端签发的真实 client_id，后续重连复用该 registration。Kami 以自己的应用名称注册，无需用户填写 Client ID 或 Secret。

官方公开说明面向开源、本地运行和用户自托管场景；统一远程托管或收费产品需要按官方入口申请确认。部署模式决定适用边界，不能因为有 OAuth 协议就宣称任意托管产品都已获支持。[官方范围](https://developers.openai.com/siwc/token-sharing-open-source)

这项功能内置在 Kami Host，不要求安装插件，不新增 Agent 或 Job。kami-plugins 不需要为此再改一轮。

## 2. 三个模块的职责

| 模块 | 职责 | 复用情况 |
| --- | --- | --- |
| authorization | 用户发起登录、交互提示、取消、重新授权、提交授权结果 | 已有 Service、Surface、Session.Commit |
| OpenAI 模型接入代码 | OAuth 协议、身份与权限校验、获取模型目录、请求前取 token、必要时刷新 | 新增小型 internal/modelauth；首版只做 OpenAI |
| credentials | 安全读取、串行修改、原子保存 grant；不理解 OpenAI 的刷新协议 | 已有 .credentials.yaml、grant、ModifyRecord |

日常刷新不创建 authorization attempt，不打开浏览器，不注册定时刷新任务。模型接入代码在请求前读取最新凭据；快过期时向 OpenAI 刷新，再通过 credentials.ModifyRecord 保存。只有明确不能续期、需要用户重新登录，才回到 authorization。

现有 internal/mcpclient/oauth_store.go 已采用“接入层刷新 + credentials 修改队列”的模式。复用其模式和底层凭据能力，不复用 MCP 的发现、客户端注册或专属数据结构。

## 3. 登录链路与各端回调

首选设计沿用刚完成的插件链路：

```text
设置中选择「使用 ChatGPT 套餐」
  → Host 创建本次授权，生成 state / nonce / PKCE
  → Surface 返回带 loopback 元数据的 prompt
  → Desktop / Mobile 先启动原生接收器，再打开系统浏览器
  → OpenAI 登录、选择工作区、同意权限
  → 浏览器回跳到用户设备的 loopback 地址
  → 客户端将完整回调 URL 作为当前 attempt/prompt 的 answer 提交
  → Host 再校验回调，交换并验证 tokens，保存 grant
  → 获取账号可用模型，用户选择后用于聊天
```

### 接收地址与客户端职责

OpenAI 连接首版统一选择 `http://127.0.0.1:8083/auth/callback`，与 X 的 8082 和 Controller 的 8080 分开。8083 是 Kami 的设计选择，不是 OpenAI 官方固定端口。授权请求与代码交换使用完全相同的 URI；不能换成 localhost。以后若做动态端口，只改变本次端口，保持 scheme、host、path 一致。

- Desktop：复用 Electron loopback 接收器和现有窄 IPC。
- iOS：复用本地 Expo 模块、Network.framework 与 SFSafariViewController。
- Android：复用本地 Expo 模块、ServerSocket 与 Custom Tabs。
- Web：继续显示授权链接与手动提交完整回调 URL 的表单；普通网页不能启动本机端口监听。

客户端只承担接收与转交。PKCE verifier、nonce、长期 token 由 Host 管理。首次授权不额外上传 JSON 文件。原生接收器已有路径、Host、state、重复参数校验；Host 还必须校验首次注册的 issued client_id，重连时绑定原 client_id 与已验证账号。

采用现有五分钟接收期限。成功、取消、离开授权面板或超时释放本地监听。失败时提供「重新授权」，先结束旧 attempt，再生成新的登录请求。端口被占用时提示用户重试或关闭另一个授权窗口，不杀掉占用进程。移动端离开 App 后仅使用已有原生生命周期能力，不承诺无限后台监听。

### 必须真实验证的远端交换条件

官方注册文档规定 loopback 和代码交换参数，但未明确保证“回调接收与代码交换位于不同设备”的 Kami 分工；官方 VM 指引示范的是本地完成 OAuth 后安全传送凭据。因此上述 Host 交换路线是工程方案，需要先真实联调确认，不能以 X/GWS 成功或本地假服务通过替代。

首个联调必须采用远程 Host + 原生客户端，验证新注册、重连、首次模型目录请求及刷新。若该路线不被实际服务接受，下一步按官方 VM 流程评估原生端完成交换后受保护提交 grant；当前不预先实现两套授权架构，不宣称已支持该备用路线。

依据：[注册与回调要求](https://developers.openai.com/siwc/token-sharing-open-source/sign-in)、[自托管 VM](https://developers.openai.com/siwc/token-sharing-open-source/self-hosted-vms)。

## 4. 授权服务如何接入

Host 使用现有 commonAuthorization，为每个 ChatGPT 连接注册内置 Flow。插件的 Manager.Authorization 当前依赖插件 runtime，因此模型不能经该入口调用；新增薄的模型授权 HTTP 适配器，直接调用共享 Go Service/Surface。

模型 Surface 与插件 Surface 必须限制各自可操作的 Flow key，覆盖 list/start/disconnect 与 attempt 查询、回答、取消；不能仅在前端隐藏另一类 Flow。用一个简单的 key 过滤/归属检查即可，无需新增授权框架。

建议路由：

| 操作 | Host 路由 |
| --- | --- |
| 创建 ChatGPT 连接 | POST /v1/settings/models/endpoints，authType=oauth、provider=openai-chatgpt |
| 发起登录或重连 | POST /v1/settings/models/endpoints/{id}/authorization |
| 查看本次进度 | GET /v1/settings/models/authorization/{attemptId} |
| 提交本轮回调 | POST /v1/settings/models/authorization/{attemptId}/answer |
| 取消本次授权 | POST /v1/settings/models/authorization/{attemptId}/cancel |
| 断开已连接账号 | POST /v1/settings/models/endpoints/{id}/disconnect |
| 获取可用模型 | GET /v1/settings/models/endpoints/{id}/available-models |

具体 JSON 沿用当前 attemptId、promptId、answer 与 Surface 的状态结构。前端只提供 endpointId，不接受任意 credentialKey。Controller 继续按账号转发到 Host，不负责交换或保存 token。

未完成的 attempt 仅在内存。Host 重启后重新发起；已有持久化 grant 可以恢复。失败的新登录不覆盖原有有效连接。

## 5. 数据存储

### 5.1 文件位置与数据归属

沿用当前 Host 的两个文件，不新增模型 OAuth 数据库：

```text
<Host data root>/.dsh/
├── storages/account.json   # 普通账号配置、连接配置、会话选模、凭据引用
└── .credentials.yaml       # API key、OAuth registration 和 tokens
```

模型 OAuth 的临时 attempt 只在 Host 内存；原生接收器信息只在本次客户端内存。Redis 不增加模型 OAuth 字段，Space 的 SQLite 不参与此功能。

当前 account.json 的 profile、mainSessionId、webSearch、imageGeneration、plugins、proactive 等部分保留原结构。下面示例仅展示模型相关部分。authType/provider/oauthHostId 已在本次实现中加入；其余账号配置部分保持原结构。

### 5.2 account.json 的具体结构

```json
{
  "models": {
    "oauthHostId": "urn:uuid:58c2185e-50bd-4ba1-b7cb-37d585742562",
    "defaultEndpointId": "7b2f8be5-a970-4cf0-8f4f-f2d3f5991889",
    "endpoints": {
      "7b2f8be5-a970-4cf0-8f4f-f2d3f5991889": {
        "name": "ChatGPT · Personal",
        "protocol": "responses",
        "baseUrl": "https://api.openai.com/v1",
        "authType": "oauth",
        "provider": "openai-chatgpt",
        "models": ["<selected-model-slug>"],
        "credentialKey": "model/oauth-7b2f8be5-a970-4cf0-8f4f-f2d3f5991889",
        "planUsageNoticeAcknowledged": false
      }
    }
  },
  "sessionModels": {
    "<session-UUID>": {
      "endpointId": "7b2f8be5-a970-4cf0-8f4f-f2d3f5991889",
      "modelId": "<selected-model-slug>"
    }
  }
}
```

上述 UUID、账号及模型都是示例，不是读取的用户运行数据。

| 字段 | 含义与写入时机 |
| --- | --- |
| models.oauthHostId | 首次创建 OAuth 连接时生成一次；同一 Host 的所有模型 OAuth 连接共用，容器重建不变 |
| endpoints 的 UUID key | Kami 内部连接 ID；创建连接时生成，现有会话引用它 |
| name | 用户可修改的连接名称，不是 OpenAI 注册身份 |
| protocol、baseUrl | OAuth 连接由内置实现确定；API key 连接仍按现有表单编辑 |
| authType | api-key 或 oauth；已有 API key 端点缺省时按 api-key 处理，不需要数据迁移任务 |
| provider | OAuth 具体实现标识；首版仅 openai-chatgpt，与 Responses 请求协议分别表达 |
| models | 用户选中的模型 slug，沿用现有数组顺序与首项默认模型语义；不存所有可用模型目录 |
| credentialKey | 引用 .credentials.yaml 中对应 record；不是 token，也不是文件路径 |
| planUsageNoticeAcknowledged | 是否已确认首次套餐使用说明；成功确认时写入，不随刷新或重连重置 |
| defaultEndpointId、sessionModels | 沿用当前模型路由；登录成功不暗中替换其他会话的模型 |

oauthHostId 是 OpenAI 所需的稳定运行环境标识，与 endpointId、临时授权 attemptId、Controller 的容器 hostId 不同。它采用受支持的 UUID URI，随 Host 数据卷保留；独立克隆为另一个实际运行环境时应有独立身份，不使用邮箱或 Kami userId。

OAuth credentialKey 首版直接使用 model/oauth-<endpointId>，与连接一一对应。普通 API key 继续沿用现有生成的 model/key-<UUID> 引用，不为了统一命名重写它们。

### 5.3 .credentials.yaml 的真实保存形式

沿用 records，不为模型 OAuth 新增 refs。refs 中现有环境变量形式的引用保持原用途。一个 OAuth 连接只新增一条 kind=grant 的 record；同一条 record 同时包含注册身份和当前 tokens，不再拆出一张 registration 表。

```yaml
refs: {}
records:
  model/oauth-7b2f8be5-a970-4cf0-8f4f-f2d3f5991889:
    kind: grant
    payload:
      provider: openai-chatgpt
      issuer: https://auth.openai.com
      clientId: "<issued-client-id>"
      subject: "<verified-subject>"
      email: "user@example.com"
      accessToken: "<access-token>"
      refreshToken: "<refresh-token>"
      idToken: "<validated-id-token>"
      tokenType: Bearer
      expiresAt: "2026-11-29T10:00:00Z"
      scopes:
        - openid
        - profile
        - email
        - offline_access
        - resource.invoke
        - chatgpt.tokens.use.direct
```

示例省略其他已有 records；实际保存时保留它们。当前 credentials.Store 会将内部 JSON payload 编码为 YAML 的结构化映射，不需要手工写入一段转义 JSON 文本。

| 字段组 | 作用 |
| --- | --- |
| provider、issuer | 明确该 grant 的接入实现和授权签发方，避免错用其他类型凭据 |
| clientId、subject | 经校验的 registration 绑定；同一邮箱的不同工作区不能合并 |
| email | 可选，来自已验证身份；前端账号标签可由此派生，不再重复持久化 accountLabel |
| accessToken、refreshToken | 调用与续期；刷新成功时一起保存最新值 |
| idToken | 受保护的身份令牌；刷新若返回有效新值则更新，否则保留原有值 |
| tokenType、expiresAt、scopes | 标准化令牌类型、UTC 绝对到期时间和实际授予权限 |

每个连接只保存当前 token 集合，不保存历史 token、OAuth 响应全文或 claims 的整份冗余副本。保存 expiresAt 即可，不再同时保存 expiresIn 和 savedAt。账号展示名由 email 与必要的 registration 短标识派生；连接名称由 account.json 的 name 表达。

当前 .credentials.yaml 是受文件权限保护的明文 YAML，采用现有私有文件与原子写入机制，并未加密。方案不新增未经实现的“加密存储”承诺。access/refresh/id tokens 不进入 account.json、Redis、浏览器持久缓存、Agent 上下文或普通诊断日志。

首版重连不发送可选 id_token_hint，避免把 ID token 随登录 URL 交给 renderer；可使用已验证 email 作为 login_hint。

### 5.4 哪些信息只存在内存

| 数据 | 保存位置 | 何时消失 |
| --- | --- | --- |
| attemptId、promptId、state、nonce、PKCE verifier、精确 redirectUri、本轮待校验 clientId | Host authorization attempt 与 OpenAI Flow 闭包 | 本轮结束后清理；Host 重启不恢复 |
| 已签发但尚未验证身份的 clientId | 对应 Flow 的内存 | 授权码过期重试时复用；成功、删除连接或 Host 重启后清理，不作为已验证账号保存 |
| 授权链接、原生监听 ID/端口、等待状态 | 客户端本轮授权组件与原生接收器 | 成功、取消、超时或面板关闭时清理 |
| 回调 code、用户提交的完整 callback URL | 本轮交互与交换过程 | 处理后清理；不写账号文件或聊天日志 |
| 完整可用模型目录及展示名 | Host 可失效的内存缓存、当前前端页面状态 | 重启或缓存失效后重新获取；account.json 仅保留选中的 slug |

授权服务已有的短期完成结果可用于更新面板，但不因此把 PKCE、code 或答案保留为完成记录。该清理要求需要在实现中检查，不能只因为 attempt 没写磁盘就认为没有滞留。

### 5.5 登录、刷新、断开和删除如何更新

| 操作 | account.json | .credentials.yaml |
| --- | --- | --- |
| 创建连接 | 写连接 ID、类型、固定服务地址、credentialKey；models 先为空 | 先不创建 record，未找到凭据表示尚未连接 |
| 首次授权成功 | 不必写入账号身份；选模后才写 models；默认连接按用户选择确定 | 校验完成后一次写入身份、registration 和 tokens |
| 授权取消或失败 | 保留未连接卡片供重试；不改其他连接 | 不写入候选凭据，旧有效 grant 不受失败候选结果影响 |
| 同账号重新授权成功 | endpointId、模型选择和会话引用不变 | 校验 clientId + subject 后替换同一 record 的 token 集合 |
| 自动刷新 | 不修改 | 修改同一 record 的 tokens、expiresAt 与服务端实际返回的 scopes |
| 修改连接名称、模型或默认项 | 仅修改相关配置 | 不修改 |
| 确认刷新凭据失效 | 不修改 | 清除不能使用的 token 字段，保留 provider、issuer、clientId、subject、email |
| 用户断开 | 保留连接、模型选择与会话引用 | 清除 accessToken、refreshToken、idToken、tokenType、expiresAt、scopes，仅保留 registration 与账号元数据 |
| 删除连接 | 删除 endpoint；若为默认项则清空默认选择；已有会话引用按当前语义变为不可用，要求用户重新选模 | 取消并等待该连接的授权后，清理其专属 record |

断开后的 grant 仍是合法的身份/registration 记录，缺少 tokens 明确表示需要重登，不增加 persisted status。再次连接复用 issued clientId，并校验 subject 不变；使用另一个账号则创建另一条连接。

新连接在尚未授权/选模时不自动覆盖现有默认连接。模型目录查询失败不撤销已经保存的有效 grant，页面允许重试查询。

### 5.6 两个文件的一致性

两个文件分别原子保存，不新增跨文件事务、版本号或迁移日志。通过写入顺序减少相互依赖：

1. 创建时先保存连接配置与稳定 credentialKey，再允许发起授权。引用暂时没有对应 record 是正常的“尚未连接”。
2. 授权、重连、刷新只修改既定 key 的凭据，使用现有 Session.Commit/credentials.ModifyRecord；不用每次更换引用、再改 JSON。
3. 选模、改名、确认首次提示独立更新 JSON。JSON 保存失败时不宣称选模成功，但已成功保存的授权仍然可用。
4. 删除时先取消并等待授权，再移除配置引用，最后清理专属 record。清理失败不回滚已删除的连接；残留记录不可再通过已删除连接调用。
5. 某次落盘失败向调用方报告失败。token 在供应商已轮换但本地保存失败时，不能承诺回滚远端轮换，必要时重新登录。

首次授权/重连的身份与权限校验完成前不替换已保存的 grant；刷新、提交、断开通过同一凭据修改队列串行，防止迟到写入恢复已断开的 token。

### 5.7 前端拿到什么

前端请求模型设置时，Host 仅返回必要投影，例如：

```json
{
  "name": "ChatGPT · Personal",
  "authType": "oauth",
  "provider": "openai-chatgpt",
  "protocol": "responses",
  "baseUrl": "https://api.openai.com/v1",
  "models": ["<selected-model-slug>"],
  "accountLabel": "user@example.com · <registration-short-id>",
  "connectionStatus": "connected",
  "planUsageNoticeAcknowledged": true
}
```

accountLabel 和 connectionStatus 是派生字段，不重复写回 JSON。状态根据有没有 registration、可用/可续期的 tokens 和套餐 scope 派生：尚未连接、已连接、需要重新登录、尚未授权套餐。有效期已到但可以正常刷新，不直接标为断开。“已连接”也不代表已完成真实推理检查。

公开响应不返回 credentialKey、clientId、subject、tokens 或完整 grant。现有 API key 端点继续只暴露 hasApiKey 等脱敏信息。用户选择哪个 endpointId 仍由已有设置接口和会话选模接口管理。

### 5.8 持久化边界

备份和恢复以同一 Host 的整个持久数据卷为单位，包含 account.json 与 .credentials.yaml。容器替换沿用同一数据卷，不向 Redis 同步这些字段。将数据卷克隆成另一个同时运行的 Host 属于新的运行环境，不能把两个进程当成共享同一个轮换 refresh token 的正常使用方式。

不新增 model-auth.json、tokens.sqlite、独立注册表、刷新历史表、revision 字段或新的 refs 约定。实现时仍需让 accountsettings.ChangeModels 保留新增字段，并识别 grant record；当前只读 api-key 的 secret() 不能用来判断 OAuth 是否已连接。

## 6. token 刷新

每次实际模型 HTTP 请求前取 token，覆盖同一 turn 内的多次请求和重试，不只在 turn 开始时获取一次。

1. 从当前连接读取最新 grant；access token 尚有效时直接使用。
2. 接近 expiresAt 时，进入 credentials.ModifyRecord 的现有串行修改队列，重新读取当前记录；若另一次请求已完成刷新，复用新结果。
3. OpenAI 接入代码以 issued clientId、refreshToken、resource 发出 refresh_token 请求。网络请求设置明确的超时，响应和日志不暴露 token。
4. 原子更新 access token、到期时间、返回的新 refresh token 和 scopes；服务端没返回新 refresh token 时保留当前值。落盘成功后再把新凭据用于后续请求。
5. 网络临时失败保留记录，按请求策略有限重试。结构化错误确认 refresh token 失效后清除不可用 token，保留 registration，显示「需要重新登录」。

凭据修改队列本身已有串行保证，首版不另加一套并发刷新锁。刷新、重新登录提交和断开都通过同一凭据存储入口；回调内检查当前 registration/账号和实际 token，避免旧请求覆盖已重连或已断开的连接。

刷新已在供应商成功而本地保存失败时，不能声称可以回滚供应商的轮换；本次调用报告保存失败，必要时提示重新授权。只有明确的刷新授权失效进入重连路径；普通 401、403、429 不直接等同于 refresh token 失效。

不对已经输出内容或执行过工具的整个 turn 自动重放，也不自动切换其他账号/API key 计费。

依据：[账号管理与刷新](https://developers.openai.com/siwc/token-sharing-open-source/profiles-and-sessions)、[错误与恢复](https://developers.openai.com/siwc/token-sharing-open-source/errors-and-recovery)。

## 7. 模型调用适配：现有实现需要补哪些

当前 Catalog.Resolve 强制 APIKey 非空，accountsettings.models() 只解析 api-key，mainmodel 配置传递静态 APIKey。这些位置要认识 OAuth 连接：端点/模型校验与获取调用凭据分开，不把 access token 塞进静态 APIKey 快照。

复用 mainmodel 已有 Transport 等请求扩展能力，在每次请求时使用 Host 内的 token source。第三方 HTTP 调用、鉴权与编码保留在模型接入/thirdparty 层，authorization 不承担推理请求。

OpenAI 套餐继续使用标准 Responses 地址 https://api.openai.com/v1/responses，但当前公开预览有专门限制。首版增加仅对 openai-chatgpt 生效的请求适配：

| 项目 | 处理 |
| --- | --- |
| 流式与历史 | 每次 HTTP 请求 store=false、stream=true，并传所需完整 input；不依赖 previous_response_id |
| 系统提示 | 将 system 消息按顺序转为允许的 developer 消息或 instructions，保留语义 |
| 参数 | 不发送该线路不支持的 max_output_tokens、temperature、metadata 等字段；按官方能力约束编码 |
| 工具 | 将现有函数工具组织为该线路支持的 namespace 或 additional_tools；保持工具名和 call_id 回传对应，不改变本地工具执行方式 |
| 非流式调用者 | 标题、压缩等 Complete 调用在内部消费 SSE 并聚合，等到 response.completed 再返回 |
| 图片与文件 | 走该模型实际支持的输入形式；附件编码检查该线路限制 |
| Hosted 能力 | 不发送该线路不支持的 hosted image generation、file search、Code Interpreter、tool_search 等；Host 自己执行的工具单独按函数调用处理 |

当前客户端已默认 store=false，但 Complete 会 stream=false，标题设置 MaxOutputTokens，现有工具为平铺 function 数组，这些都需要适配。登录成功后只拿普通 Responses 编码直接发请求还不够。

账号可用模型通过 OAuth token 调用官方 models 接口获取，使用该返回格式的 models 数组、visibility、slug、display_name；不套用普通 API key 模型列表的 data[].id 解析，也不硬编码所有 GPT 型号。UI 显示 display_name，持久化/请求使用 slug。目录刷新失败保留已选模型和凭据，提示重试。

普通聊天、Space 工作、标题、压缩、后台工作、定时任务都使用同一连接适配，执行中不靠切换 Agent 解决鉴权。

依据：[模型与推理](https://developers.openai.com/siwc/token-sharing-open-source/models-and-inference)、[当前预览限制](https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations)。

## 8. 页面与交互

现有设置卡片布局保留。「添加连接」提供两种选择：

| 方式 | 展示内容 |
| --- | --- |
| API 密钥 | 现有名称、协议、Base URL、API key、模型 ID 表单 |
| 使用 ChatGPT 套餐 | 简短说明、官方 Continue with ChatGPT 按钮；URL/协议由内置实现确定 |

ChatGPT 连接卡片显示连接名称、ChatGPT 套餐标识、经过校验的账号标签、当前状态与单个模型选择器。右上角更多菜单提供编辑名称和删除连接；不展示历史已选模型列表。

原生授权沿用现有弹层/Sheet：「在浏览器中继续 → 等待授权 → 正在连接 → 已连接」。失败或取消后显示原因和「重新授权」。Web 在等待态保留回调 URL 输入。未真正拿到套餐权限时显示「尚未开启套餐使用」，提供重新授权入口，不显示成可推理。

首次开启套餐使用时显示一次说明，确认后持久化 planUsageNoticeAcknowledged。模型选择器沿用现有连接名称、模型名称和选中态，不额外增加「正在使用 ChatGPT 套餐」标注或用量入口。模型设置的连接卡片正常仅展示连接名称、账号状态和模型选择器；编辑名称和删除连接收进更多菜单，不提供「管理用量」和「断开连接」。模型目录自动加载，失败时提供重试，授权异常时显示重新授权入口。选择模型时 models 使用「当前选择 + 服务端其余可用模型」整体替换，避免累积历史选择，同时保留已有会话独立选模的可用性；只有一条连接时选模自动设为默认，多条连接时提供「设为默认」。设置中的权限/刷新错误独立说明；会话通用错误分类与现有其他供应商展示不顺手改写。确认的套餐使用上限在设置中该连接的状态提示，不猜测剩余额度或重置时间。

视觉沿用项目已有字体、配色、圆角、细边框与表单样式。手机单列、可点击控件至少 44px、授权状态在底部 Sheet；Desktop/Web 沿用现有设置区与对话框。支持现有九种语言、键盘焦点、读屏和减少动态效果。以真实截图检查 390px、320px 及当前桌面设置布局，不为此另建 UI 系统。

依据：[官方 UI/UX 指引](https://developers.openai.com/siwc/ui-ux-guidelines)。

## 9. 实现顺序与验收

1. **真实授权可行性**：先打通原生接收 + 远程 Host 代码交换，校验 issued clientId、身份、scopes，并成功获取模型目录与刷新一次。用户在官方页面自行完成登录。此步决定后续是否沿用该交换位置，不用假服务结果替代供应商验证。
2. **Host 与存储**：内置 Flow、限定 Surface 归属、OAuth 端点字段、grant 保存/公开投影、请求级 token source；复用 credentials 修改队列。覆盖取消、重连失败保留旧连接、断开与刷新竞争、落盘失败、Host 替换恢复。
3. **Responses 适配**：验证纯文本、流式、工具多轮、图片输入，以及 Complete/标题/压缩等路径；用 HTTP fixture 检查发送字段，避免把请求格式错误误诊为 OAuth 错误。
4. **三端设置与真实验收**：自动/手动回调、超时重试、账号和模型切换、首次提示、多语言、用量入口。先用不消耗推理额度的授权/目录/刷新检查；实际模型请求由用户明确启动并纳入验收。

完成标准：一个 ChatGPT 连接可以创建、授权、选模、正常执行工具多轮、自动续期、重新登录、断开和删除；Host 重建后配置/凭据保留；API key 连接继续可用；Web 手动与原生自动各自完整；敏感 token 不进入 JSON/Redis/浏览器缓存/Agent 上下文。

## 10. 实现与验收记录

本方案已设为 Goal 执行，业务代码与测试已落地。此前待确认的“浏览器设备接收回调、独立容器中的 Host 换 token”已通过真实 OpenAI 注册、签名/身份/权限校验、模型目录及续期验证；本次账号返回 10 个可选模型。不需要引入备用的客户端 token 交换/上传架构。

用户另行确认后，仅执行了两次真实推理请求，模型为 gpt-6.2-sol：第一次调用 verify 测试工具，工具返回常量 OK，第二次回复 OK。该测试使用生产的 OAuth token source、目标地址校验、ChatGPT 请求适配、Complete 内部 SSE 汇总和工具历史回传；未访问用户文件或执行实际业务工具。

已完成的验证：

- 全部 Go 测试、go vet、依赖与凭据边界检查。
- modelauth、accountsettings、authorization、host、plugins、llm 的 race tests；覆盖并发续期、错误账号/回调拒绝、失效 refresh token 清理、凭据与公开响应隔离。
- Host 标题路径使用同一 OAuth 连接及流式适配的测试；普通 API key Complete 仍保持原请求方式。
- 复用 providerReplay 持久化 OpenAI 原始输出和加密推理内容，并绑定 endpointId、服务地址及 modelId；冷恢复后继续工具多轮，切换模型或做压缩时不误用原始回传内容。跨提供方的普通 reasoning 不作为该路线的签名状态回放。
- 首次注册的 code 过期后，在同一 Flow 内临时保留已签发 clientId 供重新授权；不把尚未验证的身份写入凭据。
- Web 70、Desktop 94、Mobile 17 个测试；Web/Desktop 构建与 Mobile 类型检查；新增文案覆盖现有九种语言。
- 桌面生产客户端 + 原生 loopback + 真实 Go Host + 本地签名 JWT 夹具：创建、授权、选模、确认提示、续期、断开。
- Web 390px 视口：手动提交回调、选模与无横向溢出。
- Android Release 构建与专用模拟器：模型设置、Custom Tabs、原生接收、Go Host 换取并验证夹具 JWT、选择模型。iOS 复用此前已通过的原生 receiver；本次没有新增 Swift 协议或安装个人真机。

可复跑的入口：

```sh
# 在仓库根目录；默认测试不访问真实 OpenAI
go test ./...
go test -race ./internal/modelauth ./internal/accountsettings ./internal/authorization ./internal/host ./internal/plugins ./thirdparty/llm
# 启动只用于 QA 的 Host listener；默认跳过，需显式启用
KAMI_MODEL_OAUTH_LIVE=127.0.0.1:18085KAMI_MODEL_OAUTH_FIXTURE=1go test ./internal/host -run '^TestModelOAuthLive$' -v -timeout 25m
# 新终端，在 desktop 目录，使用上述假服务和真实客户端
node scripts/model-oauth-smoke.cjs
```

Android QA 入口为 mobile/scripts/model-oauth-android-smoke.cjs，固定要求专用模拟器，并清理其 QA App 数据；需要最新 QA APK 与 8096 fixture。脚本不操作个人真机。测试截图位于 test-results/model-oauth；真实账号截图与测试日志属于本地忽略产物，不作为源码提交。

落地文件包括 internal/modelauth、thirdparty/openaioauth、internal/host/model_authorization.go、accountsettings/modelsettings 数据适配、mainmodel/llm 请求适配，以及 Web/Desktop 的 ChatGPTConnection 和共享授权交互、Mobile 的同名原生组件。Controller 复用现有 settings 转发，没有增加 token 存储。
