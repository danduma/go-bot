# How other assistants and open-source memory systems store, scope, select and surface memories

## 1. What is always in context, what is retrieved, who decides, and when?

### Takeaway
Shipping personal assistants have converged on a small always-loaded core plus an index or search tool, with the main model deciding what to open. Automatic injection survives mainly as a narrow, high-threshold lane. The strongest designs separate two decisions: "may I read this memory?" and "may this memory appear in the answer?"

### Cited Findings

**Source and date note (applies to all sections).** Research date 24 Dec 2026. Repositories were cloned that day and links are pinned to the commit read. Prompts marked "extracted" come from a third-party collection of system prompts, not from the vendor. They match the vendors' public docs where I could check, but the vendors have not confirmed them.

| System | Always in context | Retrieved | Who decides, and when |
|---|---|---|---|
| Claude chat | Profile, preferences, and a listing (path + one-line description) of every memory file | File bodies; past chats through search tools | Main model, by tool, during the turn. An automatic "find relevant memory" step is rolling out |
| Claude memory tool (API) | Only an instruction to look in the memory directory | Everything | Main model, at task start |
| Claude Code auto memory | First 200 lines or 25 KB of `MEMORY.md` | Topic files | Main model, on demand |
| Gemini Personal Intelligence | Not published | Gmail, Photos, past chats, Search and YouTube history | Model tool calls plus "context packing"; general queries are separated from personal ones |
| Grok Bot | `profile.md` | Older log entries, aged notes, shared user facts | Main model, by `RecallMemory` |
| Hermes Agent | `MEMORY.md` + `USER.md` (2,200 and 1,375 characters by default) | Past sessions; task knowledge in skills; optional external provider | Main model for sessions and skills; external provider prefetches automatically |
| OpenClaw | `MEMORY.md` + `USER.md` | Daily notes, transcripts | Three lanes: trigger phrases (no model call), model tool, recall sub-agent with a gate |
| Letta Code | `system/` memory files, plus file tree and descriptions | External files, skills, message history | Main model |
| Mem0 | Nothing (library) | Top-k facts | Calling app; hybrid score, optional reranker |
| Zep / Graphiti | User summary in Zep's context block | Facts, entities, episodes, communities | Automatic, from the thread's latest messages (Zep) |
| LangMem | Developer's choice of profile or collection | Collection items | Main model tool, or developer code |
| Honcho | Peer card, representation | Conclusions, messages | A separate recall agent answers questions about the user |
| Supermemory | Static + dynamic profile, optional topic buckets | Memories, document chunks | Calling app; default threshold 0.3 |
| Hindsight (2026) | Developer's choice | Facts, observations | Calling app with tag filters |

**Claude**
- Current chat memory is "a set of individual topics as you chat, rather than summarizing conversations after they end." The older version, a synthesis refreshed every 24 hours, is now labelled legacy — [Claude Help Center](https://support.claude.com/en/articles/11817273-use-claude-s-chat-search-and-memory-to-build-on-previous-context) (read 24 Dec 2026). Many third-party articles still describe the old design.
- Claude "can automatically find the saved memory that's relevant and use it in its reply." This is rolling out on Pro, Max and Ultra, and does **not** apply in projects, Cowork tasks, shared chats or incognito chats — [Claude Help Center](https://support.claude.com/en/articles/11817273-use-claude-s-chat-search-and-memory-to-build-on-previous-context)
- Extracted Opus 5.6 prompt: profile and preferences are injected in full; other files appear only as path, one-line summary and aliases, and the model opens them with a read tool — [extracted prompt, "What's already filed"](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Anthropic/claude-opus-5.6.md#L520)
- The same prompt gives a test for *opening* a file: "Whether a question calls for opening a file turns on whose question it is, not its topic." A question any user could have sent does not justify opening a file, "even when a listed file shares its topic" — [extracted prompt](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Anthropic/raw/claude-opus-5.6-raw.txt#L672)
- It also separates reading from using: "Opening a file never commits you to using it" — [extracted prompt](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Anthropic/raw/claude-opus-5.6-raw.txt#L681)
- API memory tool: the API adds "ALWAYS VIEW YOUR MEMORY DIRECTORY BEFORE DOING ANYTHING ELSE." Storage is client-side — [Claude docs](https://platform.claude.com/docs/en/agents-and-tools/tool-use/memory-tool)
- Claude Code loads "the first 200 lines or 25KB of `MEMORY.md`, whichever comes first"; topic files are read on demand — [Claude Code docs](https://code.claude.com/docs/en/memory)

**Gemini**
- Google describes "context packing" as dynamically identifying and synthesizing "appropriate pieces of information into the working memory for the model", using tool calls and dense retrieval — [Google paper, Jan 2026](https://ai.google/static/documents/building_personal_intelligence.pdf), p. 7
- "The system distinguishes between general queries without personalization and complex personal requests" — [Google paper](https://ai.google/static/documents/building_personal_intelligence.pdf), p. 12
- Since about November 2026 users can view and edit a categorised memory summary with a change history (US, paid plan) — [Engadget, 17 Nov 2026](https://www.engadget.com/2315475/google-gemini-memory-summary-see-what-remembers-about-you/)

**Grok Bot** (xAI, launched August 2026)
- Three write tiers: "profile" is "kept in mind every turn (keep it small)", "log" is dated history, "note" "fades fast" — [extracted tool schema](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/xAI/grok-bot/grok-bot.md#L1120)
- `RecallMemory` is lexical: facts sharing distinctive words rank first, then a literal substring match — [extracted tool schema](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/xAI/grok-bot/grok-bot.md#L1079)

**Hermes Agent**
- Built-in memory is always injected, so the tool restricts writes to "facts that apply to EVERY session regardless of task." Task-specific preferences go into the skill for that task, "where it loads only when relevant" — [memory_tool.py](https://github.com/NousResearch/hermes-agent/blob/02ab9d952e4d39236f5c7d88e04b5b64df03b294/tools/memory_tool.py#L379), [prompt_builder.py](https://github.com/NousResearch/hermes-agent/blob/02ab9d952e4d39236f5c7d88e04b5b64df03b294/agent/prompt_builder.py#L248)

**OpenClaw** (the clearest layered design found)
- Lane 1 needs no model call. Entries may carry trigger phrases, at most three are injected per turn, and only entries from the curated `MEMORY.md` and `USER.md` qualify. Daily notes and transcripts never do, "so unchecked content does not enter ordinary turns" — [memory architecture](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/docs/concepts/memory-architecture.md)
- A trigger match must score at least 0.65, weighted 80% phrase match and 20% search relevance — [trigger-recall.ts](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/extensions/active-memory/trigger-recall.ts)
- Lane 2 is a recall sub-agent that by default runs only when the message asks about the past *and* lane 1 found no strong match — [how active memory works](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/docs/concepts/active-memory/how-it-works.md). "Asks about the past" is detected with multilingual regular expressions, not a model — [escalation.ts](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/extensions/active-memory/escalation.ts#L6)

**Letta / MemGPT**
- The original MemGPT-style API server is retired to an archive branch; active code is Letta Code — [Letta README](https://github.com/letta-ai/letta/blob/8816d3a8516893bfdc0fa14bfb1235226012e295/README.md)
- `system/` files are always in context. The agent also always sees the file tree and descriptions, and must fetch other contents "based on name/description" — [reflection.md](https://github.com/letta-ai/letta-code/blob/e363cb4dfbb228807af82507e2b468c332956a1e/src/agent/subagents/builtin/reflection.md)

**Libraries and services**
- Mem0 open source scores semantic + BM25 + entity boost. The default semantic threshold is 0.1 and reranking is off by default — [main.py](https://github.com/mem0ai/mem0/blob/01e71093f862b7a76d83384433f7be3a955da06e/mem0/memory/main.py#L1399), [scoring.py](https://github.com/mem0ai/mem0/blob/01e71093f862b7a76d83384433f7be3a955da06e/mem0/utils/scoring.py#L60)
- Zep returns "whatever user-level context is most relevant to that thread, based on the thread's most recent messages", plus a user summary "included by default in every Context Block" — [Zep docs](https://help.getzep.com/users)
- Graphiti searches edges, nodes, episodes and communities, with RRF, MMR, node-distance, episode-mention or cross-encoder ranking — [search_config.py](https://github.com/getzep/graphiti/blob/2019b9229f3a7a32ffe1d760da53235dc66ad4f4/graphiti_core/search/search_config.py)
- Supermemory explains why an always-on profile is needed: "call me Dhravya" will never match "help me plan a trip to Japan", so names, tone and time zone must not depend on search — [user profiles](https://github.com/supermemoryai/supermemory/blob/c8e3fb6a4c624f25a635e7730823290e454ac756/apps/docs/concepts/user-profiles.mdx)
- Honcho's recall agent must "report what memory holds that bears on" a request instead of replying to it — [dialectic/prompts.py](https://github.com/plastic-labs/honcho/blob/e92899f231ba34bbf646a6a6d15c03802ad99178/src/dialectic/prompts.py)

### Inferences
- Showing the model an **index of descriptions** instead of memory bodies (Claude, Letta, Claude Code) is a cheap middle ground. The model knows a trip exists, and can check it for a clash, without the details sitting in a business chat. The description line itself can still leak, so its wording matters.
- Similarity alone is a weak gate. Mem0's 0.1 default and Zep's most-recent-messages retrieval select what is *similar*; neither tests whether it would *change the answer*.

### Gaps
- No public documentation shows how Gemini or Claude's automatic retriever scores or thresholds candidates.
- **Gemini Spark:** I found no official description of its memory. Third-party accounts conflict: [Hindsight, a memory vendor](https://hindsight.vectorize.io/blog/2026/06/15/gemini-spark-persistent-memory), says it has no persistent memory across sessions, while other guides say it keeps context.

## 2. How is memory scoped, can one scope read another, and is there a "global core plus scoped" pattern?

### Takeaway
"Global core plus scoped" is now common, and the most relevant recent designs make scope a **view or ranking signal over one shared memory**, not a wall. Honcho warns that scoping by *where* something was said does not control *what it is about*, which is exactly the travel-in-business-chat problem.

### Cited Findings

**Global core plus scoped, readable both ways**
- **Claude projects (current default).** In a project, Claude uses "the project's memory alongside your memory from chats outside of projects, but not memory from other projects." New memory goes to the project, and outside chats can reference it. Turning off "Use account memory" separates it — [Claude Help Center](https://support.claude.com/en/articles/11817273-use-claude-s-chat-search-and-memory-to-build-on-previous-context). The extracted prompt describes the off state as "separate both ways" — [extracted prompt](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Anthropic/raw/claude-opus-5.6-raw.txt#L1774). This replaces the strict isolation many articles still report.
- Raw chat search stays strictly scoped: project chats search only that project, and other chats search only non-project chats — [Claude Help Center](https://support.claude.com/en/articles/11817273-use-claude-s-chat-search-and-memory-to-build-on-previous-context)
- **Grok Bot.** Each bot has its own memory and can also write to "shared memory every assistant should know"; recall searches both by default — [extracted tool schema](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/xAI/grok-bot/grok-bot.md#L1079)
- xAI's reasoning: "Combining those histories into one large memory would make it harder to give each Bot the information relevant to its work" — [xAI, 3 Sep 2026](https://grok.com/news/designing-grok-bot)
- **Hindsight.** The default tag mode `any` returns memories with a matching tag **plus untagged/global ones**; `any_strict` drops the untagged ones; `exact` with no tags returns only the global scope — [recall API](https://github.com/vectorize-io/hindsight/blob/fc7ea87f381ddba852e4038da6d8fb1539415ec7/hindsight-docs/docs/developer/api/recall.mdx)

**One shared memory, scope as a ranking or eligibility signal**
- **OpenClaw** tags memories with a project. In search, memories matching the active project are multiplied by 1.15, those of other projects by 0.9, and untagged ones stay neutral — [project-ranking.ts](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/extensions/memory-core/src/memory/project-ranking.ts). Automatic trigger injection is strict: a tagged memory is added "only while you work in its project." `USER.md` applies everywhere — [memory architecture](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/docs/concepts/memory-architecture.md)
- OpenClaw projects are identified by Git repository or folder, not by conversational topic — [memory architecture](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/docs/concepts/memory-architecture.md)
- **OpenClaw main session.** All direct messages share one rolling "Home" conversation by default. Home receives short *notices* of new sessions and group activity rather than their content — [main session](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/docs/concepts/main-session.md). Private chats can recall one another; groups and channels never receive recalled text — [enabling active memory](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/docs/concepts/active-memory/enabling.md)
- **Meta Muse** (Sept 2026) has the same shape as the reader's design: a Main chat plus side chats made "when a topic deserves its own durable thread." Memory search from either also returns keyword matches from the main chat and personal side chats — [extracted system prompt](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Meta/muse-agent/system_prompt.md#L333), [extracted docs](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Meta/muse-agent/docs/client-surfaces.md#L238)

**Scope as a projection**
- **Honcho scopes** are named sets of sessions: "The peer keeps one representation. A scope is a **projection** of it." Sessions can belong to several scopes, and an unscoped request sees everything — [Honcho scopes](https://github.com/plastic-labs/honcho/blob/e92899f231ba34bbf646a6a6d15c03802ad99178/docs/v3/documentation/features/advanced/scopes.mdx)
- A named scope has its own reasoned conclusions. An ad-hoc list of sessions returns only explicitly stated facts, because cross-session inferences cannot be attributed to one session — [Honcho scopes](https://github.com/plastic-labs/honcho/blob/e92899f231ba34bbf646a6a6d15c03802ad99178/docs/v3/documentation/features/advanced/scopes.mdx)
- Key warning: "A scope is defined by **where a fact was said**, not what it is about… Scopes give you provenance-based privacy, not topic-based privacy." — [Honcho scopes](https://github.com/plastic-labs/honcho/blob/e92899f231ba34bbf646a6a6d15c03802ad99178/docs/v3/documentation/features/advanced/scopes.mdx)

**Hard partitions**
- **Supermemory:** each namespace has its own vector index, and v5 allows only one namespace per request; the app must merge results itself — [namespaces](https://github.com/supermemoryai/supermemory/blob/c8e3fb6a4c624f25a635e7730823290e454ac756/apps/docs/concepts/container-tags.mdx). Inside a namespace, developer-defined topic **buckets** are filled by a classifier at ingestion; the docs' own examples are `work` and `trip_planning` — [profile buckets](https://github.com/supermemoryai/supermemory/blob/c8e3fb6a4c624f25a635e7730823290e454ac756/apps/docs/user-profiles/buckets.mdx)
- **LangMem:** hierarchical namespaces such as `("acme_corp", "{user_id}", "code_assistant")`, filled at runtime — [LangMem concepts](https://github.com/langchain-ai/langmem/blob/fe6d15e70d8bb0747683be4ac251f7841d8fafad/docs/docs/concepts/conceptual_guide.md)
- **Claude Code:** one auto-memory directory per repository, shared by its worktrees — [Claude Code docs](https://code.claude.com/docs/en/memory)

**Weak or no topic scoping**
- **Zep:** "The knowledge graph does not separate the data from different threads" — [Zep docs](https://help.getzep.com/users)
- **Mem0:** scopes by `user_id`, `agent_id`, `app_id`, `run_id`. A filter on `user_id` alone also returns records that carry other IDs — [entity-scoped memory](https://github.com/mem0ai/mem0/blob/01e71093f862b7a76d83384433f7be3a955da06e/docs/platform/features/entity-scoped-memory.mdx)
- **Hermes:** built-in memory has two stores (notes and user) and no topic field; isolation is by profile — [memory_tool.py](https://github.com/NousResearch/hermes-agent/blob/02ab9d952e4d39236f5c7d88e04b5b64df03b294/tools/memory_tool.py#L379), [memory_caller_scope.py](https://github.com/NousResearch/hermes-agent/blob/02ab9d952e4d39236f5c7d88e04b5b64df03b294/agent/memory_caller_scope.py)

### Inferences
- For one main chat plus topic chats, the closest precedents are Muse (shape), Claude's connected projects (default behaviour) and OpenClaw (mechanism). A sensible composite is: an untagged core everywhere; topic-tagged memories strictly gated for *automatic* injection; and the same memories still reachable, down-ranked, through *deliberate* search.
- Tag by subject at write time, not only by originating chat. A flight mentioned in the business chat should still be tagged as travel. Honcho's warning and Supermemory's classifier buckets both point this way.
- OpenClaw's 1.15 / 0.9 multipliers are gentle (about a 28% relative gap), so they will not keep out a strongly matching off-topic memory. The real barrier is its strict trigger rule.

### Gaps
- I found no published evaluation comparing soft ranking, strict filters and prompt-only rules for cross-topic leakage in these products.
- Graphiti's community feature was not examined as a scoping mechanism beyond confirming communities are searchable and that data is partitioned by `group_id`.

## 3. How are writes decided, consolidated, superseded, forgotten and moved between scopes?

### Takeaway
Writing is moving out of the live turn into a background pass, with strict "only what the user said" rules. Background consolidation is widespread but contested: OpenClaw removed its version in December 2026 after an audit found it had promoted nothing.

### Cited Findings

**Write decisions**
- **Claude (extracted):** a background pass reviews each finished turn; the live model writes only on explicit request — [extracted prompt, "When to write"](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Anthropic/claude-opus-5.6.md#L839). The rule for every line is "did the user say this? If not, it doesn't go in the file." Search results, inferences and the model's own suggestions are excluded — [extracted prompt, "File format"](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Anthropic/claude-opus-5.6.md#L670)
- Claude also calibrates scope: a single passing mention is not filed, and "a preference keeps the scope the user gave it", so a cover-letter rule is not a rule for every reply — [extracted prompt, "Calibration"](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Anthropic/claude-opus-5.6.md#L870)
- **Hermes:** a forked reviewer runs after turns. It may save "only facts GROUNDED in this conversation" and must "never turn a one-off request into a standing preference" — [background_review.py](https://github.com/NousResearch/hermes-agent/blob/02ab9d952e4d39236f5c7d88e04b5b64df03b294/agent/background_review.py#L462)
- **OpenClaw:** the agent writes during work, and a silent turn before compaction saves important context to the daily note — [memory overview](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/docs/concepts/memory.md)
- **Mem0:** the opposite policy. "Your sole operation is ADD", and assistant messages are extracted as well — [prompts.py](https://github.com/mem0ai/mem0/blob/01e71093f862b7a76d83384433f7be3a955da06e/mem0/configs/prompts.py#L472)

**Superseding**
- **Graphiti** keeps old facts and closes their validity window. Its prompt says to "NEVER mark facts as contradicted unless the new fact explicitly makes the old fact false", and not to infer contradiction "from recency alone" — [dedupe_edges.py](https://github.com/getzep/graphiti/blob/2019b9229f3a7a32ffe1d760da53235dc66ad4f4/graphiti_core/prompts/dedupe_edges.py#L41)
- **OpenClaw** advises replacing the old preference in place in `USER.md` — [user model](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/docs/concepts/user-model.md)
- **Mem0 v3** dropped UPDATE and DELETE from extraction, so "both facts are preserved" — [migration guide](https://github.com/mem0ai/mem0/blob/01e71093f862b7a76d83384433f7be3a955da06e/docs/migration/platform-v2-to-v3.mdx). The hosted platform's "Dream" then marks old facts superseded and hides them from search by default — [Dream](https://github.com/mem0ai/mem0/blob/01e71093f862b7a76d83384433f7be3a955da06e/docs/platform/features/dream.mdx)
- **Supermemory** links facts as updates, extends or derives, and expires temporary facts ("exam tomorrow") — [graph memory](https://github.com/supermemoryai/supermemory/blob/c8e3fb6a4c624f25a635e7730823290e454ac756/apps/docs/concepts/graph-memory.mdx)

**Background consolidation ("dreaming", "sleep-time")**
- **Claude:** "from time to time" a background review links notes, merges duplicates and moves outdated lines under a History heading. Removed lines are kept up to 30 days — [Claude Help Center](https://support.claude.com/en/articles/11817273-use-claude-s-chat-search-and-memory-to-build-on-previous-context)
- **Letta Code:** a background reflection agent routes learnings between always-loaded `system/` files and on-demand files, fixes contradictions "at the source", and commits to git. Moving a file between folders changes its tier — [reflection.md](https://github.com/letta-ai/letta-code/blob/e363cb4dfbb228807af82507e2b468c332956a1e/src/agent/subagents/builtin/reflection.md)
- **Honcho:** dreams need at least 50 new conclusions, 8 hours since the last one, and 60 idle minutes. Each run records what it created and removed. The feature is marked experimental — [dreaming](https://github.com/plastic-labs/honcho/blob/e92899f231ba34bbf646a6a6d15c03802ad99178/docs/v3/documentation/features/advanced/dreaming.mdx)
- **Hindsight:** consolidation is grouped by tag scope, and each scope can have its own instructions, for example a company-wide scope that must never name a specific person or deal — [observations](https://github.com/vectorize-io/hindsight/blob/fc7ea87f381ddba852e4038da6d8fb1539415ec7/hindsight-docs/docs/developer/observations.mdx)
- **Meta Muse:** hourly memory upkeep where "newer claims supersede older ones", plus nightly dreaming — [extracted docs](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Meta/muse-agent/docs/self_improvement.md)
- **OpenClaw removed Dreaming.** Its docs say builds after stable 2026.12.15 and beta 2026.12.18-beta.1 drop it — [memory overview](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/docs/concepts/memory.md). The PR cites one workspace where "2,974 candidate appearances over 30 nights produced no recorded promotion", adding "that is one workspace, not a general estimate" — [PR #222218](https://github.com/openclaw/openclaw/pull/222218) (merged 17 Dec 2026)
- A follow-up request identifies the real gap: search can find a correction but "doesn't replace the stale directive." It proposes a periodic, user-approved diff — [issue #228058](https://github.com/openclaw/openclaw/issues/228058) (open; not a maintainer decision)

**Forgetting and moving**
- **Claude (extracted):** "stop bringing this up" is not deletion. The fact stays and a preference line records not to raise it — [extracted prompt](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Anthropic/claude-opus-5.6.md#L1105)
- **OpenClaw:** `memory forget` deletes by source session, and forgotten sessions stay out of the index even after a rebuild — [memory provenance](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/docs/concepts/memory-provenance.md)
- **Honcho:** adding a session to a scope copies its explicit conclusions in; removing it retracts them and anything derived from them — [Honcho scopes](https://github.com/plastic-labs/honcho/blob/e92899f231ba34bbf646a6a6d15c03802ad99178/docs/v3/documentation/features/advanced/scopes.mdx)
- **Supermemory:** no rename; content moves by deleting a namespace with `moveTo` — [namespaces](https://github.com/supermemoryai/supermemory/blob/c8e3fb6a4c624f25a635e7730823290e454ac756/apps/docs/concepts/container-tags.mdx)
- **Mem0 decay** is "a soft ranking bias, never a filter", scaling scores 0.3× to 1.5×, off by default — [memory decay](https://github.com/mem0ai/mem0/blob/01e71093f862b7a76d83384433f7be3a955da06e/docs/platform/features/memory-decay.mdx)

### Inferences
- Store the source chat, date and speaker with every memory. That lineage is what makes re-scoping, undo and "forget that chat" possible in Honcho and OpenClaw.
- If consolidation is added, measure useful changes per run. OpenClaw's jobs reported success while promoting nothing.
- Consolidating across topics can itself create leaks, since a merged summary mixes subjects. Hindsight's per-scope consolidation and Honcho's explicit-only rule for ad-hoc session lists are the two safeguards found.

### Gaps
- I found no product documentation of *automatic promotion* from a topic scope to the global core with stated criteria. Letta's reflection agent comes closest, but it judges by prompt.

## 4. Which systems say explicitly when NOT to use a memory?

### Takeaway
Claude, Gemini and OpenClaw have the most explicit rules, and all three shift the test from "is it related?" to "does it change this answer?" The extracted Claude prompt even includes a worked example of a trip leaking into an unrelated question.

### Cited Findings

**Claude (extracted Opus 5.6 prompt)**
- Core test: "Every stored fact Claude surfaces must earn its place: using it should change the substance of the response — what Claude concludes, recommends, or asks — not merely show that Claude remembers." — [line 1549](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Anthropic/raw/claude-opus-5.6-raw.txt#L1549)
- It guards against over-suppression in the same paragraph: "leaving out a stored fact that would change the answer is the same failure as decorating with one that doesn't" — [line 1549](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Anthropic/raw/claude-opus-5.6-raw.txt#L1549)
- On trips specifically: "A stored trip plan is a plan for a trip, not an aesthetic, a cooking style, or an enthusiasm… if the user's current message doesn't make the connection, the response doesn't either." — [line 1551](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Anthropic/raw/claude-opus-5.6-raw.txt#L1551)
- On open items: "context, not an agenda… Claude does not check in on it unprompted… or tack it onto an answer about something else." — [line 1553](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Anthropic/raw/claude-opus-5.6-raw.txt#L1553)
- Worked example: the user has a Lisbon trip planned and asks for a blender. The **bad** response adds that it will "handle Lisbon-style chilled soups for your trip prep" — [line 1724](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Anthropic/raw/claude-opus-5.6-raw.txt#L1724)
- Safety exception that keeps important clashes findable: when a fact could make an ordinary suggestion unsafe, its *description* ends with "check before" plus the kind of request, never the fact itself — [extracted prompt, "File format"](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Anthropic/claude-opus-5.6.md#L655)

**Gemini 3.1 Pro (extracted, listed as May 2026)**
- "Before generating a response, start with an empty context." A user fact may be used only if it passes every part of a "Strict Necessity Test" — [extracted prompt](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Google/gemini-3.1-pro.md#L74)
- "**Domain Isolation:** Do not transfer preferences across categories (e.g., professional data should not influence lifestyle recommendations)." — [line 79](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Google/gemini-3.1-pro.md#L79)
- "**Avoid 'Over-Fitting':** Do not combine user data points." The final checklist includes "Did I use user data when it added no specific value or context? (If yes, remove data)." — [extracted prompt](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Google/gemini-3.1-pro.md#L80)
- The extracted Gemini 3.5 Flash prompt has a much shorter version: "When user data is relevant to the request, use it to improve the response" — [extracted prompt](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Google/gemini-3.5-flash.md#L59)

**OpenClaw (published source)**
- The recall sub-agent must return either `NONE` or one short summary: "If the connection is weak, broad, or only vaguely related, reply with NONE." — [prompt.ts](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/extensions/active-memory/prompt.ts)
- Default style: "Do not return memory just because it matched the broader recent topic; return memory only if it clearly helps with the latest user message itself." If the recent topic and latest message point to different "memory domains", prefer the latest message's domain — [prompt.ts, line 73](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/extensions/active-memory/prompt.ts#L73)
- Styles run from `recall-heavy` to `precision-heavy` ("Aggressively prefer NONE") — [tuning](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/docs/concepts/active-memory/tuning.md)
- If recall fails, the model is told: "Do not assume that no relevant memory exists." — [prompt.ts](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/extensions/active-memory/prompt.ts#L28)

**Claude Code**
- An extracted 2026 prompt says that if the user says to ignore memory, "Do not apply remembered facts, cite, compare against, or mention memory content", and to verify stale records before acting — [extracted prompt](https://github.com/asgeirtj/system_prompts_leaks/blob/b0a3126c7ca92fad7a1fe1ee44acaab8292ed563/Anthropic/claude-code/claude-code-opus-4.7.md#L252)

**Weak or opposite guidance**
- **Hermes** wraps external recall with a note saying it "should inform all responses" — [memory_context.py](https://github.com/NousResearch/hermes-agent/blob/02ab9d952e4d39236f5c7d88e04b5b64df03b294/agent/memory_context.py#L209)
- **LangMem** ships with empty search instructions (`_MEMORY_SEARCH_INSTRUCTIONS = ""`) — [tools.py](https://github.com/langchain-ai/langmem/blob/fe6d15e70d8bb0747683be4ac251f7841d8fafad/src/langmem/knowledge/tools.py#L359)
- For Mem0, Graphiti and Supermemory I found ranking and thresholds, but no "when not to use" instruction for the answering model in the code and docs I searched.

### Inferences
- A strong combined rule: *mention a memory from another topic only if it changes the conclusion, creates a conflict (time, money, commitment, safety), or the user asked for it.* This merges Claude's two-sided test with an explicit clash exception.
- Gemini's strict Domain Isolation would suppress genuine clashes, for example a trip overlapping a client deadline. It suits preferences but is too blunt for dates and commitments.
- Clash detection may work better as a separate check over dates and commitments than as open-ended recall. No system reviewed here documents a dedicated cross-topic clash checker. OpenClaw's [standing intents](https://github.com/openclaw/openclaw/blob/ee54d62585c8956446e48106b154d3791962c3cc/docs/concepts/standing-intents.md) are the nearest event-triggered mechanism, but they are defined in advance and match keywords only. Claude's "check before" descriptions are the nearest recall-side mechanism.

### Gaps
- No vendor has published measurements of how well these instructions work.
- The extracted Gemini 3.8 and 4 prompts did not show the 3.1 necessity test in my keyword search. I cannot tell whether it was removed, moved, or is injected only when personalization is on.

## 5. What failures did makers report, and which benchmark claims are disputed?

### Takeaway
Google openly names over-personalization as a known problem, and field reports show indiscriminate extraction filling memory with junk. LoCoMo scores should not guide the design: vendors dispute each other's numbers, the answer key has errors, and it tests recall, not whether a memory should have stayed out.

### Cited Findings

**Reported failures**
- **Google, Jan 2026:** "a known challenge is the tendency for the model to rely too heavily on a personalized inference where it's not appropriate — a phenomenon we call 'tunnel vision'." Examples: a coffee fan's Australia trip planned around coffee shops; an employment email making answers revolve around being a software engineer; sock advice assuming marathon running — [Google paper](https://ai.google/static/documents/building_personal_intelligence.pdf), p. 10
- Google also lists mixed-up timelines, missed life changes, treating a booking as a completed event, confusing other people's preferences with the user's, and overlooked corrections — [Google paper](https://ai.google/static/documents/building_personal_intelligence.pdf), pp. 10–11
- **Mem0 user audit, Mar 2026:** of 10,134 entries from 32 days, 97.8% were judged junk. Of the junk, 52.7% came from re-extracting boot files and system prompts. One hallucination ("User prefers Vim") grew to 808 entries because recalled memories were extracted again as new facts — [mem0 issue #4573](https://github.com/mem0ai/mem0/issues/4573)
- The same audit found a stronger extraction model did not fix it: "The extraction prompt is the bottleneck, not the model." — [mem0 issue #4573](https://github.com/mem0ai/mem0/issues/4573). One deployment, self-reported; the first 20 of 32 days used a local 2B model (gemma2:2b), the rest Claude Sonnet 4.6.
- **Mem0's own docs** concede that with ADD-only storage "semantically similar prior facts can still surface alongside newer ones" — [memory evaluation](https://github.com/mem0ai/mem0/blob/01e71093f862b7a76d83384433f7be3a955da06e/docs/core-concepts/memory-evaluation.mdx)
- **Hermes:** a user reports that wrong and stale entries persist and fill the fixed quota, with no timestamps to judge age — [issue #66654](https://github.com/NousResearch/hermes-agent/issues/66654)
- **OpenClaw:** see the removal of Dreaming in section 3.

**The LoCoMo dispute, in order**

| Date | Claim | Source |
|---|---|---|
| Apr 2025 | Mem0's paper claims a 26% relative improvement over OpenAI's memory | [Mem0 paper](https://arxiv.org/abs/2504.19413) |
| May 2025 | Zep says Mem0 misconfigured Zep, and that Mem0's own results show full context (~73%) beating its best setup (~68%) | [Zep](https://www.getzep.com/blog/lies-damn-lies-statistics-is-mem0-really-sota-in-agent-memory/) |
| May 2025 | Mem0's CTO says Zep's 84% wrongly counted an excluded category, and re-scores it at 58.44% | [zep-papers issue #5](https://github.com/getzep/zep-papers/issues/5) |
| May 2025 | Zep accepts the calculation error, restates 75.14% ± 0.17, and stands by its criticism of Mem0's method | [zep-papers issue #5](https://github.com/getzep/zep-papers/issues/5) |
| Aug 2025 | Letta reports 74.0% for a plain file-based agent on GPT-4o mini, above Mem0's best reported 68.5%, and questions how Mem0 ran MemGPT | [Letta](https://www.letta.com/blog/benchmarking-ai-agent-memory) (read through search results only; the page blocked fetching) |
| Oct 2026 | Mem0 says its 74% and 92.5% are both valid under different setups, which can move a score "by twenty points", and that "almost nothing can be compared directly" | [Mem0](https://mem0.ai/library/agent-memory/how-to-read-memory-benchmarks) |

- Mem0's 92.5% uses up to 200 retrieved memories and about 7,000 tokens per query — [memory evaluation](https://github.com/mem0ai/mem0/blob/01e71093f862b7a76d83384433f7be3a955da06e/docs/core-concepts/memory-evaluation.mdx)
- An audit found 99 errors in 1,540 LoCoMo answers (6.4%) and an LLM judge that accepted up to 63% of deliberately wrong answers — [Penfield Labs](https://penfieldlabs.substack.com/p/we-audited-locomo-64-of-the-answer) (a memory vendor; read through search results). Mem0 cites the same 99-error count — [Mem0](https://mem0.ai/library/agent-memory/how-to-read-memory-benchmarks). Answer-key errors are also filed in the [LoCoMo repository](https://github.com/snap-research/locomo/issues/44)
- Zep notes the conversations average only 16,000–26,000 tokens, and that the benchmark lacks questions testing knowledge updates — [Zep](https://www.getzep.com/blog/lies-damn-lies-statistics-is-mem0-really-sota-in-agent-memory/)

### Inferences
- A plain file store with good search is a credible baseline, and current designs from Anthropic, OpenClaw and Letta are file-based. A graph or vector service should have to beat it on the reader's own tests.
- LoCoMo-style tests reward retrieving more: Mem0's 200-memory budget is close to the opposite of what this product needs. A useful test set needs paired cases: chats where the trip must stay out, and chats where it creates a real clash and must appear.
- Never feed recalled memories, system prompts or tool output back into extraction. This is the cheapest protection against the feedback loop in the Mem0 audit.

### Gaps
- Letta's post could not be opened directly, so its method was not checked beyond search excerpts.
- I did not find independent, same-harness results covering Claude, Gemini, OpenClaw, Hermes, Mem0, Zep and Honcho together.
- Vendor benchmark claims for Honcho, Supermemory and Hindsight were not reviewed.
