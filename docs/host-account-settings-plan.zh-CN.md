# 用户设置迁入 Host 的设计

状态：已实现并完成本地部署验收。范围只涵盖数据归属、普通配置持久化、credentials 接入及一次性旧数据迁移，不加入模型 OAuth。

## 1. 数据归属

采用用户确认的边界：Controller/Redis 管 Host 调度和 clients，Host 管其他用户配置、业务数据与服务凭据。

| 当前 `user:<userId>` 字段 | 目标 | 说明 |
| --- | --- | --- |
| `desiredState` | 保留 Redis | Host 期望运行状态 |
| `hostId` | 保留 Redis | 当前运行实例身份 |
| `hostToken` | 保留 Redis | Controller 连接 Host 的内部鉴权凭据；启动 Host 前就需要，不能只存到 Host 中 |
| `hostEndpoint` | 保留 Redis | 当前路由地址 |
| `clients` | 保留 Redis | 设备记录、连接及在线租约，保持现有实现 |
| `mainSessionId` | Host `account.json` | 主会话身份，迁移原 UUID |
| `llm` | Host `account.json` + credentials | 端点与默认模型配置存 JSON，API key 存 credentials |
| `sessionModels` | Host `account.json` | 保留每条会话已有的端点 ID、模型 ID |
| `webSearch` | Host `account.json` + credentials | 当前服务商和各服务商配置存 JSON，密钥存 credentials |
| `imageGeneration` | Host `account.json` + credentials | 服务商和模型配置存 JSON，密钥存 credentials |
| `plugins` | Host `account.json` | 保存用户选择的 catalogId、版本和启用状态 |
| `proactive` | Host `account.json` | 保存 `enabled` 开关；运行历史仍归原模块 |
| `modelRevision` | 移除 | Controller 不再保存和推送模型快照，无需这个同步序号 |

最终 Redis 用户 Hash 保留以上 5 个字段。用户 ID 仍由 `user:<userId>` 的 Key 表达，Controller 用它定位账号和数据卷；不将可变用户配置放回 Redis。市场公共目录、镜像和部署参数仍可由 Controller 提供，它们不是用户私有配置。

`hostToken` 是这里保留在 Controller 的鉴权信息。模型、搜索、图片生成以及现有插件/MCP 的用户服务凭据，由 Host credentials 管理。此次不改变 Kami 本身的用户登录和路由方式。

## 2. 已有能力与需要补的模块

当前没有统一保存用户设置的 Host JSON，也没有可以直接复用的通用用户资料 Store。

已有可复用能力：

- `internal/credentials.Store`：Host 已有一个共享实例，支持内存读取、refs、`api-key`/`grant` records、串行更新、原子文件保存、变更订阅及日志脱敏。
- `internal/localstate.WritePrivate`：可复用私有文件的临时写入、fsync、rename 和目录 fsync，不直接套用 `localstate.Store.Open`，后者包含 Controller 专用锁文件。
- 现有 `modelsettings`、`providersettings`、`plugin.Settings` 等类型和校验可继续使用，但要把 API key 从普通设置类型中拆出去。
- Host 已有 schedule.json、proactive.json 等专用文件；这些是各模块的任务/运行状态，不是本次的用户设置文件。
- `.dsh/storages/scheduled-models/<sessionId>.json` 已保存 Host 创建的定时会话的模型选择，需要一并收拢，不能漏掉。

新增轻量 `internal/accountsettings`，只负责用户普通配置：加载、读快照、串行修改、私有 JSON 原子保存、提交后通知订阅者。不是新用户数据库，不包含 Agent、插件安装器或凭据实现。

## 3. 文件与内存

```text
/root/harness/.dsh/
  .credentials.yaml              # 沿用现有 credentials 格式及模块
  storages/
    account.json                 # 新增：用户资料、模型及个人配置
    schedule.json                # 保留：原定时任务模块
    proactive.json               # 保留：原主动服务运行记录
  sessions/                      # 保留：会话日志
  spaces/spaces.sqlite           # 保留：Space 源码、发布、数据与动作
  plugins/                       # 保留：安装文件、实例和运行数据
```

普通配置使用 JSON；credentials 已有 YAML 契约，继续使用 `.credentials.yaml`，不为统一扩展名再改造它。二者都保存到账号的数据卷/NAS，目录权限 0700、文件权限 0600。现有 credentials 文件是私有文件存储，并非已做内容加密；本次不额外设计一套加密密钥系统。

`account.json` 示例（示例服务商、端点和包名仅表达结构）：

```json
{
  "profile": {
    "userId": "example-user"
  },
  "mainSessionId": "10000000-0000-4000-8000-000000000001",
  "models": {
    "defaultEndpointId": "20000000-0000-4000-8000-000000000002",
    "endpoints": {
      "20000000-0000-4000-8000-000000000002": {
        "name": "我的模型服务",
        "protocol": "responses",
        "baseUrl": "https://models.example/v1",
        "models": ["example-model"],
        "credentialKey": "model/endpoint-20000000-0000-4000-8000-000000000002"
      }
    }
  },
  "sessionModels": {
    "10000000-0000-4000-8000-000000000001": {
      "endpointId": "20000000-0000-4000-8000-000000000002",
      "modelId": "example-model"
    }
  },
  "webSearch": {
    "provider": "brave",
    "entries": {
      "brave": {"credentialKey": "web-search/provider-brave"}
    }
  },
  "imageGeneration": {
    "provider": "example-image",
    "entries": {
      "example-image": {
        "model": "example-image-model",
        "credentialKey": "image-generation/provider-example-image"
      }
    }
  },
  "plugins": {
    "packages": {
      "@example/tool": {
        "catalogId": "example-tool",
        "version": "1.0.0",
        "enabled": true
      }
    }
  },
  "proactive": {"enabled": false}
}
```

`profile.userId` 表达文件所属账号，并与启动时的账号身份核对；不能通过改 JSON 改变 Controller 路由身份。现在没有昵称、头像等功能，不预先加空字段或新页面。以后需要基础资料时，再在 profile 中增加实际需要的字段。

`credentialKey` 是现有 credentials record 的引用，不是密钥；由 Host 生成和维护，客户端不能提交任意 record key 来绑定其他凭据。公开设置响应继续返回 `hasApiKey`，不返回密钥。

credentials 示例：

```yaml
records:
  model/endpoint-20000000-0000-4000-8000-000000000002:
    kind: api-key
    key: "<模型服务密钥>"
  web-search/provider-brave:
    kind: api-key
    key: "<搜索服务密钥>"
```

写入必须通过当前共享 credentials.Store，保留文件中现有 refs、插件和 MCP records，不能用新生成的文件覆盖整个凭据文件。namespace 与现有 `ValidKey` 规则兼容。

### 启动与保存

1. Host 启动时打开 credentials，读取 account.json，将普通配置加载为内存快照。读取请求使用内存，不每次读文件。
2. 所有配置写入由 Host 的设置服务串行处理：基于当前快照构造修改，做现有字段级校验，写临时文件并原子替换，成功后才发布新内存快照和变更通知。
3. 磁盘写入失败保留旧内存快照并返回失败，不回报“保存成功”。普通 JSON 不增加文件监听器、版本协商或后台同步任务，手动改文件后重启 Host。
4. 创建端点先保存凭据，再提交引用它的 JSON。修改密钥时先写新凭据记录，JSON 提交成功后切换引用并清理旧记录；这样 JSON 保存失败时旧配置仍使用旧密钥，也不会把新服务的密钥发往旧地址。没有新增跨文件事务框架。
5. 删除端点先提交配置删除，再删除不再使用的专属凭据。凭据清理失败不能让已删除的端点重新出现，可在后续明确的删除/重试中处理。
6. 模型在开始执行一轮时从设置快照解析路由、从 credentials 取凭据；已开始的轮次沿用原配置，排队未开始的轮次和下一轮使用最新配置。既有后台工作、子 Agent 和定时任务的选模规则保留。
7. 搜索、图片生成在设置或其凭据变更时重建对应 provider。配置读取不依赖解析模型或发出模型请求。

`account.json` 与 credentials 各自原子落盘，不宣称两个文件天然构成原子事务。引用切换和提交顺序用于保证中途失败时不切换到不完整配置。也不向 JSON 或内存快照暴露所有凭据明文。

## 4. Controller、Host 和客户端接口

保留现有客户端路径与主要响应格式，迁移后由 Controller 定位 Host 并转发：

| 路径/行为 | 迁移后的处理者 |
| --- | --- |
| `/v1/settings/models` 及端点增删改 | Host：accountsettings + credentials |
| `/v1/sessions/{id}/model` | Host：校验会话归属，保存会话模型选择 |
| `/v1/settings/web-search` | Host：普通设置 + credentials |
| `/v1/settings/image-generation` | Host：普通设置 + credentials |
| 用户插件选择、启停、更新、安装/卸载 | Host：accountsettings + 现有插件 Manager |
| `/v1/settings/proactive` | Host：普通开关 + 现有主动服务模块 |
| `/v1/host/start` | Controller 启动 Host；从 Host 获取并返回主会话 ID |
| `/v1/clients` 与设备在线租约 | Controller/Redis，保持原行为 |
| 以后需要用户基本资料的 API | Host；当前先使用已有 userId，不新增资料编辑功能 |

Controller 不再执行用户模型可用性判断、不替主会话选择默认模型、不在每次发送消息前核对 modelRevision，也不向 Host 推送用户配置。对应判断移到 Host，保持现有模型未配置/不可用等业务错误。

API key 写请求仍会经 Controller 代理，但 Controller 不把它写入 Redis、日志或用户配置缓存，Host 才是持久化和管理方。此处不能表述为“密钥完全不经过 Controller”。

正常连接账号已会启动 Host，设置页继续工作。Host 停止时，Host 所有的设置不能继续在 Redis 离线编辑：返回既有 Host 不可用状态，客户端保留草稿并引导启动/重连，不增加一份 Controller 的离线副本。clients 查询和 Host 生命周期操作仍可由 Controller 处理。

### 插件和主会话

- 插件的用户选择存 account.json；下载、应用和运行继续由现有 Manager 完成。Host 用现有 catalog 公共代码解析选定发行版，公共市场目录和资源代理可以继续由 Controller 提供。不把来源路径、实际安装记录或插件业务数据又塞入 account.json。
- 用户确认的包版本、启用状态先持久化；下载或应用失败呈现“设置已保存、应用失败”，由重试完成，不恢复到 Redis 双写。Host 启动恢复其已保存的选择，插件准备仍走原长任务流程，不让整个 Host readiness 等待所有网络下载。
- 新账号第一次初始化时，由 Host 一次性创建 mainSessionId 和默认用户设置。若 account.json 缺失但已有会话或 Space 等用户数据，应报告配置缺失并恢复备份，不能把旧数据目录当作新账号重建主会话。以后重启复用文件，插件默认值不会覆盖已保存选择。
- 老账号保留原 mainSessionId；主会话原日志、工作区、Space 关联和任务目标均不重建。主会话准备仍沿用 ensureMainJournal，保证欢迎消息不重复。
- sessionModels 统一收入 account.json。把当前 scheduled-models 文件目录中的记录先合并进去，再用 Redis 的显式 sessionModels 覆盖同 ID 项；这与当前“Redis 显式选择优先于 Host 定时会话预留”的解析优先级一致。以后普通会话和定时创建的会话都写同一个选择表。

## 5. 老数据迁移：一次性维护窗口

日常启动不自动迁移、双写、覆盖或清理旧数据。Controller 和网页正常启动；打开或代理到仍有旧设置的账号时，仅该账号返回 `legacy_account_settings`，不影响其他账号。以下为保留的离线维护命令，不是 Quick Start 的启动前置步骤。

维护命令：

```text
controller migrate-user-settings --dry-run
controller migrate-user-settings --user <id> --apply
controller migrate-user-settings --all --apply
```

命令通过现有部署配置找到 Redis 和用户持久化位置。Docker 用同一个账号 volume，ECI/NAS 用同一个账号目录；可复用 helper 容器访问挂载卷。Host 自身不增加 Redis 客户端，也不需要新建长期 import HTTP 服务。

### 5.1 维护与备份

1. 部署前 dry-run：枚举有业务字段的用户，检查模型、provider、插件结构、主会话 ID，以及各账号实际持久化卷是否可访问。输出只含账号、字段名、数量、缺失项和目标路径，不含密钥。
2. 停止旧 Controller 接收写入，等待正在执行的回合完成，再停止相关 Host/后台执行器。不能只依赖一个 CLI 进程里的 accountLock，它锁不住仍在运行的其他 Controller 进程。
3. 迁移工具直接连接 Redis，不通过已停止的 Controller HTTP 服务。将待迁移的 8 个字段备份为私有文件，并备份将被修改的 Host 凭据/设置文件及原 scheduled-models 目录。不要删除会话、Space、任务、插件工作数据。
4. 只对已有持久化卷/NAS 执行迁移；没有可持久化存储或账号目录不匹配则停止该账号迁移。不能把新配置写进临时容器层。

### 5.2 转换与提交

按账号串行完成：

1. 一次读取 `mainSessionId`、`llm`、`sessionModels`、`modelRevision`、`webSearch`、`imageGeneration`、`plugins`、`proactive`。保持端点 ID、模型顺序、默认端点、会话 ID、插件版本及开关原值。
2. 按旧运行语义取值：搜索旧顶层 apiKey 若仍是有效 fallback，要导入相应默认服务商；entries 中的明确项优先，不能把已经清空的 key 又恢复。缺失的非必填设置使用原默认行为，不调用模型、不自动连接服务。
3. 拆出每个端点和服务商的 API key，转成 credentials 的 api-key record；空 key 不伪造有效凭据。保留现有 refs、插件/MCP records。
4. 合并 scheduled-models，构造不含明文密钥的 account.json。旧主会话指针非空时必须沿用；不能为了“初始化成功”生成另一个 UUID。发现旧账号主会话身份异常时报告，不能靠标题猜测替换。
5. 使用 credentials.Store 一次 UpdateRecords 写入新增记录，然后原子写 account.json。已有同名凭据且值相同可复用；已有不同值则停止并报告，不静默覆盖。
6. 从磁盘重新打开两个 Store，核对每个端点及服务商的凭据可解析且与源值相同、会话选择完整、主会话 ID 一致、插件及开关一致。只输出验证结果，不输出 secret 或带 secret 的 diff。
7. 确认文件写入及验证完成后，执行 Redis HDEL，只删除上述 8 个旧业务字段。保留 desiredState、hostId、hostToken、hostEndpoint、clients；不删除整个用户 Key。
8. 按账号验证后开放对应 Host。任一账号未完成或验证失败，只限制该账号，不阻止 Controller、网页和其他账号运行。失败账号不能让新 Host 当成新账号初始化，不能丢弃旧字段以求通过。本方案不同时运行两套新旧业务配置服务。

### 5.3 中断与重试

- 凭据已写、account.json 未写：Redis 未清理，再次运行可以复用相同记录，继续提交。
- account.json 已写、Redis 未清理：重新验证目标与源语义一致后再清理；不因为 Redis 还在就覆盖 Host 文件。
- Redis 清理完成、响应丢失：account.json 是持久化结果，重跑报告已迁移，不重建主会话。
- 发现已有 Host 配置与 Redis 不一致：停止该账号的导入，明确列出不含 secret 的差异，不用旧数据覆盖新设置。

完成后删除旧 scheduled-models 的读取/写入代码，原文件保留在这次私有备份中。迁移命令不参与日常启动，不增加 account.json 的业务版本字段、双写模式或配置同步 revision。

### 5.4 回退边界

开放客户端写入前进行启动验收；若失败，停止新服务，恢复对应私有配置备份及旧 Redis 的 8 个字段，回退 Controller/Host 镜像。不能把整个旧用户 Hash 覆盖回去，避免还原过期的 Host 路由、Token 或连接租约。

开放使用后，Host 文件会有新修改；此时不能直接拿升级前 Redis 备份回滚。需要先维护停写，再从最新 Host 配置与 credentials 反向导出旧结构，或继续修复新版。此方案不以长期双写保证任意时刻回滚。

## 6. 实施顺序与验收

1. 增加 accountsettings JSON Store；复用 credentials，拆分普通设置与凭据。
2. 把设置 API、选模、主会话准备及用户插件选择转到 Host；移除 Controller 配置快照和版本检查，保留现有公共 API 形状。
3. 增加独立迁移命令及 dry-run/验证；用合成旧 Redis 和临时卷走完整离线迁移，之后再安排真实数据升级。
4. 成套发布，实际升级前先备份、停写、迁移和验证。

验收项：

- 迁移后 Redis Hash 只剩目标 5 个字段；clients 的查询、去重、租约与 Host 启停不变。
- JSON 无模型/搜索/图片密钥，凭据都由共享 credentials.Store 读取；已有插件/MCP 凭据和 refs 原样保留。
- 重启/替换 Host 后设置、主会话 ID、已有日志和所有会话选模均恢复；新账号初始化不依赖 Redis 用户配置。
- 各 provider 的旧格式 fallback、空 key、多个端点、默认模型顺序和定时会话预留均迁移正确。
- 保存后立刻读取使用新内存快照；磁盘失败不显示成功、不替换旧配置。测试凭据写入后 JSON 失败、JSON 成功后旧凭据清理失败等边界。
- 模拟迁移各提交点崩溃、响应丢失后重复执行，验证不会重建主会话、覆盖已修改 Host 设置或提前删除 Redis。
- 模型路由、搜索、图片生成、插件启停/重试及主动服务开关的实际调用链恢复；使用本地模型/服务夹具，不消费真实模型额度。
- Host 直接处理设置和模型状态；Controller 没有旧的推送及校验分支，Host 生产依赖不引入 Redis。

## 7. 当前代码依据

- 用户 Redis 字段：`internal/controller/store.go`、`model_store.go`、`client_presence.go`。
- 模型元数据及当前同步：`internal/modelsettings/settings.go`、`internal/controller/models.go`、`internal/host/model_settings.go`。
- 已有共享凭据及授权：`internal/credentials/store.go`、`internal/host/host.go`；这次复用 credentials，不扩展模型 OAuth。
- 主会话创建/准备：`internal/controller/controller.go`、`internal/host/main_session.go`、`internal/hostruntime/main_session.go`。
- 插件选择与运行边界：`plugin/types.go`、`internal/controller/plugins.go`、`internal/plugins/manager.go`。
- JSON 原子写入：`internal/localstate/store.go`；定时预留目录：`internal/host/host.go` 中 loadReservations。

## 8. 实现与维护操作

- `internal/accountsettings` 实现配置 Store、模型及 provider 设置接口和卷内迁移器；模型/搜索/图片更新生成 `model/key-<UUID>`、`web-search/key-<UUID>`、`image-generation/key-<UUID>`。示例中的 `endpoint-<UUID>` / `provider-<id>` 是首次迁移使用的稳定标识，用于安全重试；两者都不是服务 URL。
- Host 的 `account_settings.go` 负责主会话、会话归属、发消息前的选模检查及主动服务设置；`account_plugins.go` 直接复用现有插件 Manager。Controller 只转发这些请求。
- Controller 启动不扫描或拦截旧账号。账号启动或代理请求只检查该账号的旧字段名，不读密钥；发现旧格式时返回 HTTP 409 `legacy_account_settings`。状态查询、停止 Host 和其他账号不受影响。客户端通过 Controller 的 `GET /v1/host` 检查账号是否存在，再请求启动 Host，不依赖 Host 已在线。
- Docker 维护命令先确认账号 volume 存在，使用配置中的新 Host 镜像运行离线 helper；数据经 stdin 传入，禁用 helper 网络。apply 会拒绝仍被运行中容器占用的账号卷。维护者仍须停止旧 Controller，命令无法替代跨进程停写。
- NAS 维护命令在已有 NAS 挂载的维护机器/容器中运行，指定 `--nas-root /mnt/nas/kami`；该根目录下必须已有账号目录。不会为此创建临时 ECI 或挂载到错误的临时容器层。

```sh
# 使用新二进制、新 Host 镜像和原部署配置；dry-run 不修改文件或 Redis。
controller migrate-user-settings --env-file /config/deployment.env --config /config/runtime.yaml --dry-run
# 维护停写、等待 idle 并停止 Host 后执行。
controller migrate-user-settings --env-file /config/deployment.env --config /config/runtime.yaml --all --apply
```

每个账号的私有备份写到 `.dsh/development-backups/account-settings-<UTC>/`，包含 `redis-fields.json`、已有凭据/配置、旧定时选模记录和 `files-existed.json`。回退时只恢复备份的 8 个 Redis 字段；依据 files-existed 恢复或移除本次创建的配置/凭据文件。保留旧镜像到重新开放流量前验收结束。

验证覆盖：JSON 不含服务密钥、公开响应不含密钥、重启恢复、并发更新、密钥切换失败及清理失败、迁移凭据冲突/中断重试/清理后重试、原插件 refs/records 保留、Host 缺配置的旧卷保护；Docker 集成覆盖真实 Redis 清理、选模切换、主会话、主动服务和 Space 完整交互。模型调用使用本地夹具。

### 本地验收记录

2026-11-29 完成两个原测试账号的备份、离线迁移和新 Controller/Host 部署。验证主会话 ID、各模型端点及主会话选择、插件版本与开关、Space 发布源码和 JSON 数据均保留；原 clients 数据未被迁移修改。已有模型密钥进入 credentials，account.json 中不包含密钥明文。没有凭据的账号不创建空凭据文件。

- `go test ./...`、相关模块 `go test -race`、`make vet check` 通过。
- Docker 实测 Redis 清理/重试、模型切换和 Host 替换、主动服务、Web 主会话及 Space 创建/修改/外部动作/刷新流程通过。最后一轮重新验证选模和主动服务通知链路。
- 插件目录首次网络请求曾失败，使用现有 prepare 重试完成；启用账号恢复运行，停用账号保留停用状态。
- 本次验证只调用本地模型夹具，无真实付费模型请求；未添加模型 OAuth，未更新客户端版本。
- 私有验收结果在 `test-results/account-settings/deployment.json`，完整测试日志在忽略的 `.local/account-settings-*.log`。升级前的镜像和各卷内私有备份均保留。
