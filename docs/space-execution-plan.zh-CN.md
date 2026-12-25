# Space 独立项目与普通应用发布

Space 项目位于 workspaces/spaces/<spaceId>，共享 spaces/node_modules。Space 不归属任何会话；任意会话的 Agent 可以维护同一项目。没有独立 Space Agent，也不把 Space 的执行绑定到某个普通会话。

Agent 使用普通工具自主开发、构建和检查，space 工具只发布完整构建目录。space-builder 保留手机优先、按需预览与检查的指导，不固定验证流程。

SDK 提供集合记录的读写、watch 和文件上传等普通能力，记录保存先写入持久离线队列再同步 Host；没有唤起 Agent、Agent 动作记录或定时后台刷新。Kami 的后台主动服务保持原有职责。

具体实现见 [应用引擎](spaces-implementation.zh-CN.md) 和 [开发参考](../internal/host/skills/app-builder/references/platform.md)。
