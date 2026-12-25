# Space 应用引擎

本文保留旧 Space 命名的实现背景；当前 App 接口与构建说明见 [Kami Apps](kami-apps-plan.md) 和 [平台参考](../internal/host/skills/app-builder/references/platform.md)。业务数据已改为集合记录，旧单对象接口不再可用。

Space 接收普通静态应用的完整构建目录。项目集中在 workspaces/spaces/<spaceId>，与会话无绑定。Agent 自行组织项目、选择构建工具并根据任务预览和检查；平台不编译 TSX，不规定项目内部结构，也没有候选构建、发布前预览服务、版本历史、回滚或管理页面。不实现旧数据迁移。

## 发布与运行

Agent 用 `space({operation:"publish",id,sourcePath:"项目产物目录"})` 发布。目录需要 index.html；其他文件按相对路径原样复制。普通 App、小游戏、自带图片/视频/字体/模型使用同一机制。512 MiB / 4096 文件是整个输出目录的存储边界，不按资源业务用途分流。

磁盘中 apps/<spaceId>/current 指向唯一当前应用目录。发布先复制完整目录并同步，随后切换当前指向；失败保留当前应用。替换后清理旧目录，不保存发布历史。应用文件清单、校验和、版本号和包体不写入 SQLite。目录 SQLite 保留 App 名称/类型/显示属性、SDK 上传索引和媒体处理状态；业务记录保存在每个 App 的 records.sqlite 中。不保存会话绑定、Agent 动作、请求执行或定时刷新记录。

GET /v1/spaces/{id}/view 返回列表元数据、应用入口 HTML 和记录位置；GET /v1/spaces/{id}/application 返回当前入口。引擎在入口前注入现有 SDK 桥接，Web/桌面使用沙箱 iframe，手机使用隔离 WebView。客户端为入口配置应用文件基址和限定路径的 CSP；代码、动态模块、CSS、字体、视频及模型关联文件从 /v1/spaces/{id}/app/{account}/{path...} 加载，保持普通相对路径。这个路径的账号标识仅用于只读文件路由，沿用现有账号选择语义，不是新认证机制。文件接口支持 HEAD、Range、缓存再验证和跨源读取；HTML 文件本身不能作为 Controller 同源脚本页面运行。

开发项目保留在独立的 workspaces/spaces/<spaceId> 目录，create/inspect 返回 projectPath，任意会话的 Agent 均可继续维护，export_app 导出一个包含源码、记录和上传文件的 ZIP。产物使用相对部署基址，例如 Vite 的 --base=./；这是普通子路径静态部署所需的配置。

## 依赖

Host 在 /usr/share/kami/spaces/node_modules 提供 React/ReactDOM 19.3.1、Three.js 0.187.0、Vite、TypeScript、类型声明及 @kami/spaces。Host 启动时在workspaces/spaces 目录建立普通 node_modules 链接；子项目通过标准 npm/Node 查找规则直接使用，项目自己的 node_modules 优先。Vite/tsc 位于 PATH。它们是可复用开发依赖，构建工具和项目结构由 Agent 选择。Three.js 核心和 addons 都由普通项目构建，不增加专用模型资源 SDK。模型、贴图、解码器由项目自己的构建方式收齐。

## 三条内容路径

1. 应用内容：Agent 决定如何纳入项目，由普通构建工具输出，发布时目录原样复制。
2. Space 页面上传：现有 assets.pick SDK 固定执行选择、上传和独立磁盘保存，返回 assetId。应用决定如何把引用写入集合记录；上传不修改应用、不触发 Agent。
3. 会话附件：维持原有会话机制。Agent 按用户请求将附件用于项目或显式 import_asset，不自动转换。

SDK 上传原件仍在 assets/<spaceId>/<assetId>/original；缩略图和转码播放文件也在磁盘。SQLite 的文件记录服务于原名下载、媒体处理与重试，不决定资源的业务归属。应用自己的文件不进入此资源库。

## SDK 与客户端

SDK 只提供普通数据读写、状态订阅和上传文件能力。subscribe 是前端按需读取现有数据状态，不唤起 Agent。没有 Space 专属 Agent 动作、定时刷新、动作执行记录或会话绑定。Kami 自身主动服务保持独立。

客户端保留目录、打开应用、置顶和删除。没有管理页面、来源会话入口、候选构建、平台预览服务、发布历史、回滚或备份。聊天卡片只携带 Space ID，可以出现在任意会话中；它不建立 Space 所属会话关系。

开发指导保留手机优先、按需预览与检查，方法由 Agent 自行选择。

业务数据通过 `app.records.collection(name)` 的 put、patch、get、list、delete 和 watch 访问。修改只提交编辑的字段，Host 按字段合并，删除优先，changeId 保证重试不重复应用。客户端持久保存离线队列；本地保存不表示 Host 已同步，拒绝原因和重试由 Kami 显示。Agent 使用 query 读取记录、write 批量修改；超过 20 条删除等待用户批准。发布不改变记录，导出包含记录。见[后台推进](proactive-discovery-plan.zh-CN.md)。
