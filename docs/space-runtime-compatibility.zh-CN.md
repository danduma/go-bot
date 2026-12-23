# Space 的最小隔离与普通网页能力

本次调整让 Space 正常使用内存资源、内嵌资源和 JavaScript/WASM 库，保留现有的页面隔离和 SDK 数据归属。没有为每种图片、模型或解码器增加权限审批。

## 已调整的限制

| 内容 | 原行为 | 当前行为 |
| --- | --- | --- |
| `fetch(blob:...)`、`fetch(data:...)` | 被资源来源规则阻止 | 允许 |
| Blob / Data 音频、视频 | 被媒体来源规则阻止 | 允许 |
| Blob 字体 | 被字体来源规则阻止 | 允许 |
| `eval` / `new Function` | 被执行规则阻止 | 允许应用内部正常使用 |
| WASM | 已允许，但部分库的 JS 包装函数仍被阻止 | WASM 和对应 JS 包装均可运行 |
| JS、WASM、模型等响应 | 全部套用只适用于文档的禁止执行规则 | 非文档资源不再附加该规则 |
| 直接打开应用 HTML、SVG、XML | 隔离并禁止它取得主程序来源 | 保留 |
| 桌面应用文件代理 | 使用主界面规则覆盖 Host 的响应规则 | 文档保留 Host 隔离；普通资源不套主界面文档规则 |

Web 和桌面主界面的规则一并允许本地资源和动态 JS。原因是 `srcdoc` 页面还会继承主界面的限制，仅修改 Space 自身的规则不能解决兼容问题。

这些修改没有开放任意外部服务器、主界面 DOM、系统命令或本地文件。Space 的网络来源仍限定到自身应用目录和本地数据 URL；图片、媒体另保留已有的 SDK 上传资源来源。

## 保留的简单边界

1. Web/桌面继续使用不授予同源权限的 iframe。网页不能直接读取 Kami 主页面。
2. 主程序接收 SDK 请求时使用自己持有的 Space ID。页面提交其他 ID 或后台路径不会改变数据归属；预览仍只读。
3. 桌面继续关闭 Node 集成、启用上下文隔离和 Chromium 沙箱；移动端继续关闭任意文件读取及共享 Cookie。
4. 不额外开放原生能力。一般网页本来就没有执行电脑命令、随意读取文件的权限。

`blob:` / `data:` 是本地内容的寻址方式，不是授予上述权限的机制。内容可以是图片、音频、字体或代码；允许应用处理它们，不等于授予主程序权限。

## 真实浏览器核验

本地测试页面同时运行旧规则、修改后的规则和几个单变量对照。当前验证浏览器为 Chromium 157。主页面也使用修改后的 Web 主界面规则，避免只测了一个没有父级限制的孤立页面。

已验证修改后的环境能够完成本地数据读取、Blob 音频和字体加载、动态 JS、WASM、经典 Blob Worker 及 WebGPU adapter 创建；读取父页面继续失败。已有 SDK 测试验证数据归属、任意能力拒绝及只读预览。

完整游戏的模型、内嵌贴图和 Basis 解码器已恢复原始文件，不再为资源来源规则改写解码器或拆出 GLB 贴图。聊天卡片使用静态预览，避免每个卡片启动一个 3D 世界。

## 仍需区分的浏览器行为

模块 Worker 在不具有普通来源的 iframe 中仍会失败，删除资源规则也不能解决。本地独立来源对照能够运行模块 Worker；经典 Worker 能在当前隔离环境运行。这不是“所有 Worker 都不允许”，也不能归因为仅 WebKit 存在的问题。

当前游戏使用原库已有的主线程文字生成回退，模型/贴图解码继续使用经典 Worker。若将来要让任意应用的模块 Worker、普通 localStorage 和完整页面路由都透明可用，需要为每个 Space 提供独立于主程序、也独立于其他 Space 的稳定来源，并相应修改消息来源校验。不能简单给当前同源 `srcdoc` 加上 `allow-same-origin`。

本次没有进行这个来源架构迁移，也没有宣称 Android、iOS、Electron 的全部功能等同于这份 Chromium 测试；原生端验证结果随具体测试另记。

## Android 原生验证

本次只启动 Android 17 arm64 模拟器，使用原生 Kami 调试应用和当前移动端源码。测试通过本地 Controller fixture 接入真实的 Space 发布目录、数据库和 SDK 数据接口，没有导入用户 Host。

原生 WebView 中已验证场景、角色和纹理通过 WebGL2 显示，ADB 触控能移动角色、跳跃并触发 Hardflip 动画；竖屏和横屏均可操作。横屏测试发现导航占用过多高度，现已缩减 Space 标题区并收起底部导航，测试视口由 777×194 增加至 777×287，游戏按钮完整显示；离开 Space 后正常导航恢复。

音量调整到 27% 后写入实际 Space 数据，强制关闭应用、重新进入后恢复为 27%。这是模拟器功能验证，不代表实体设备帧率；本次未测试 iOS。测试期间其他端的游戏窗口已关闭。

## 代码位置

- `frontend/src/spaces/documentMedia.ts`：应用内部资源及执行规则，Web、桌面、移动端共用。
- `internal/controller/web.go`：Web 主页面的继承规则。
- `desktop/electron/gateway.cjs`：桌面主页面规则及应用文件响应转发。
- `internal/spaces/application.go`：应用文档和普通资源的响应区别。

参考浏览器定义：[iframe 隔离](https://developer.mozilla.org/en-US/docs/Web/HTML/Reference/Elements/iframe)、[脚本执行规则](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/Content-Security-Policy/script-src)、[连接来源](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/Content-Security-Policy/connect-src)。
