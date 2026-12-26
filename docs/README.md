# Documentation

[English README](../README.md) · [简体中文 README](../README.zh-CN.md)

## User and developer guides

| Guide | Contents |
| --- | --- |
| [Configuration](configuration.md) | Deployment profiles, validation and per-account settings |
| [Deployment](deployment.md) | Docker and ECI, image caches, storage and image publication |
| [Troubleshooting](troubleshooting.md) | Startup, connectivity and account settings |
| [HTTP API](api.md) · [OpenAPI](../api/openapi.yaml) | Accounts, sessions, streaming, files, permissions and plugins |
| [Architecture](architecture.md) | Controller, Redis, Host, Go composition and storage |
| [Kami Apps](apps.md) | App runtime, per-app SQLite databases, market isolation, and evolution from Spaces |
| [Extending capabilities](providers.md) | Model, runtime, search and tool adapters |
| [Plugin accounts](plugin-account-setup.md) · [Google application setup](google-workspace-app-setup.md) | Configure plugin services and OAuth applications |
| [Channels](channels.md) | Kami in Telegram, Slack and Discord: setup, groups, access and limits |
| [Connections](connections.md) | Mail, calendars, files, tasks and code: services, access, search and reused skills |
| [Agents](agents.md) | Codex, Claude Code, Antigravity and OpenCode: accounts, updates, quota, tasks and tests |
| [Upstream compatibility](compatibility.md) | Session format, behavior references and fixture verification |
| [Contributing](../CONTRIBUTING.md) | Source development and verification |
| [Frontend development](../frontend/README.md) · [Mobile development](../mobile/README.md) | Develop and customize the supplied clients |

## Design documents

- [Plugin OAuth callback reception](plugin-oauth-loopback-plan.zh-CN.md): native client reception, expiry and retry; Web keeps manual submission.

Design documents describe responsibilities, data contracts and interactions. Their
status notes distinguish implemented behavior from proposals. For current setup
commands, use the guides above. Kami Apps were called Spaces before December 2026,
and the older plans still use that name.

| Design | Contents |
| --- | --- |
| [Controller and Redis](redis-multi-host-controller-plan.zh-CN.md) | Account data, multiple Hosts and synchronous lifecycle requests |
| [Container distribution](container-release-plan.zh-CN.md) | Separate GHCR images, installer and Docker/ECI startup boundaries |
| [Build plan](superpowers/plans/2026-12-25-kami-build-plan.md) | Start here: every task of the CLI, memory, Apps and chat plans in one order |
| [Chat experience](chat-experience-plan.md) | Fast answers with a background checker, reactions, in-chat cards, connectors and speech |
| [Bot avatars](bot-avatars.md) | Kami's animated bot: looks, choices, states and morphing |
| [Companion avatars](companion-avatars-plan.zh-CN.md) | Replaced by bot avatars; kept for the history of the earlier character images |
| [Main chat and first run](main-chat-and-first-run-plan.zh-CN.md) | Main Session, greeting, model checks and default plugins |
| [Agent Presets](agent-preset-go-plan.zh-CN.md) | Implemented Go registry, immutable bindings and per-Agent capability composition |
| [Host-owned user settings](host-account-settings-plan.zh-CN.md) | Implemented Redis boundary, Host JSON settings, credentials and migration |
| [Model OAuth](model-oauth-plan.zh-CN.md) | Implemented Host authorization, ChatGPT plan access, credentials and multi-client UX |
| [Models and sessions](model-settings-and-session-routing-plan.zh-CN.md) | Endpoint settings and per-session model selection |
| [Session projections](session-projection-parity-plan.zh-CN.md) | Upstream projection design, full-history scan audit and staged restoration plan |
| [Model protocols](anthropic-model-protocol-plan.zh-CN.md) | OpenAI/Anthropic adapters and protocol selection |
| [Long-term memory](hermes-agent-memory-design.zh-CN.md) | Memory files, prompt integration and SQLite FTS5 recall |
| [Memory runtime context](memory-runtime-context-plan.zh-CN.md) | Saved facts as runtime snapshots, fixed system guidance and preset controls |
| [Schedules and workspaces](schedule-parity-plan.zh-CN.md) | Delivery, working directories and archival |
| [Conversations, topics, apps and agents](conversations-and-agents.md) | Proposal: one Kami, one conversation per place, bots as running tasks, approvals, and how four plans fit together |
| [How you talk to Kami](how-you-talk-to-kami.html) | Interactive drawing of the above: chats, bots, app chats, and a comparison with five other products. Open it in a browser |
| [Kami Apps](kami-apps-plan.md) | Proposal, with the rename from Spaces done: offline builds on the phone, per-app records, native shell, in-app changes with undo, live dashboards |
| [Public app market](public-spaces.zh-CN.md) | Public repository, Release CI, Host installation and cross-platform market |
| [Apps implementation](spaces-implementation.zh-CN.md) | Host data and APIs, React publishing, cross-platform containers and app-builder Skill |
| [App media](space-media-plan.zh-CN.md) | Application-owned files and separate SDK uploads |
| [App JSON storage](space-json-storage-plan.zh-CN.md) | One JSON document, whole saves, gzip storage and shared tool-output handling |
| [Apps complete personal workflow](spaces-complete-flow.zh-CN.md) | Independent projects, normal builds, publication and SDK data |
| [App design references](space-design-references.zh-CN.md) | Original awesome-design-md workspace references, initialization and retired design-Skill cleanup |
| [App chat cards](space-chat-cards.zh-CN.md) | ID-only show_app, shared client cache and read-only chat previews |
| [App execution](space-execution-plan.zh-CN.md) | Independent app projects, normal application tooling and no chat binding |
| [App runtime compatibility](space-runtime-compatibility.zh-CN.md) | Local buffers, JS/WASM execution, document isolation and browser verification |
| [Proactive assistance](proactive-discovery-plan.zh-CN.md) | Background context, wake decisions and main-chat delivery |
| [Proactive experience evaluation](proactive-service-real-world-test-plan.zh-CN.md) | Planned week-long multi-session history and real-model observation from the user's perspective |
| [Permissions and approvals](permission-parity-plan.zh-CN.md) | Per-session execution permissions and human approval |
| [Live browser previews](browser-streaming.md) | Shared plugin browser sessions, RPC/SSE protocol and page-local cards |
| [Host event stream](host-event-stream-plan.zh-CN.md) | Shared client stream and in-chat questions/approvals |
| [Business plugin system](host-bridge-plugin-system-plan.zh-CN.md) | Cordis, asynchronous Host Bridge and Go core services |
| [Default capability plugins](agent-browser-officecli-plugin-plan.zh-CN.md) | agent-browser/OfficeCLI installation, activation and Skills |
| [Plugin installation and runtime upgrades](plugin-runtime-upgrade-plan.zh-CN.md) | Installation checks, success-only account records, one background restore attempt and unified progress |
| [X and Google Workspace](x-google-workspace-plugin-plan.zh-CN.md) | CLI/MCP integration and plugin authorization |
| [Gemini API CLI](gemini-api-cli-plugin-plan.zh-CN.md) | API-key configuration, media tools and Agent integration |
| [Web search and fetch](web-tools-parity-plan.zh-CN.md) | Provider boundaries, formatting and bounded output |
| [Web UI](web-lumeo-redesign-plan.zh-CN.md) | Navigation, themes, typography and interaction |
| [Chat images and tools](chat-media-display-plan.zh-CN.md) | Image groups, scrolling and presented-image previews |
| [Chat videos](chat-video-display-plan.zh-CN.md) | Inline playback, fixed video frames, fullscreen viewing and HTTP range reads |
| [Streaming text](stream-text-playback-plan.zh-CN.md) | Progressive display across Web and mobile |
| [Markdown and attachments](markdown-and-demo-refresh-plan.zh-CN.md) | Tables, code, copying, attachment order and demos |

## Showcase

[Showcase assets](showcase/) contains the real demo GIFs and images referenced by
both READMEs. Chinese and English demos are retained alongside their source
screenshots.

## Licensing

[AGPL-3.0 License](../LICENSE) · [Third-party notices](../THIRD_PARTY_NOTICES.md) · [Security policy](../SECURITY.md)

## Development checks

Run from the repository root:

```sh
make test vet check
make race
make build-web
npm --prefix frontend test
make image image-controller
./scripts/smoke-image.sh
RUN_DOCKER_INTEGRATION=1 go test -tags webui ./tests/integration -v
python3 scripts/smoke-cli.py
```

Docker checks require Docker to be running. Real cloud and third-party service
checks additionally need the deployer's own configuration and credentials.
