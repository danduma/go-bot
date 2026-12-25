# Space 内容与资源

当前实现以 [Space 应用引擎](spaces-implementation.zh-CN.md) 和 [开发参考](../internal/host/skills/app-builder/references/platform.md) 为准。

Agent 自行开发、构建和检查普通项目，Space 直接发布完整静态目录。应用文件和 SDK 上传分别保存；业务数据通过 `app.records.collection(name)` 读写和订阅集合记录，按字段合并，删除优先，重试按 changeId 去重。客户端持久保存离线队列并显示同步失败；Agent 使用 query 和 write，导出为含源码、记录和上传文件的 ZIP。没有候选构建、版本回滚、应用备份或管理页。
