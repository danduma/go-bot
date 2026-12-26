# Kami 移动端

Expo SDK 58 / React Native 项目，运行在 iOS 和 Android 上。用同一个账号连接 `kami` Controller，即可打开会话、查看 Host 文件和定时任务，并配置模型、网页搜索和图片生成。

## 本地运行

准备 Node.js 22.13 或更新的兼容版本，以及 iOS 的 Xcode 或 Android 的 Android Studio 和 SDK。先按仓库根目录的部署说明启动 Controller，再在仓库根目录执行以下命令。

```sh
cd mobile
npm ci
npm run ios
# 或者
npm run android
```

开发时可运行 `npm start` 重新启动 Metro。Expo 生成的原生工程由 `app.json` 配置。使用实体设备时，连接或启动设备后运行 `npm run ios -- --device` 或 `npm run android -- --device`。iOS 实体设备需要在 Xcode 中配置签名。

### 重新生成工程和打包

在 `mobile/` 运行 `npx expo prebuild --clean`，从 Expo 配置重新生成 Android 和 iOS 工程。两端的应用 ID 都是 `com.kami.mobile`。原生配置应写入 `app.json`，这样重新生成时会保留 Android Release 的 R8 设置和连接配置。

在 `android/` 运行 `./gradlew :app:assembleRelease -PreactNativeArchitectures=arm64-v8a` 可生成 ARM64 Release APK。发布时用 Android SDK 的 `zipalign -P 16` 对齐、再用 `apksigner` 签名，最后验证签名和对齐。发布密钥保存在项目的本地忽略目录 `.local/signing/android/`，不能提交到 Git。

### 与桌面端一起发布

在维护者的 Mac 上从仓库根目录运行 `bash scripts/release-clients.sh <Tag>`，构建
macOS 和 Android，加入预先在 Windows 上构建的安装包，全部验证后创建或更新一份
**草稿 Release**。工作区必须干净，当前提交必须已推送。Tag 名称不限格式，也不要求与
包版本对应。完整步骤和变量见[桌面端发布说明](../desktop/README.md#publishing-a-client-release)。

所有客户端版本保持一致，发布脚本从 `desktop/package.json` 的 `version` 读取主版本，
并校验 `mobile/package.json`、`mobile/app.json` 和 `frontend/package.json` 一致。
更新版本时也要同步三个客户端的 `package-lock.json` 根版本。移动构建号以
`mobile/app.json` 为准；每次发布时分别递增 Android 的 `android.versionCode`
和 iOS 的 `ios.buildNumber`。
Expo Prebuild 会将 `expo.version` 同步到 iOS 展示版本和 Android `versionName`，
将 `android.versionCode` 和 `ios.buildNumber` 写入对应工程，但不会自动递增构建号。
两端构建号不要求相同；iOS 同一展示版本再次上传 TestFlight / App Store 时应
使用新的构建号，Android 升级应增加 `versionCode`。构建号与统一展示版本分开管理。
项目包名分别是 `kami-desktop`、`kami-mobile`、`kami-web`。
Release 标题自动生成为 `Kami v<版本>`，例如 `Kami v0.0.4`，与手动输入的 Tag 独立。

发布需要 Node 24、JDK 17、Android SDK 37 / Build Tools 37.0.0 和
React Native 0.88 对应的 NDK 27.1.12297006。先运行类型检查和测试，执行
`expo prebuild --platform android --clean --no-install` 生成临时工程，再构建 ARM64
Release APK。`with-unsigned-android-release` 插件确保 Release 不使用 Expo 模板的
调试签名，开发用 Debug 签名保持可用。随后用既有发布密钥签名，并验证包名、
版本、架构、非调试模式、证书 SHA256 和 16KB ZIP 对齐。

运行前设置以下环境变量：

| 名称 | 内容 |
| --- | --- |
| `ANDROID_HOME` | Android SDK 目录 |
| `ANDROID_KEYSTORE_PATH` | **既有 Android 发布 keystore** 的路径 |
| `ANDROID_KEYSTORE_PASSWORD` | keystore 密码 |
| `ANDROID_KEY_ALIAS` | 既有发布密钥 alias |
| `ANDROID_KEY_PASSWORD` | 该密钥密码，即使与 keystore 密码相同也需设置 |
| `ANDROID_SIGNING_CERT_SHA256` | 既有发布证书的 SHA256 指纹，64 位十六进制，可带冒号 |

必须沿用之前发布 APK 的密钥，不能生成新密钥替代，否则已安装用户无法覆盖升级。
可以对之前正式分发的 APK 运行 `apksigner verify --print-certs <旧APK>`，从
`certificate SHA-256 digest` 行获取公开证书指纹；不要用 APK 文件自身的
SHA256 替代证书指纹。缺少配置、证书不匹配或签名/对齐失败时，本次 Release 组装失败。
keystore 和密码不会写入产物。

产物为 `kami-<Android版本>-android-arm64.apk` 和对应的 `.verification.json`，
与桌面安装包一起附在草稿 Release 中，统一的 `SHA256SUMS` 包含所有产物。
安装 APK 时允许浏览器或文件管理器安装来自此来源的应用；安装后在 App 中填写
手机可访问的 Controller 地址。当前不生成 AAB、不上传 Google Play，也不构建 iOS。

`with-shared-source-inputs` 配置插件会把共用的 `frontend/src` 纳入 Android JavaScript 打包任务的输入，修改共享文案、会话投影或授权交互后，增量 Release 构建也会更新包。Metro 的 React 映射和 TypeScript 路径使用移动端自己的依赖，无需另外安装 Web 的 node_modules。

TypeScript 中的 React 路径只指向类型声明；`experiments.tsconfigPaths=false` 避免 Metro 把声明文件当成运行时代码。运行时通过 `metro.config.js` 解析实际 React。

连接页有三种登录方式：

- **扫码**：扫描电脑上 Kami 显示的二维码。点按后才会请求相机权限。
- **连接字符串**：粘贴电脑上 Kami 生成的 `kami-pair:v1:…`，内容与二维码相同。连接码只能使用一次，很快过期。
- **手动**：填写 Controller 入口地址、已有账号名和密码。地址省略 `http://` 或 `https://` 时使用 HTTPS；本机和局域网地址如果只提供 HTTP，会自动改用 HTTP。

App 只连接已有账号，不能创建账号；请先在电脑上的 Kami 中创建。账号在「我的 → 模型」设置端点和默认模型后即可发送第一条消息。iOS 模拟器可直接填同机的 `http://127.0.0.1:8080`。

## 手机连接

通过 Tailscale 连接时，从 [Tailscale 官方下载页](https://tailscale.com/download) 给电脑和手机安装客户端。两端登录同一个 Tailscale 账号，确认设备在线后，在电脑上启动 Serve，再将输出的完整 `http://…ts.net:8081` 地址填入 App。 [图文步骤](../README.zh-CN.md#手机通过-tailscale-连接)

如果已有受访问控制的 HTTPS 入口，在 App 中填入该入口地址即可。 [代理配置](../docs/configuration.md#runtime-storage-and-entry)

## 使用

- **会话**位于导航中间。登录或冷启动直接进入账号固定的主会话，首次显示一条持久化欢迎消息。主会话固定在抽屉顶部且不可归档。首次自动安装并启用 OfficeCLI 和 agent-browser，安装期间仍可配置模型。发送消息或新建普通会话前检查模型配置，失败时保留草稿。左上角可新建、切换与归档会话，右上角可逐层浏览 Host 的 `/root/harness`。输入框可切换端点与模型。附件选择后先加入草稿，点发送后随消息上传。
- **任务**可创建、编辑、暂停、恢复或立即运行 Host 上的定时任务，查看下次运行和最近一次投递时间，并打开对应会话查看执行结果。
- **我的**可配置模型、搜索和生图供应商。点击头像可从图库选择或拍照，头像按账号名保存在设备上。语言可在此切换英文、简体中文、繁体中文、西班牙语、日语、巴西葡萄牙语、法语、德语和韩语，重启后保留。首次启动匹配受支持的系统语言，无法匹配时使用英文。iOS 日期选择器采用所选界面语言，其他系统原生弹窗使用系统语言。点击 `Stop Host` 调用 Controller 停止当前账号的 Host，完成后返回连接页。

从系统导入的图片和文件会保存在 App 的本地库。会话中的交付文件要点下载才会存入本地文件区。聊天框中点「＋」进入「图片」或「文件」，这两个本地库在同一 App 安装内共用，切换会话或账号仍可访问。多选后可添加到草稿、通过系统分享面板发送到其他 App，或从本地库删除。会话图片可点开全屏预览，长按「保存图片」同时存入 App 和手机图库。从 App 本地图片库删除时只删除 App 内的副本。

来自同一账号和同一个 Host 路径的交付文件共用一个本地条目。再次下载会刷新副本。同名文件如果来自不同路径，会各自保存原文件名，并在文件列表里显示保存时间。

## 开发检查

```sh
npm run typecheck
npx expo install --check
npx expo export --platform ios --platform android
```

移动端与 Web 共用会话事件投影，并复用 [Controller HTTP API](../docs/api.md)。定时任务的状态、规则和历史由 [Host Schedule](../docs/schedule-parity-plan.zh-CN.md) 管理。设计参考与原型见 [设计说明](design/README.md)。

### Plugin OAuth callback reception

Native builds automatically link `modules/oauth-loopback`. Desktop and Mobile
receive X/GWS callbacks locally and submit them through the Host authorization
API. Web and Expo Go retain manual submission. Update the Host and clients together
with these plugin versions so they can render the new callback prompt. The local module requires a new native build, not just a JS update.

For local regressions, build the simulator app and run
`node mobile/scripts/oauth-ios-smoke.cjs` from the repository root. Set
`OAUTH_IOS_APP` if the `.app` lives elsewhere. This uses a booted **QA simulator**,
sets its Kami connection to a synthetic local fixture, and requires CocoaPods'
`xcodeproj` gem (`OAUTH_RUBY`/`OAUTH_GEM_HOME` can select its Ruby installation).
No personal account or model is used.

For Android, install the built APK on a dedicated emulator and run the local
fixture with `node desktop/scripts/oauth-loopback-fixture.cjs`, then
`node mobile/scripts/oauth-android-smoke.cjs`. The Android script intentionally
clears Kami's data on the selected QA emulator (`OAUTH_ANDROID_SERIAL`, default
`emulator-5580`); it refuses a physical-device serial. Both flows cover automatic
submission, browser cancellation, retry and a root-path callback used by GWS.

### Coding agents on a phone

`mobile/scripts/agents-android-smoke.cjs` signs in, follows tasks and answers requests against a synthetic
Host. It runs only in a test app of its own, `com.kami.mobile.qa`, so an installed Kami stays as it is. Build
that app in `mobile/android` with
`./gradlew :app:assembleDebug --init-script ../scripts/agents-native-qa.gradle -PreactNativeArchitectures=arm64-v8a`,
install it on the phone for tests, and run
`AGENTS_ANDROID_SERIAL=<serial> node mobile/scripts/agents-android-smoke.cjs`.
