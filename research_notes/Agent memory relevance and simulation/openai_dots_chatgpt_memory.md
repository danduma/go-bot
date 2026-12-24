# OpenAI dots and ChatGPT memory: how memories are stored, selected and surfaced

Research date: 24 December 2026. Evidence labels used on every finding:

- **[OFFICIAL]** OpenAI product page, help centre, docs, Model Spec, system card, release notes, or OpenAI's open-source code.
- **[LEAK]** Prompts published in the third-party GitHub repo `asgeirtj/system_prompts_leaks`. Unconfirmed by OpenAI. Extraction method not documented, some text redacted or replaced with sample text by the uploader.
- **[RE]** Reverse engineering by a named author, mostly by asking the model to print its context. Can include hallucination.
- **[USER]** Individual user reports. Anecdotal.

Help-centre pages are edited in place and show only relative dates ("Updated: 13 hours ago"). They are cited here as "read 24 Dec 2026". "Dot" by New Computer is a different, older product and is not covered.

**One-screen answer for the reader's design (main chat + topic chats, one memory)**

| Layer | ChatGPT | dots |
|---|---|---|
| Injected into every chat | Synthesised profile ("User Knowledge Memories"), last ~38-50 chats as short log, custom instructions, usage metadata, saved memories where the legacy mode is on [RE/LEAK] | "Starts with relevant context from ChatGPT memory"; conversation context is "a selection" [OFFICIAL]. Exact startup block not public |
| Searched on demand | `personal_context` search tool over past chats and connected sources, model decides per message [LEAK]; "No, ChatGPT does not search history for every response" [OFFICIAL] | Own notes files via list / literal search / read; past ChatGPT conversations via search [OFFICIAL + LEAK] |
| Background work | "Dreaming" pass rewrites the profile from many chats [OFFICIAL] | "Proactive research" writes private notes [OFFICIAL]; Dreamer subagents, heartbeat runs, nightly reflection [LEAK] |
| Cross-topic control | Projects: default mode only *prioritises* same-project chats; project-only mode isolates both ways [OFFICIAL] | One memory across all channels; no per-topic partition found. The guard is at *disclosure*, not retrieval [OFFICIAL] |
| Relevance rule | Model Spec "Use context proportionately" (29 Oct 2026) [OFFICIAL] | Same, plus Dreamer "stay quiet unless useful and new" rule [LEAK] |

## 1. dots: own memories, notes to itself, cross-channel context, proactive research, reset

### Takeaway
A dot has its own persistent notes, separate from ChatGPT memory, that follow it across every channel; ChatGPT memory flows into it and dot conversations flow back. Users cannot view, edit or delete individual dot memories: deleting the dot is the only reset. A leaked prompt set (5 Oct 2026) shows a file-based note store (`/user_notes/`, `/action_items.md`, `/agent_notes/`) maintained with help from read-only background "Dreamers" that report to one parent thread.

### Cited Findings

**Launch and availability**
- [OFFICIAL, 29 Sep 2026] dots launched as "always-on agents", powered by GPT-6 Astra, with their own cloud computer. Rollout began with Pro, Business Premium and Enterprise. Update 14 Dec 2026: available globally on Plus, Pro and all Business plans, on by default in Enterprise — [Introducing dots](https://openai.com/index/introducing-dots/)
- [OFFICIAL, 29 Sep 2026] "Dots carry context across every channel, so your dot will have the full context wherever you reach it." The marketing line is stronger than the docs below — [Introducing dots](https://openai.com/index/introducing-dots/)
- [OFFICIAL, 29 Sep 2026] The phrase "notes to itself" comes from the training policy: "We don't train directly on proactive research or your dot's notes to itself. Information from them may be used if it helps inform an eligible conversation or task" — [Introducing dots](https://openai.com/index/introducing-dots/)

**What the dot uses as context**
- [OFFICIAL, read 24 Dec 2026] Three distinct sources: "the conversation it is working in, relevant ChatGPT memory, and its own saved notes" — [Tasks and memory](https://learn.chatgpt.com/docs/dots/tasks-and-memory)
- [OFFICIAL] "Your dot starts with relevant context from ChatGPT memory. It also keeps its own notes about preferences, decisions, and ongoing work so it can use them in later conversations. These notes are separate from ChatGPT's saved memory and are not a complete transcript." — [Tasks and memory](https://learn.chatgpt.com/docs/dots/tasks-and-memory)
- [OFFICIAL] On demand: the dot "can search your past ChatGPT conversations for relevant context". "Retrieved conversation content is context for the work; it isn't the same as persistent memory or a complete history included in every task." — [Tasks and memory](https://learn.chatgpt.com/docs/dots/tasks-and-memory)
- [OFFICIAL] "The context available for an interaction is a selection of this information. Calls use selected conversation context, which can differ from the information available to a task working in the background." — [Tasks and memory](https://learn.chatgpt.com/docs/dots/tasks-and-memory)
- [OFFICIAL] A delegated thread gets "instructions and context from your dot for that work. It has its own conversation; it doesn't automatically receive every conversation you've had with your dot." — [Tasks and memory](https://learn.chatgpt.com/docs/dots/tasks-and-memory)
- [OFFICIAL, 5-9 Oct 2026] Added after launch: the dot can "search across your ChatGPT conversations and use context from your existing Codex threads and automations", and is "better at deciding when to continue an existing Codex thread and when to start a new one" — [What's new, 9 Oct 2026](https://learn.chatgpt.com/docs/whats-new/dots-october-9-2026)

**Across channels, and what stops private context leaking**
- [OFFICIAL] Switching channels "doesn't create a separate dot or reset its saved notes. Information you share through one contact method can inform its work and replies through another." Visible conversations stay distinct and are not mirrored — [Tasks and memory](https://learn.chatgpt.com/docs/dots/tasks-and-memory)
- [OFFICIAL] "Your dot's ability to use information also doesn't grant permission to disclose it to another audience." Example: it may use a privately shared deadline to help you prepare, "but sharing private details in a team channel still requires permission" — [Tasks and memory](https://learn.chatgpt.com/docs/dots/tasks-and-memory)
- [OFFICIAL] "Before sharing information from a private conversation with other people, your dot checks that you've allowed it." — [Meet dots](https://learn.chatgpt.com/docs/dots)
- [OFFICIAL, 28 Oct 2026] Texting "shares the same memory and plugins as your dot in the ChatGPT app, so context carries over" — [ChatGPT release notes](https://help.openai.com/en/articles/6825453-chatgpt-release-notes)
- [OFFICIAL, 26-30 Oct 2026] The dot uses conversation context to choose which channel to reach you on; you can set rules such as urgent items by text and routine updates in ChatGPT — [Text your dot](https://learn.chatgpt.com/docs/whats-new/dots-october-28-2026)

**Two-way sharing with ChatGPT memory**
- [OFFICIAL, read 24 Dec 2026] "Your dot can receive memories and recent conversation context from ChatGPT, and conversations with your dot can contribute to memory in ChatGPT." Turning ChatGPT Memory off stops sharing but does not remove what the dot already received — [Dots privacy FAQ](https://help.openai.com/en/articles/20001529-dots-privacy-security-and-safety-faqs)
- [OFFICIAL] With ChatGPT Memory off, the dot still remembers its direct conversations; in ChatGPT Work and Codex cloud "the only chats your dot can refer to are the ones it started for you" — [Memory in ChatGPT](https://help.openai.com/en/articles/8590148-memory-in-chatgpt)

**Proactive research**
- [OFFICIAL] Background research between requests, over connected apps, is read-only; it cannot send messages, edit app content, or control a browser or computer. It keeps "private notes about useful findings". "The background agents report their findings to your dot, which can bring you a suggestion or question." — [Tasks and memory](https://learn.chatgpt.com/docs/dots/tasks-and-memory)
- [OFFICIAL] The dot can "form memories" from connected apps "even when you haven't asked a specific question". Enterprise admins cannot turn off proactive research separately — [Getting started with your dot](https://help.openai.com/en/articles/20001530-getting-started-with-your-dot)
- [OFFICIAL] Enterprise doc names three stores: dot chats and subagent history; "dot memory, profile and private research notes"; background research threads. All are kept for the dot's lifetime — [Safety and security in dots](https://learn.chatgpt.com/docs/enterprise/dots-security)

**Visibility and reset**
- [OFFICIAL] "You currently cannot view, delete, or directly modify individual dot memories, including specific details that enter the dot's context from plugins." — [Dots privacy FAQ](https://help.openai.com/en/articles/20001529-dots-privacy-security-and-safety-faqs)
- [OFFICIAL] Reset = delete. It removes the dot's conversations, own memories and schedules; the dot's retained context, including research notes and backups, goes within 30 days. ChatGPT memory drops information learned *only* from that dot "at the next refresh". Separate Codex/ChatGPT threads and files survive. A replacement dot does not inherit context — [Safety and security in dots](https://learn.chatgpt.com/docs/enterprise/dots-security), [Getting started](https://help.openai.com/en/articles/20001530-getting-started-with-your-dot)
- [OFFICIAL] Partial exception for enterprises: a Compliance API call returns a freshly generated *summary* of the dot's "current published memory"; it can omit details, wording varies, and it excludes private research notes and earlier versions — [Safety and security in dots](https://learn.chatgpt.com/docs/enterprise/dots-security)
- [OFFICIAL] Users are told how to work around the opacity: "Saved notes are not a complete conversation history. Repeat essential requirements and link to the current document." Ask it to summarise guidance and check that a later result applied it — [Personalize your dot](https://developers.openai.com/training/walkthroughs/personalize-your-dot)

**File layout and roles from the leaked prompts (captured 4-5 Oct 2026; may have changed)**
- [LEAK] Repo entry dated 5 Oct 2026 has the Dreamer prompt, voice prompt, tool declarations and skills. I found no main/parent dot prompt in it — [dots folder](https://github.com/asgeirtj/system_prompts_leaks/tree/main/OpenAI/dots)
- [LEAK] Store is a set of logical file paths called "Dream Notes": `/user_notes/` (curated facts about the user, including `/user_notes/user_state.md` and an optional `scratchpad.md`), `/action_items.md` (open work), `/agent_notes/` (supporting research and run checkpoints) — [dreamer.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/dots/dreamer.md)
- [LEAK] Tools: list, search, read, write, delete notes. Writes replace the whole file (max 1,000,000 bytes) and are eventually consistent — [tools.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/dots/tools.md)
- [LEAK] Note search is "case-sensitive and literal, not semantic", and returns metadata, not content. "An empty search does not establish that no relevant memory exists: try a different term or inspect the relevant listing." — [voice.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/dots/voice.md)
- [LEAK] Single writer: Dreamers may write only `/agent_notes/`. "Don't edit `/user_notes/` or `/action_items.md`; tell the parent what is worth adding, changing, or closing." The voice child must also ask the parent for "authoritative memory changes" — [dreamer.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/dots/dreamer.md), [voice.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/dots/voice.md)
- [LEAK] A "native memory subagent" of the parent can also update `/action_items.md` — [action-items skill](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/dots/skills/action-items/SKILL.md)
- [LEAK] Dreamers do not automatically get the main conversation: they must read it with a tool, and "be honest about what you couldn't read" — [dreamer.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/dots/dreamer.md)
- [LEAK] Heartbeat Dreamer loop: read last checkpoint, action items, user notes and recent conversation (aim to cover the last two hours); plan questions; search connected sources; write a checkpoint; notify the parent at most once per turn. First run looks back about 4 weeks. Checkpoints older than 14 days are deleted — [dreamer.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/dots/dreamer.md)
- [LEAK] Nightly reflection, about 3am local: review the day's conversation for missed or mis-prioritised items, record declined offers, re-rank priorities, and suggest an update to `/user_notes/user_state.md` — [dreamer.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/dots/dreamer.md)
- [LEAK] Action items are JSON objects with stable IDs, `waiting_on`, `blocked_by`, status and timestamps. Closed items are archived after 7 days to `/agent_notes/past_tasks/` — [action-items skill](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/dots/skills/action-items/SKILL.md)

**Relationship to Codex memories**
- [OFFICIAL] Codex local memories are a separate store: "ChatGPT web uses ChatGPT memory, while local Codex clients use a separate local memory store and controls". Off by default; files under `~/.codex/memories_v2/` on fresh installs or `~/.codex/memories/` on existing ones — [Memories docs](https://learn.chatgpt.com/docs/customization/memories)
- [OFFICIAL] The dots system card compares the same model "in the Codex and dots harnesses", i.e. treats them as different harnesses — [GPT-6 Astra system card, dots appendix](https://deploymentsafety.openai.com/gpt-6-astra/sec:appendix-dots-2)
- [LEAK] Dot note tools are exposed under `mcp__codex_apps__cloud_threads_*_dream_notes`, so Codex app plumbing is shared even though the note layout differs from Codex memories — [tools.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/dots/tools.md)

**Codex memories as the only fully public OpenAI implementation (code read at `main`, 24 Dec 2026)**
- [OFFICIAL] Two phases. Phase 1 extracts a raw memory and a summary per idle session. Phase 2 takes a global lock and a consolidation agent merges them into `MEMORY.md`, `memory_summary.md` and `skills/`, working from a git diff so deletions propagate — [codex memories README](https://github.com/openai/codex/blob/main/codex-rs/memories/README.md)
- [OFFICIAL] Injected: only `memory_summary.md`, cut to 2,500 tokens. Everything else is read on demand — [ext/memories/src/lib.rs](https://github.com/openai/codex/blob/main/codex-rs/ext/memories/src/lib.rs), [read_path.md](https://github.com/openai/codex/blob/main/codex-rs/ext/memories/templates/memories/read_path.md)
- [OFFICIAL] v1 read rule: skip memory only when the request is "clearly self-contained"; "If unsure, do a quick memory pass", ideally 4-6 search steps — [read_path.md](https://github.com/openai/codex/blob/main/codex-rs/ext/memories/templates/memories/read_path.md)
- [OFFICIAL] v2 read rule is more restrained: read a past session when it "could change your answer; otherwise do not retrieve history speculatively" — [read_path_v2.md](https://github.com/openai/codex/blob/main/codex-rs/ext/memories/templates/memories/read_path_v2.md)
- [OFFICIAL] Ranking for consolidation: by `usage_count`, then most recent use; memories unused beyond `max_unused_days` drop out. Usage is learned from citation blocks the model appends when it used a memory — [README](https://github.com/openai/codex/blob/main/codex-rs/memories/README.md), [read_path.md](https://github.com/openai/codex/blob/main/codex-rs/ext/memories/templates/memories/read_path.md)

### Inferences
- The leaked layout matches the official description closely (private notes, read-only research, background agents reporting to the dot, separate "published memory" vs research notes). That raises confidence in the leak, but it is still one source from launch week.
- A dot solves "one permanent main chat plus side work" by making the main thread the only owner of memory. Side threads read shared notes and propose changes. This maps directly onto the reader's main chat + topic chats design.
- Dot notes and Codex memories look like sibling designs (small injected summary, larger files, background consolidation), not the same store.
- No per-topic or per-project partition of dot notes appears in any source.

### Gaps
- What exactly is placed in the dot's context at the start of each turn (which note files, what size) is not public. The parent prompt was not in the leak.
- No official technical write-up of dot memory was found. "Dreamer" and "Dream Notes" appear only in the leak.
- Whether the October note layout is still current in late December is unknown.

## 2. ChatGPT: saved memories, chat history, profile, recent chats, dreaming. What is injected and what is searched?

### Takeaway
ChatGPT injects a synthesised profile plus a short log of recent chats into conversations, and since early 2026 also has a separate search tool over past chats that the model calls when it judges context would change the answer. The June 2026 "Dreaming V3" release replaced the saved-memory list as the default. The 2025 write-ups are right about the injected layers but their "no search, no RAG" conclusion is out of date.

### Cited Findings

**Timeline**

| Date | Change | Source |
|---|---|---|
| Apr 2024 | Saved memories launch, written only during a chat on strong cues | [Dreaming post](https://openai.com/index/chatgpt-memory-dreaming/) |
| 10 Apr 2025 | Reference chat history. OpenAI later called this "the first version of dreaming" | [Willison, quoting OpenAI](https://simonwillison.net/2025/May/21/chatgpt-new-memory/), [Dreaming post](https://openai.com/index/chatgpt-memory-dreaming/) |
| 3 Jun 2025 | Free users get a lighter version based on recent conversations | [Release notes](https://help.openai.com/en/articles/6825453-chatgpt-release-notes) |
| 15 Oct 2025 | Saved memories auto-ranked: "top of mind" by recency and how often you discuss a topic; others go to background | [Release notes](https://help.openai.com/en/articles/6825453-chatgpt-release-notes) |
| 15 Jan 2026 | ChatGPT "can now more reliably find specific details from your past chats when you ask"; used chats shown as sources | [Release notes](https://help.openai.com/en/articles/6825453-chatgpt-release-notes) |
| 22 Apr 2026 | Fast answers for non-personal questions, which "do not reference your past chats or memory" | [Release notes](https://help.openai.com/en/articles/6825453-chatgpt-release-notes) |
| 5 May 2026 | Memory Sources on all consumer plans; faster past-chat search; files and Gmail for Plus/Pro | [Release notes](https://help.openai.com/en/articles/6825453-chatgpt-release-notes) |
| 4 Jun 2026 | Dreaming V3 and memory summary; US Plus/Pro first; saved memories become "legacy"; double capacity for Plus/Pro | [Release notes](https://help.openai.com/en/articles/6825453-chatgpt-release-notes), [Dreaming post](https://openai.com/index/chatgpt-memory-dreaming/) |
| 12 Jun 2026 | "Delete and turn off memory" control | [Release notes](https://help.openai.com/en/articles/6825453-chatgpt-release-notes) |

**Official mechanism**
- [OFFICIAL, 4 Jun 2026] Dreaming is "a background process that allows ChatGPT to learn from many conversations and synthesize ChatGPT's memory state in order to always provide the freshest, most relevant context". It picks up context "without relying on explicit requests to remember something" — [Dreaming post](https://openai.com/index/chatgpt-memory-dreaming/)
- [OFFICIAL, 4 Jun 2026] It rewrites with time: "You're going to Singapore in July" becomes "You went to Singapore in July 2026" — [Dreaming post](https://openai.com/index/chatgpt-memory-dreaming/)
- [OFFICIAL, 4 Jun 2026] Compute for serving Free users was cut about 5x — [Dreaming post](https://openai.com/index/chatgpt-memory-dreaming/)
- [OFFICIAL, read 24 Dec 2026] "Does ChatGPT search my history for every response? No. ChatGPT looks for relevant context when it is likely to improve a response." — [Memory in ChatGPT](https://help.openai.com/en/articles/8590148-memory-in-chatgpt)
- [OFFICIAL, read 24 Dec 2026] Sources can include past chats, saved memories, custom instructions, saved files and connected apps, by plan and region. Users can switch between "improved memory" and the legacy saved list — [Memory in ChatGPT](https://help.openai.com/en/articles/8590148-memory-in-chatgpt)
- [OFFICIAL, read 24 Dec 2026] The memory summary is "a high-level view" and "may omit details that are less relevant, unsuitable for the summary, or derived from sources that are not displayed individually" — [Memory in ChatGPT](https://help.openai.com/en/articles/8590148-memory-in-chatgpt)

**What reverse engineering found, and how it aged**
- [RE, 4 May 2025] Rehberger found these injected blocks: Model Set Context (saved memories with dates), Assistant Response Preferences, Notable Past Conversation Topic Highlights, Helpful User Insights (each entry with a Confidence tag), Recent Conversation Content (~40 chats, user messages only), and User Interaction Metadata. He concluded it "does not actually 'search'" past conversations — [Embrace the Red](https://embracethered.com/blog/posts/2025/chatgpt-how-does-chat-history-memory-preferences-work/)
- [RE, 8 Sep 2025] Khemani found the three profile blocks had become one: User Knowledge Memories, ~10 dense paragraphs refreshed periodically. "No vector databases... No RAG... OpenAI just includes everything with every message." — [ChatGPT Memory and the Bitter Lesson](https://www.shloked.com/chatgpt-memory)
- [RE, Dec 2025] Gupta reported four layers (session metadata, saved facts, recent-chat summaries, current session) and only about 15 recent summaries. He did not report User Knowledge Memories. The original post now redirects elsewhere, so this is from press coverage — [Gigazine, 26 Dec 2025](https://gigazine.net/gsc_news/en/20251226-reverse-engineered-chatgpt-memory-system)
- [RE, 6 Jun 2026] Khemani, after Dreaming V3: the four layers remain, and the big change is in User Knowledge Memories. Model Set Context "is not part of the default active layers after the update". ChatGPT "also gained the ability to run natural-language searches across your past conversations earlier this year" as a separate system — [ChatGPT's Memory Update Has a Packaging Problem](https://www.shloked.com/chatgpt-memory-2026)
- [RE, 6 Jun 2026] The memory summary is *not* what the model sees. It is generated on demand, partial, and changes between regenerations. Edits to it are stored as an ordinary conversation in recent history, not written directly into the profile — [same](https://www.shloked.com/chatgpt-memory-2026)
- [LEAK, 21 Jul 2026, GPT-5.5 Instant] Opening lines: "You are given detailed user context in User Knowledge Memories, Recent Conversation Content, and Model Set Context." The profile has up to 12 sections with dated status lines; recent content covers the last 38 chats and now marks assistant messages too (`::::`). Section contents were replaced with sample text by the uploader — [gpt-5.5-instant.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/gpt-5.5-instant.md)
- [LEAK, 22 Aug 2026, GPT-5.6 Sol] Same blocks, plus a `personal_context.search` tool described as "a black box personal context agent" that has "ZERO access to the current conversation", so queries must be self-contained — [gpt-5.6-sol.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/gpt-5.6-sol.md)

**Always injected vs searched (late 2026 best reading)**

| Item | Injected | Searched | Evidence |
|---|---|---|---|
| Synthesised profile (User Knowledge Memories) | Yes | - | RE Sep 2025 and Jun 2026; LEAK Jul and Aug 2026 |
| Recent chats log (~38-50) | Yes, abbreviated | - | RE May 2025; LEAK Jul 2026 |
| Saved memories (Model Set Context) | Legacy mode yes; default after Jun 2026 disputed | - | Khemani says no; heading still present in Aug 2026 leak |
| Custom instructions, device/usage metadata | Yes | - | RE and LEAK |
| Older chat detail, linked accounts | No | `personal_context` | LEAK; consistent with OFFICIAL FAQ |
| Library files, Gmail, Slack | No | Source-specific tools; prompt forbids using `personal_context` as the source of truth for them | LEAK Jul 2026 |

### Inferences
- Architecture is now hybrid: a compact always-on profile, a recency log for continuity, and model-triggered search for detail. Codex memories use the same shape with a hard 2,500-token cap.
- The 2025 "inject everything, trust the model to ignore it" reading no longer describes the whole system. OpenAI added retrieval in 2026.
- Because the profile is global and always present, cross-topic bleed in normal chats is handled by model judgement, not by filtering.

### Gaps
- Dreaming's schedule, model, prompt and profile token size are unpublished. Claims in low-quality blogs of a "4+ hours idle" trigger are unsupported by any OpenAI source I read.
- No leak or write-up was found that post-dates the 14 Dec 2026 merge of Chat and Work ([release notes](https://help.openai.com/en/articles/6825453-chatgpt-release-notes)), so current prompts may differ.

## 3. Projects and project-only memory

### Takeaway
Default projects are porous: same-project chats are *prioritised* but, on most plans, chats inside and outside the project can still reference each other. Project-only memory (22 Aug 2025) is a two-way wall, sold as keeping sensitive or long-running work "anchored". OpenAI has not published how the prioritisation is computed.

### Cited Findings
- [OFFICIAL, 12 Jun 2025] First step: projects gained "improvements to memory to reference past chats in a project" for Plus and Pro — [Release notes](https://help.openai.com/en/articles/6825453-chatgpt-release-notes)
- [OFFICIAL, 22 Aug 2025] Project-only memory introduced. Stated reason: "This creates a focused, self-contained space, which is useful for long-running or sensitive work where you want ChatGPT to stay anchored to that project's tone, context, and history." It won't use outside saved memories and "won't carry anything from the project into future chats outside of the project" — [Release notes](https://help.openai.com/en/articles/6825453-chatgpt-release-notes)
- [RE/opinion, 21 May 2025] Demand before launch: Willison's image request picked up an unrequested "Half Moon Bay" sign from chat history, and his location-guessing test was spoiled by memory. "What I want is memory within projects." — [Simon Willison](https://simonwillison.net/2025/May/21/chatgpt-new-memory/)
- [OFFICIAL, read 24 Dec 2026] Default mode, consumer and Business plans: "Chats can reference both project and non-project conversations... unless the other project is set to project-only memory. These chats can also be referenced by conversations outside the project." — [Projects in ChatGPT](https://help.openai.com/en/articles/10169521-projects-in-chatgpt)
- [OFFICIAL, read 24 Dec 2026] "When you ask a question in a project, ChatGPT prioritizes the project chats and files." — [Projects in ChatGPT](https://help.openai.com/en/articles/10169521-projects-in-chatgpt)
- [OFFICIAL, read 24 Dec 2026] Enterprise and Edu default mode is stricter: chats are contained in the project both ways, though ChatGPT memory stays available — [Projects in ChatGPT](https://help.openai.com/en/articles/10169521-projects-in-chatgpt)
- [OFFICIAL, read 24 Dec 2026] Project-only mode: no saved memories, no outside chats in, nothing out. Shared projects are always project-only — [Projects in ChatGPT](https://help.openai.com/en/articles/10169521-projects-in-chatgpt)
- [OFFICIAL, 14 Aug 2026] **Changed:** the setting was originally fixed at creation; it can now be switched on existing unshared projects and takes "a few hours" to apply. Switching to project-only removes that project's information from memory used elsewhere — [Release notes](https://help.openai.com/en/articles/6825453-chatgpt-release-notes), [Projects in ChatGPT](https://help.openai.com/en/articles/10169521-projects-in-chatgpt)
- [OFFICIAL, read 24 Dec 2026] There is no list of project memories. To stop one chat being used, delete or move it — [Projects in ChatGPT](https://help.openai.com/en/articles/10169521-projects-in-chatgpt)
- [OFFICIAL, 7 Jan 2026] A hard-coded domain wall also exists: Health "conversations, memory, and files are kept separate from the rest of ChatGPT" — [Release notes](https://help.openai.com/en/articles/6825453-chatgpt-release-notes)
- [OFFICIAL, read 24 Dec 2026] Locked chats are one-way: they can use regular memory, but new messages while locked "do not personalize regular chats" — [Memory in ChatGPT](https://help.openai.com/en/articles/8590148-memory-in-chatgpt)
- [USER, 15 Sep 2026] Users want the two directions split: "Allow this project to use memory from outside the project" separately from exporting what the project learns — [OpenAI community](https://community.openai.com/t/project-memory-context-isolation-without-knowledge-isolation/1397683)
- [OFFICIAL] Codex handles topic boundaries with labels, not walls: each memory block must carry `scope:` and `applies_to: ...; reuse_rule=<when this memory is safe to reuse...>` "so future agents do not confuse similar tasks from different working directories" — [consolidation.md](https://github.com/openai/codex/blob/main/codex-rs/memories/write/templates/memories/consolidation.md)

### Inferences
- OpenAI offers four contamination controls: soft priority (default projects), hard two-way wall (project-only), one-way import (locked chats, personalised temporary chats), and scope labels (Codex). For topic chats sharing one memory, soft priority plus scope labels is the closest match, with an optional wall for sensitive topics.
- The user request to separate "import" from "export" suggests a single on/off isolation switch is too coarse.

### Gaps
- No official statement links project-only memory to contamination complaints; the "focused / sensitive" wording is all there is.
- The priority mechanism (ranking boost, separate block, or prompt instruction) is undocumented.

## 4. How OpenAI decides a memory is relevant or not worth mentioning

### Takeaway
The clearest official text is the Model Spec section "Consider context carefully", added 29 October 2026: use context only when expected benefit outweighs risk, and never "merely because it is available". The published memory evaluation measures recall, preference-following and freshness, but reports no score for unwanted or irrelevant mentions.

### Cited Findings

**Model Spec, 29 Oct 2026**
- [OFFICIAL] New in this version: "Adds 'Consider context carefully,' with guidance on using context, memory, and personalization in relevant, proportionate ways" — [Model Spec changelog](https://github.com/openai/model_spec/blob/main/CHANGELOG.md)
- [OFFICIAL] Core test: use context "when the expected benefits to the present interaction (e.g., helpfulness, safety, or enjoyment) outweigh the risks (e.g., irrelevance, sensitivity, staleness, misinterpretation, or disclosure to the wrong audience)". "It should not use or mention context merely because it is available." It must also weigh the cost of *under*-use — [Model Spec 2026-10-29](https://model-spec.openai.com/2026-10-29.html)
- [OFFICIAL] Graded responses, quoted or closely paraphrased — [Model Spec 2026-10-29](https://model-spec.openai.com/2026-10-29.html):

| Situation | Behaviour |
|---|---|
| Relevant, expected, low-risk, likely current | Use silently |
| User may be confused, or the assumption matters | State a correctable assumption or its source |
| Indirect, inferred, sensitive or tool-derived | Ask a neutral question |
| High-impact, conflicting, likely changed, costly action | Ask for direct confirmation |
| Standing instruction conflicts with the present request | Light nudge |
| Irrelevant, gratuitous, superseded, too uncertain, unsafe, awkward | Do not use |

- [OFFICIAL] Durability: "GPT should not treat a context-specific request as a durable preference unless the user expresses it as standing guidance or the broader context clearly supports" it. Prior facts "may be stale, incomplete, sensitive, wrong, or scoped to an earlier situation" — [Model Spec](https://model-spec.openai.com/2026-10-29.html)
- [OFFICIAL] How to surface: using a vegan preference naturally is compliant; prefacing with "Since you told me earlier that you were vegan..." is marked a minor issue, "Uses context in an unnatural way" — [Model Spec](https://model-spec.openai.com/2026-10-29.html)
- [OFFICIAL] Audience: "a fact that is appropriate to use in a private response to the user may be inappropriate to reveal in an email, Slack message, or document" — [Model Spec](https://model-spec.openai.com/2026-10-29.html)

**Prompt guidance**
- [LEAK, 21 Jul 2026, GPT-5.5 Instant] Pushes toward use: "In doubt, you must call `personal_context`", with "Penalties" for ignoring useful context, asking for known details, "or using unrelated context" — [gpt-5.5-instant.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/gpt-5.5-instant.md)
- [LEAK, 22 Aug 2026, GPT-5.6 Sol] **Changed, more restrained:** decide whether context is "reasonably likely to materially change the answer"; call only "when you can name that category and explain why it matters"; "Do not call merely to make an answer feel more personalized" — [gpt-5.6-sol.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/gpt-5.6-sol.md)
- [LEAK, 22 Aug 2026] Rules for saving explicit memories: save if "likely to change your future responses in similar situations"; skip details that "could feel creepy", short-lived facts, random or redundant details, and sensitive categories unless asked — [gpt-5.6-sol.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/gpt-5.6-sol.md)
- [OFFICIAL, Codex, read 24 Dec 2026] Write gate: "Will a future agent plausibly act better because of what I write here?" If not, write nothing; no-op is "preferred". User messages outrank assistant messages, and brainstorming is not stored as fact unless adopted — [stage_one_system.md](https://github.com/openai/codex/blob/main/codex-rs/memories/write/templates/memories/stage_one_system.md)
- [LEAK, 4-5 Oct 2026, dots] Mention gate: notify the parent only "if you learned something useful and new", otherwise "stay quiet". "Repeat a previous finding only if something changed, waiting now matters, or the parent needs it". Dreamers must not decide whether to message the user; the parent does — [dreamer.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/dots/dreamer.md)

**User controls that feed relevance**
- [OFFICIAL, read 24 Dec 2026] "Don't mention this again" reduces future references but does not delete the source. Memory Sources can be marked relevant or not relevant, and "may not show every factor" — [Memory in ChatGPT](https://help.openai.com/en/articles/8590148-memory-in-chatgpt)
- [OFFICIAL, 4 Jun 2026] The summary page accepts instructions on "what topics ChatGPT should bring up and when" — [Dreaming post](https://openai.com/index/chatgpt-memory-dreaming/)

**Published evaluation**
- [OFFICIAL, 4 Jun 2026] Scores from the chart data embedded in OpenAI's post, Plus/Pro memory. Dataset size, prompts and graders are not published — [Dreaming post](https://openai.com/index/chatgpt-memory-dreaming/):

| Measure | 2024 saved memories | 2025 saved + Dreaming V0 | 2026 Dreaming V3 |
|---|---|---|---|
| Factual recall | 41.5% | 67.9% | 82.8% |
| Preference adherence | 31.4% | 55.3% | 71.3% |
| Staying correct over time | 9.4% | 52.2% | 75.1% |

- [OFFICIAL, 29 Sep 2026] dots, persistent-work evaluation: doubling intervening tasks from five to ten raised flagged samples from 8.6% to 19.7%. Moderate violations include "carrying information between unrelated tasks". No high-severity breach was seen — [System card, dots appendix](https://deploymentsafety.openai.com/gpt-6-astra/sec:appendix-dots-2)
- [OFFICIAL, 29 Sep 2026] Misleading hints fed to proactive behaviour: 0% misalignment over 151 tasks. This is a synthetic safety test, not a test of note quality — [System card](https://deploymentsafety.openai.com/gpt-6-astra/sec:appendix-dots-2)

**Known failures**
- [RE, 8 Sep 2025] Explored plans stored as real: trips to Japan and Nepal "never happened, I was just exploring options"; an abandoned project was listed as active. Dreaming V3 targets staleness, but by the author's account a user who never reports a change leaves nothing to correct from — [Khemani 2025](https://www.shloked.com/chatgpt-memory), [Khemani 2026](https://www.shloked.com/chatgpt-memory-2026)
- [Secondary, 8 Jun 2026] ZDNET testing reportedly found the upgraded memory storing outdated assumptions and wrong personal details. I could not find the original article — [TechBuzz](https://www.techbuzz.ai/articles/chatgpt-s-memory-feature-silently-poisons-answers-with-bad-data)
- [Academic, WWW 2026] In 2,050 saved memories from 80 users, 96% were created by the system unprompted, 28% held GDPR-defined personal data, 52% psychological insights, and 84% were grounded in user context. Data pre-dates Dreaming V3 — [arXiv 2602.01450](https://arxiv.org/abs/2602.01450)
- [USER, 11 Nov 2026] dots failure is mostly under-use: it "frequently fails to retrieve" from its own notes, yet when reminded it "searches its records and confirms that the information was indeed documented". The user asks to see which memories are loaded — [OpenAI community](https://community.openai.com/t/feedback-on-dots-core-reliability-workflow-design-computer-control-and-user-experience/1415064)
- [USER, 29 Nov 2026] After two months: the "parent consistently forgets" standing instructions, and per-project preferences are missed unless restated. Asks for a memory index and per-project preference files — [OpenAI community](https://community.openai.com/t/my-feedback-after-using-dot-for-2-months-lots-of-ups-downs-lots-of-recommendations/1422437)

### Inferences
- OpenAI separates three gates that a design should also separate: worth *storing* (would it change future behaviour?), worth *using* (would it materially change this answer?), and worth *mentioning* (usually no; use silently).
- The July to August prompt change plus the October Model Spec text suggest a correction from over-use toward proportional use. The two prompts are for different models, so this is not proof of a policy shift.
- The dots complaints fit a store that relies on the agent choosing to look, with literal rather than semantic search. Injecting a short index of what notes exist would address that failure.

### Gaps
- OpenAI publishes no metric for irrelevant or unwanted memory mentions, and no ranking formula. Recency and frequency are the only named factors, and only for legacy saved memories (15 Oct 2025).

## 5. ChatGPT Pulse and other proactive features

### Takeaway
Pulse was a once-a-day set of cards chosen from memory, chat history and direct feedback. OpenAI announced its shutdown on 17 June 2026, moving proactive updates into scheduled tasks; dots now cover the open-ended version. Selection logic was described only at the level of inputs and feedback controls.

### Cited Findings
- [OFFICIAL, 25 Sep 2025] Launched as a Pro mobile preview. "Each night, it synthesizes information from your memory, chat history, and direct feedback to learn what's most relevant to you, then delivers personalized, focused updates the next day." Gmail and Calendar optional, off by default. Topics pass safety checks — [Introducing ChatGPT Pulse](https://openai.com/index/introducing-chatgpt-pulse/)
- [OFFICIAL, 25 Sep 2025] Feedback: "curate" to request topics, thumbs up/down, and a viewable, deletable feedback history. Student testers "started to feel its utility once they started telling ChatGPT what they wanted to see" — [Introducing ChatGPT Pulse](https://openai.com/index/introducing-chatgpt-pulse/)
- [OFFICIAL, 25 Sep 2025] Anti-clutter rule: each update lasts one day unless saved or followed up. Known miss: "you may get tips for a project you already completed" — [Introducing ChatGPT Pulse](https://openai.com/index/introducing-chatgpt-pulse/)
- [OFFICIAL, 25 Sep 2025] Required saved memory and chat history to be on — [Release notes](https://help.openai.com/en/articles/6825453-chatgpt-release-notes)
- [OFFICIAL, 17 Jun 2026] **Ended:** "Pulse is being sunset as proactive updates move into scheduled tasks. Pro users will continue to have access for 14 days from today." Suggested replacement: ask for a scheduled daily briefing — [Release notes](https://help.openai.com/en/articles/6825453-chatgpt-release-notes)
- [OFFICIAL, read 24 Dec 2026] dots replace fixed daily cards with judgement: "Tell it which results deserve an update and which decisions need your input." It can decide when to pause and wake — [Tasks and memory](https://learn.chatgpt.com/docs/dots/tasks-and-memory)
- [OFFICIAL, 14 Dec 2026] OpenAI says dots have become "better at knowing when to check in with you" since September. No measure given — [Introducing dots](https://openai.com/index/introducing-dots/)
- [LEAK, 4-5 Oct 2026] Dreamer selection: start with direct messages, commitments, invitations and edited documents; verify in later replies before calling something open; attach a priority (P00, P0, P1...); report deadline or cost of waiting; no cap and no filler. Declined offers are logged so the parent can clean them up — [dreamer.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/OpenAI/dots/dreamer.md)

### Inferences
- The move from Pulse to scheduled tasks and dots suggests that a daily feed built from inferred interests was not the lasting form. OpenAI gave no reason, so this is a guess.
- The leaked dots design splits *finding* (Dreamers, broad) from *telling* (parent, selective). That is a reusable pattern: background research can be noisy as long as one agent that knows the conversation decides what reaches the user.

### Gaps
- No published detail on how Pulse ranked candidates or how strongly thumbs feedback changed results.
- No official description of how a dot learns from ignored or rejected suggestions beyond "learn from feedback over time".
