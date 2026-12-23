Space 的默认设计资料使用 [VoltAgent/awesome-design-md](https://github.com/VoltAgent/awesome-design-md) 原始文档，作为普通工作文件使用。

Host 镜像构建时，Dockerfile 的独立 `design-references` 阶段通过 Git ADD 获取上游 main 分支的最新内容。Git 来源按当前提交解析，内容不变时可以复用缓存；无需使用会被普通 RUN 层缓存跳过的 git clone。构建方式见 [Docker 官方说明](https://docs.docker.com/reference/dockerfile/#adding-files-from-a-git-repository)。仓库不保存上游文档副本，Go 二进制不嵌入这些资料。

镜像只复制原始 README.md、LICENSE 和 design-md/，统一放在：

```text
/usr/share/kami/design/awesome-design-md/
```

Standard 通过 space-builder 获知上述通用目录，并按需读取原始文档。资料不再复制到独立 Agent 或每个会话的工作目录。运行时不联网拉取；Host 下次构建时更新镜像资料。

Agent 根据用户目标自行选择是否阅读、阅读哪些文档以及如何用于设计；不把全部文档放进上下文，不指定品牌、模板或设计步骤。space-builder 负责 开发环境、SDK、JSON 保存和普通静态目录发布接口。

Docker 测试验证镜像中索引、许可和设计文档存在、Skill 指向正确通用目录，以及替换 Host 后资料继续可读且不创建专属会话或资料副本。测试不依赖固定的上游文档数量，也不调用模型。
