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
| [Extending capabilities](providers.md) | Model, runtime, search and tool adapters |
| [Team CLI collaboration](../internal/team/cli/skills/team-collaboration/SKILL.md) | Built-in agent guide: role recipes, messaging, questions, public replies and error handling; also available through `kami team skills get team-collaboration` |
| [Plugin accounts](plugin-account-setup.md) · [Google application setup](google-workspace-app-setup.md) | Configure plugin services and OAuth applications |
| [Channels](channels.md) | Kami in Telegram, Slack and Discord: setup, groups, access and limits |
| [Connections](connections.md) | Mail, calendars, files, tasks and code: services, access, search and reused skills |
| [Upstream compatibility](compatibility.md) | Session format, behavior references and fixture verification |
| [Contributing](../CONTRIBUTING.md) | Source development and verification |
| [Frontend development](../frontend/README.md) · [Mobile development](../mobile/README.md) | Develop and customize the supplied clients |

## Design documents

- [Plugin OAuth callback reception](plugin-oauth-loopback-plan.zh-CN.md): native client reception, expiry and retry; Web keeps manual submission.

Design documents describe responsibilities, data contracts and interactions. Their
status notes distinguish implemented behavior from proposals. For current setup
commands, use the guides above.

| Design | Contents |
| --- | --- |
| [Team CLI coordination](team-cli-coordination-plan.zh-CN.md) | Complete target design: persistent coordinator, CLI messaging and questions, shared room projection, dynamic private chats and engine boundaries |
| [Controller and Redis](redis-multi-host-controller-plan.zh-CN.md) | Account data, multiple Hosts and synchronous lifecycle requests |
| [Container distribution](container-release-plan.zh-CN.md) | Separate GHCR images, installer and Docker/ECI startup boundaries |
| [Chat experience](chat-experience-plan.md) | Proposal: fast answers with a background checker, reactions, in-chat cards, connectors and speech |
| [Bot avatars](bot-avatars.md) | The animated bots for the chief of staff and team members: defaults, choices, states and morphing |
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
| [Conversations, topics, apps and agents](conversations-and-agents.md) | Proposal: one Kami, one conversation per place, bots as running tasks, and how three plans fit together |
| [Kami Apps](kami-apps-plan.md) | Proposal: rename Spaces to Apps, offline builds on the phone, per-app records, native shell, in-app changes with undo, live dashboards |
| [Public Space market](public-spaces.zh-CN.md) | Public repository, Release CI, Host installation and cross-platform market |
| [Spaces implementation](spaces-implementation.zh-CN.md) | Host data and APIs, React publishing, cross-platform containers and space-builder Skill |
| [Space media](space-media-plan.zh-CN.md) | Application-owned files and separate SDK uploads |
| [Space JSON storage](space-json-storage-plan.zh-CN.md) | One JSON document, whole saves, gzip storage and shared tool-output handling |
| [Spaces complete personal workflow](spaces-complete-flow.zh-CN.md) | Independent projects, normal builds, publication and SDK data |
| [Space design references](space-design-references.zh-CN.md) | Original awesome-design-md workspace references, initialization and retired design-Skill cleanup |
| [Space chat cards](space-chat-cards.zh-CN.md) | ID-only showspace, shared client cache and read-only chat previews |
| [Space execution](space-execution-plan.zh-CN.md) | Independent Space projects, normal application tooling and no chat binding |
| [Space runtime compatibility](space-runtime-compatibility.zh-CN.md) | Local buffers, JS/WASM execution, document isolation and browser verification |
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
