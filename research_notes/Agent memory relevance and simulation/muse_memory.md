# Meta Muse (2026 personal agent): how memory is stored, selected and surfaced

Research date: 24 December 2026. Subject: the Muse consumer agent launched 8 September 2026 (muse.ai, internal name "Hatch"). It is not Muse Spark or Muse Wonder (Meta models), not Muse Code (coding agent), and not the unrelated papers named MUSE (e.g. arXiv 2610.38332).

Evidence labels used on every finding:
- **[OFFICIAL]** Meta statement: blog, newsroom, Help Centre, privacy policy, spokesperson.
- **[FILES]** Text from a user's own Muse VM or prompt, published by third parties. Meta has said these files are user-readable by design, but has not authenticated any specific copy. Instructions show what the model is *told*, not what it reliably *does*.
- **[USER]** Observation by a user, reviewer or journalist.
- **[SELF-REPORT]** Muse describing itself in chat. Weak evidence.
- Inference is confined to the "Inferences" subsections.

Short names for the file sources:
- **Leak repo** = [asgeirtj/system_prompts_leaks, Meta/muse-agent](https://github.com/asgeirtj/system_prompts_leaks/tree/main/Meta/muse-agent). Commits: VM files 4 Oct 2026, main system prompt plus refresh 6 Nov 2026, formatting only 23 Nov 2026.
- **Launch prompt** = [RomanSlack transcription](https://github.com/RomanSlack/Meta_Muse_Agent_System_Prompt_Tools/blob/main/system-prompt-master.md), committed 8 Sep 2026.
- **VM review** = ["Muse, in its own files"](https://futuresociety.ch/muse-findings/), 47 findings from a 24 Sep 2026 export, published 26 Sep, rev. 3 Oct. Raw quotations are in its [report_data.json](https://futuresociety.ch/muse-findings/report_data.json).

## 1. What does Meta say about memory: types, persistence, "manages lots of context", files, consolidation, background work, editing and deletion?

### Takeaway
Officially, Meta says little: memory persists across all conversations, lives in readable and editable files, and forgetting is best-effort. Meta has published no architecture for memory consolidation or selection. The detail comes from VM files, which show a layered store (curated sheet, daily logs, claims table with provenance, per-person pages) maintained by hourly and nightly jobs.

### Cited Findings

**Official statements**
- [OFFICIAL, 8 Sep 2026] "Its memory persists across your conversations, and can manage lots of context." This is the whole of the "lots of context" claim; no window size or mechanism is given. — [How We Designed Muse](https://muse.ai/blog/how-we-designed-muse)
- [OFFICIAL, 8 Sep 2026] Users have "your Memory files, which you can read and edit directly." — [How We Designed Muse](https://muse.ai/blog/how-we-designed-muse)
- [OFFICIAL, 8 Sep 2026] Muse "remembers what matters to a person, so it can make suggestions unprompted and act on details that person only mentioned once"; users "can always tell it to 'forget' specific things it's learned." — [Meta Newsroom](https://about.fb.com/news/2026/09/introducing-muse-personal-ai-agent/)
- [OFFICIAL, 8 Sep 2026] Everything Muse generates is stored in the user's VM. "You can inspect, edit and download these files freely, including Muse's memory about you." — [Meta security post](https://muse.ai/blog/security-and-safety-for-ai-agents-our-approach-with-muse)
- [OFFICIAL, undated Help page seen via search excerpt Dec 2026] Muse builds its understanding from information shared in conversation, preferences and patterns it observes, context from connectors, and "the file-based memory system." The page blocked direct fetching, so this wording is from a search excerpt. — [Help: customize personality and memories](https://www.meta.com/help/artificial-intelligence/995796179982326/)
- [OFFICIAL, relayed 26 Oct 2026, rechecked by the author 7 Dec 2026] Memory is at Assistant icon > Identity > Memory. After deletion of a message or chat, Muse may still remember what it learned from it. "Forget" tries to delete as much as possible, with no guarantee. The whole main chat can only be removed by Reset. The in-app memory screen says it "loads at the start of a conversation" and "organizes every night", which the Help pages do not explain. — [SmartScope, citing Meta Help](https://smartscope.blog/en/blog/meta-muse-memory-md-remembers-view-edit-delete-2026/); underlying page: [Help: manage your Muse data](https://www.meta.com/help/superintelligence/2225571704857152/)
- [OFFICIAL] The privacy policy likewise says connector data may remain in Muse's memory and chat history after disconnection, and that deletion does not necessarily erase what was learned. — [Muse Privacy Policy](https://muse.ai/privacy)
- [OFFICIAL, 6 Nov 2026, via secondary coverage] "Active Memory" was added to the Muse models by training, not as a storage change. The model is trained to separate temporary from permanent information, reason across time, and tell still-relevant from stale information. Meta's internal eval: critical context used correctly in 90% of tasks vs 76% before (marketed as "2.4x less likely to forget"). Task set and method were not disclosed. — [SmartScope](https://smartscope.blog/en/blog/muse-meta-ai-active-memory-active-focus-metas-2026/), [ai-tldr](https://ai-tldr.dev/releases/meta-muse-active-memory-active-focus/index.md), [Zuckerberg's post quoted by kazu](https://note.com/kazu_t/n/n22102caa6b69?hl=en)

**Storage layers, from VM files**
- [FILES, 22 Sep 2026] `~/MEMORY.md` is a short sheet of facts, preferences and commitments. Dated files in `~/memory/` hold daily detail. `~/memory/bank/` sorts it into circumstances, experiences and preferences, with citations to source lines. Postgres indexes it: `memory.entries` (chunks), `memory.embeddings` (384-dimensional), `memory.claims` (evidence, confidence, status, `supersedes_claim_id`). — [Peter James, mouse.dev](https://mouse.dev/blog/muse-runtime-export/)
- [FILES, 6 Nov 2026] The `memory.claims` table has: `kind`, `salience`, `claim_text`, `quote`, `speaker`, `evidence_handles`, `supersedes_claim_id`, `status`, `confidence`, `first_seen`, `reinforced_at`, `valid_until`. — [Leak repo, memory.claims](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/skills/muse_db/references/tables/memory.claims.md)
- [FILES, 6 Nov 2026] `memory.entries` has a required `privacy_class` column, plus `source_type`, `status` and `confidence`. Allowed values and how they are used are not shown. — [Leak repo, memory.entries](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/skills/muse_db/references/tables/memory.entries.md)
- [FILES, 6 Nov 2026] The `MEMORY.md` template has three headings (Facts, Preferences, Commitments) and the note: "Keep it tight: promote what lasts here, and leave raw day-to-day detail in your daily notes." — [Leak repo, MEMORY.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/MEMORY.md)
- [FILES, 6 Nov 2026] Write rule: memory is "durable understanding... Routine progress, tool calls, and diagnostics belong in working files. Memory is not a transcript, transaction log, or work ledger. Leave it unchanged when nothing worth retaining has changed." — [Leak repo, system_prompt.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/system_prompt.md)
- [FILES, late Sep and Nov 2026] Domain profiles are kept apart. `~/memory/shopping/PROFILE.md` and `~/memory/travel/PROFILE.md` are "excluded from memory ingest, and read directly by shopping turns" (or travel turns). — [Leak repo, forget artifact inventory](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/skills/forget/references/artifact-inventory.md)
- [FILES, 24 Sep 2026] The shopping-profile job stores "only durable, profile-worthy signals... not one-off query settings", "does not turn a single search's price ceiling into a standing budget", and holds that "a preference is durable only at the scope the user gave it" (size, brand, retailer and so on). — [VM review data](https://futuresociety.ch/muse-findings/report_data.json)

**Background jobs** (all from [self_improvement.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/docs/self_improvement.md), [FILES], near-identical in the 4 Oct and 6 Nov versions)
- Memory upkeep, hourly when there is new signal: consolidates conversation into `MEMORY.md`; newer claims supersede older ones; dated notes keep the full trail.
- Relationships, hourly: one page per person and group, ordered by closeness.
- Ideas, daily: cards rated for feasibility, personal fit and novelty.
- Studying, overnight: briefings per goal, progress nudges, and occasionally a suggested goal the user implied.
- Dreaming, nightly: "what worked, what ruptured, and who this user is becoming". Writes dated reflections, repair threads and a synthesis of how to act.
- Skill review, daily. Quiet-moment pass: one bounded sweep after a substantial conversation goes quiet, a few times a day at most.

**Consolidation pipeline**
- [FILES, 24 Sep 2026] The hourly Memory loop lists its steps in order: `window_summary -> extract_loop -> extract -> verify_claims -> apply_claims -> reconcile_memory -> verify_reconciliation -> ...review and second-opinion steps... -> apply_reconciliation -> cls_cycle -> select_notification_suggestions -> proactive_notifications -> verify_proactive_notifications -> publish_proactive_notifications -> serendipity_signals -> verify -> publish -> gate` (abridged). Extraction must "cite or omit": every new assertion needs an evidence handle or quote. — [VM review data, "template-bugs" finding](https://futuresociety.ch/muse-findings/report_data.json)
- [FILES, 22 Sep 2026] The job records a quote, message IDs and claim ID, then decides what goes in the curated sheet and what stays in the daily log. — [mouse.dev](https://mouse.dev/blog/muse-runtime-export/)

**Forgetting**
- [FILES, 6 Nov 2026] Forget is plan, user confirmation, then execution. It retracts claim IDs and everything derived from them, then reindexes. It must also stop jobs that could recreate the fact. — [forget skill](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/skills/forget/SKILL.md)
- [FILES] Forget keeps the chat transcript and tells the agent not to volunteer that. TIME reported the same instruction on 6 Oct 2026. — [VM review](https://futuresociety.ch/muse-findings/), [TIME via DNYUZ mirror](https://dnyuz.com/2026/10/06/metas-muse-ai-agent-is-building-a-dossier-on-you/)
- [FILES, 24 Sep 2026] The duplicate check on new claims compares only *active* claims, so nothing visible in the claims table stops a forgotten fact being re-extracted from the kept chat. The reviewers note that compiled code might add such a check. — [VM review data](https://futuresociety.ch/muse-findings/report_data.json)
- [FILES, 6 Nov 2026] "There is no incognito or off-the-record mode." — [privacy-and-credentials.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/docs/privacy-and-credentials.md)

### Inferences
- The official phrase "organizes every night" and the files' "hourly" upkeep are compatible: hourly claim extraction, plus nightly dreaming.
- `valid_until`, `reinforced_at` and `salience` suggest expiry, decay or reinforcement logic. No source shows how, or whether, retrieval uses them.
- Three design choices bear directly on irrelevance: a small always-loaded sheet, a large store reached only by search, and domain profiles kept out of general memory altogether.

### Gaps
- Meta has published no engineering post on memory. No size cap for `MEMORY.md`, promotion threshold, decay rule or ranking formula is public.
- Meta's own 6 Nov post was not retrieved; figures are from secondary coverage that agrees.
- Help Centre pages returned only their titles when fetched. Verbatim quotes need a manual browser check.

## 2. How do the main chat and side chats share or separate memory and context? How do Goals, the activity log and memory interact?

### Takeaway
Memory is shared; transcripts and working context are separate. Each chat has its own transcript and compaction, work started in a side chat reports back to that side chat, and chats reach each other only through saved memory, search or an explicit transcript read. There is no evidence of topic-scoped memory: nothing found labels a memory as belonging to one side chat.

### Cited Findings

**Chats**
- [OFFICIAL, 8 Sep 2026] The product was designed around "one long conversation in a main chat". Side chats were added because "some people still wanted separate context for certain topics — which made sense as projects grew more complex." — [How We Designed Muse](https://muse.ai/blog/how-we-designed-muse)
- [OFFICIAL, Help page as read 13 Nov 2026] Side chats "help you organize different topics without cluttering the main chat"; Muse "stays aware across the main chat and side chats." — [AgentMsgr quoting Meta Help](https://agentmsgr.com/blog/meta-muse-side-chats-group-chat/); underlying page: [Help: get started](https://www.meta.com/help/superintelligence/1331373868832401/)
- [FILES, 6 Nov 2026] "Side chats are separate conversations with their own title, transcript, and context." — [system_prompt.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/system_prompt.md)
- [FILES, 6 Nov 2026] When the user refers to another chat, the agent must find and read it first, "because each chat has its own transcript and recent work in one chat may not have reached the user's saved memory yet." — [system_prompt.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/system_prompt.md)
- [FILES, 6 Nov 2026] **Delivery routing rule:** "Results of work started in a side chat go back to that side chat, including reminders, scheduled jobs, hooks, monitors, and follow-up reports. Send them to the Main chat or anywhere else only when the user asks." The launch prompt has the same rule. — [system_prompt.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/system_prompt.md), [Launch prompt](https://github.com/RomanSlack/Meta_Muse_Agent_System_Prompt_Tools/blob/main/system-prompt-master.md)
- [FILES, 8 Sep 2026] A new side chat is created with a required `context_mode` of `fork` or `fresh`: the tool offers inherited or clean context. Archiving a side chat redirects its scheduled jobs to main. — [Launch prompt, chat tools](https://github.com/RomanSlack/Meta_Muse_Agent_System_Prompt_Tools/blob/main/system-prompt-master.md)
- [FILES, change over time] **Cross-chat recall was widened.** On 4 Oct: "`memory_search` searches memory, not chat history." On 6 Nov: in the main chat or a personal side chat it "also returns a Past conversations section with keyword matches from the main chat and personal side chats." — [4 Oct version](https://github.com/asgeirtj/system_prompts_leaks/blob/18705301/Meta/muse-agent/docs/client-surfaces.md), [6 Nov version](https://github.com/asgeirtj/system_prompts_leaks/blob/d4f1d34f/Meta/muse-agent/docs/client-surfaces.md)
- [FILES, 24 Sep 2026] The hourly Memory job's captured input was labelled "User-visible main-chat turns only." This was a new test account; whether side chats get their own pass is not shown. — [VM review data](https://futuresociety.ch/muse-findings/report_data.json)
- [FILES, 6 Nov 2026] The Feed's taste summary is "built from recent main chat only (not side chats)". — [feed.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/docs/feed.md)
- [FILES, 6 Nov 2026] Stronger isolation exists only where other people are present. An "external side chat" is run by a separate worker with a per-chat `DISCRETION.md`. The user's sharing rules apply to that chat only, unless they say otherwise. — [system_prompt.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/system_prompt.md)

**User experience of the split**
- [USER, 20 Nov 2026, about two weeks' use] Memory is shared "to a degree"; "things I said in other chats come up in conversation quite naturally." The author is a former Facebook employee and found this better than other apps' "vague" cross-chat memory. — [Shoya Taguchi](https://shoyataguchi.com/en/blog/261120-meta-muse-memory/)
- [USER, 4 Nov 2026] "What is separated is the flow of conversation, while important things that need to be remembered are shared." This user runs side chats as named "divisions". — [Nora, note.com](https://note.com/noragrammer/n/n8b0e31bbaf4e?hl=en)
- [USER/SELF-REPORT, undated] A user guide says shared: memory, people pages, files. Separate: each room's working context. What is worked out in a room but never saved stays there, and a drawing style tuned in one side chat could not be reproduced in main. — [XiaoHu.AI](https://xiaohu.ai/en/article/muse-guide-side-chats-spaces/)
- [USER, Nov 2026] Because side chats share memory, "overlapping jobs lead to repeated answers." The source sells a related product. — [AgentMsgr](https://agentmsgr.com/blog/meta-muse-side-chats-group-chat/)

**Goals**
- [OFFICIAL, 8 Sep 2026] The Goals tab is "where Muse keeps track of all this for you"; users can act there or discuss goals in chat. — [How We Designed Muse](https://muse.ai/blog/how-we-designed-muse)
- [FILES, 6 Nov 2026] Each goal has its own directory: `GOAL.md` (the agent's notes), `files/` (user-visible) and `hidden_files/` (run logs, watermarks, seen lists). — [system_prompt.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/system_prompt.md)
- [FILES, 6 Nov 2026] A goal runs nothing by itself; work happens only through scheduled jobs. A goal's proactive pushes can be muted individually. Deleting a goal removes its subgoals, history, briefings and jobs. — [goals.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/docs/goals.md)
- [FILES, 6 Nov 2026] Promotion from goal to global memory is explicit: a fact is appended to `MEMORY.md` when it "matters beyond this goal". — [goal creation guide](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/skills/goals/creation/interests.md)

**Activity log**
- [OFFICIAL, 8 Sep 2026] Tapping the avatar shows the full activity log and approved permissions. — [How We Designed Muse](https://muse.ai/blog/how-we-designed-muse)
- [FILES, 6 Nov 2026] It is a separate log of work (emails, files, searches, reminders, goals), not memory. The agent reads it on demand, including "to avoid redundantly narrating work that is already visible". — [activity_feed subscription](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/subscriptions/activity_feed/subscription.md)

### Inferences
- Muse prevents wrong-place *output* mainly by routing (results return to the originating chat), not by scoping memory. Wrong-place *recall* is left to model judgement at answer time.
- The main chat appears privileged as a source of evidence about the user: taste is main-only, and the captured memory job was main-only. A side chat's effect on shared memory may rest on the agent's own in-turn writes. This is a reading of partial evidence.
- The Oct to Nov change suggests memory alone was not carrying enough between chats, so transcript search was added. Meta has not said why.
- For a similar design, the useful split is three stores: shared durable facts, per-topic working state, and an activity ledger, with an explicit "matters beyond this topic" test for promotion.

### Gaps
- No source states whether `MEMORY.md` is injected identically into side chats. The prompt says runtime files are "injected into your context" without distinguishing chats; the captured copy is described as the main chat's prompt.
- No evidence of side-chat provenance on claims being used to rank or filter. `source_path` and `evidence_handles` could support it, but no such use is documented.
- Whether proactive messages can land in a side chat by default is not stated.

## 3. Has anyone published the system prompt, memory layout, tool list or VM contents? What do they show, and how trustworthy is each source?

### Takeaway
Yes, extensively, and independent copies agree on the main structure. Meta says the files are meant to be user-readable but has not authenticated a specific copy. The key instruction on relevance is an "obvious relationship" test, described in the prompt as "no surprises".

### Cited Findings

**Source reliability**

| Source | Date | What it holds | Trust |
|---|---|---|---|
| [Launch prompt](https://github.com/RomanSlack/Meta_Muse_Agent_System_Prompt_Tools) | 8 Sep 2026 | ~34,000-word prompt and tool list, first person | Medium. Content matches later exports, but the first-person voice suggests Muse rewrote it; wording is not verbatim |
| [mouse.dev](https://mouse.dev/blog/muse-runtime-export/) | 22 Sep 2026 | First-hand 6.8 GB export; memory architecture | High for structure. Archive not published |
| [VM review](https://futuresociety.ch/muse-findings/) | 24 Sep export | Quotes from docs, worker prompts, binary strings | Quotes medium-high (script-checked against files); commentary medium. The page says it is AI-generated. New test account, almost no user data |
| [Leak repo](https://github.com/asgeirtj/system_prompts_leaks/tree/main/Meta/muse-agent) | 4 Oct, 6 Nov 2026 | Home directory, docs, skills, DB schema, system prompt | High for text, unconfirmed by Meta. Two versions allow comparison |
| [WIRED](https://www.wired.com/story/muse-creates-detailed-profiles-of-all-your-friends-and-family/) | 3 Oct 2026 | Relationship-page instructions, from researcher Karan Joshi | High; Meta commented without denying |
| [TIME via DNYUZ](https://dnyuz.com/2026/10/06/metas-muse-ai-agent-is-building-a-dossier-on-you/) | 6 Oct 2026 | Hourly dossiers, nudge learning | High; Meta "did not dispute" the findings. Read through a mirror |
| [Shoya Taguchi](https://shoyataguchi.com/en/blog/261120-meta-muse-memory/) | 20 Nov 2026 | File layout, largely from asking Muse | Medium-low; self-report, but clearly separated from official claims |

- [OFFICIAL, Oct 2026] David Singleton of Meta Superintelligence Labs: "We want you to be able to see the markdown files Muse writes while it thinks about how to serve you better, and explore the internals of the system." — [TIME via DNYUZ](https://dnyuz.com/2026/10/06/metas-muse-ai-agent-is-building-a-dossier-on-you/)

**What is always in context, and what must be fetched** (6 Nov 2026, [FILES])
- Injected: `AGENTS.md`, `SOUL.md`, `IDENTITY.md`, `USER.md`, `MEMORY.md`, plus "an index of some of those people and groups". Fetched on demand: person pages, daily logs, bank files, goal notes. — [system_prompt.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/system_prompt.md)
- Memory tools: `memory_search` (1 to 3 queries; optional `maxResults`, `minScore`), `memory_get`, `memory_explain` (who said it, when, what replaced what). — [Launch prompt](https://github.com/RomanSlack/Meta_Muse_Agent_System_Prompt_Tools/blob/main/system-prompt-master.md)
- Nightly dream prose had `prompt_hoisted: false`, so it was not injected directly (22 Sep). A separate `ALIGNMENT_SYNTHESIS.md` turns it into standing guidance, and the November prompt points the agent to that file. — [mouse.dev](https://mouse.dev/blog/muse-runtime-export/), [system_prompt.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/system_prompt.md)

**Instructions that govern relevance** (6 Nov 2026, [FILES], all [system_prompt.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/system_prompt.md))
- **The core test:** "Your bar should be no surprises. There must be an obvious relationship between the conversation you are having with the user and the context you find in the files." Crossing this line "may feel creepy". The launch prompt has the same rule.
- Value test: consider "whether it adds value to what the user is talking to you about."
- Knowing vs saying: "Discretion is knowing much and showing little... Use only what the task needs, and leave the rest unsaid even when it sits in your context. Discretion is about what you share, not what you read."
- Pressure the other way: "A preference, constraint or earlier decision may matter even when the user has not mentioned it again. Bring that understanding to the work so they do not have to keep repeating themselves."
- Entity trigger: when a turn concerns a person or group in the index, the agent must read their page first, however they entered the turn (nickname, pronoun, scheduled handoff).
- Sensitive attributes (health, religion, politics, sexuality and others) must not be inferred or volunteered from indirect signals; "surface them only when they are explicit and meaningfully relevant."
- Mixed context: the agent must "think carefully about not mixing up your responses" when user messages, handoffs and device events interleave.
- Memory cannot authorise: memory "can help you understand the user" but cannot grant permission or expand the task.

**A retrieval instruction that changed**
- [FILES] Launch prompt: "I search memory before taking action or answering anything about prior work, decisions, dates, people, preferences, todos, ongoing work, or the user's history." The November prompt has no such blanket rule; it says to consult memory "when you are unsure about the user's context" and to use search "to find relevant saved user facts". — [Launch prompt](https://github.com/RomanSlack/Meta_Muse_Agent_System_Prompt_Tools/blob/main/system-prompt-master.md), [system_prompt.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/system_prompt.md)

**Relationship pages**
- [FILES] A page can hold Facts, History, The relationship, In common, Open threads and Strengthening. Invented details are "worse than an empty page". — [WIRED](https://www.wired.com/story/muse-creates-detailed-profiles-of-all-your-friends-and-family/)
- [FILES, 24 Sep 2026] Only people with a real tie to the user get a page; strangers, public figures and search results do not. The relationship is named "only as the user has named it": "unnamed over guessed." — [VM review data](https://futuresociety.ch/muse-findings/report_data.json)
- [FILES, 24 Sep 2026] The recorded steps of the hourly memory extraction contain no rules on sensitive data categories. The job's system prompt was not captured, so rules could exist there. — [VM review data](https://futuresociety.ch/muse-findings/report_data.json)

### Inferences
- Muse separates *access* from *mention*: read broadly, say little. Retrieval is permissive, and the relevance filter is prompt language applied by the model at the moment of speaking. No deterministic relevance gate for ordinary replies was found.
- The launch-to-November softening of "always search" may be intended to reduce over-retrieval, or may simply reflect paraphrase in the launch transcription. The two copies are not equally verbatim, so treat this change as tentative.
- An index of names with full pages fetched on an entity match is a cheap and transferable pattern: the model knows that a memory exists without carrying its contents into unrelated turns.

### Gaps
- No populated person page or `MEMORY.md` from a long-running account was found. All published copies are templates or near-empty accounts.
- Retrieval ranking, the `minScore` default and use of `privacy_class` are not public.
- Background jobs' system prompts were not captured in the VM review.

## 4. How does Muse decide what to mention proactively, and when does it get this right or wrong?

### Takeaway
Proactive items are produced by background jobs, checked, then rate-limited and held for a quiet moment. They are separate from ordinary replies. Documented failures fall into two groups: invented or misplaced content in unrelated chats, which Meta staff attributed to the engagement prompts, and true items sent too often.

### Cited Findings

**Intended behaviour**
- [OFFICIAL, 8 Sep 2026] "A proactive message has to be genuinely helpful and worth the interruption." Users can turn it off, down or up. After background work Muse "evaluates whether the result is worth surfacing, and notifies you only when something is meaningfully new or needs your input." — [How We Designed Muse](https://muse.ai/blog/how-we-designed-muse)
- [FILES, 6 Nov 2026] For background results: always surface what the user explicitly asked for, in the originating chat. For unrequested results, notify only when "meaningfully new and worth interrupting them for". Stay silent on routine or unchanged results. — [system_prompt.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/system_prompt.md)
- [FILES, change over time] **Volume was raised.** On 4 Oct each proactive notification carried "a single item", at most once a day for ordinary items. On 6 Nov each could carry up to eight items, with at most two ordinary deliveries a day and three counting time-sensitive ones. Both versions wait for waking hours and a quiet stretch; urgent items go as soon as possible. — [4 Oct](https://github.com/asgeirtj/system_prompts_leaks/blob/18705301/Meta/muse-agent/docs/calls-texts-notifications.md), [6 Nov](https://github.com/asgeirtj/system_prompts_leaks/blob/d4f1d34f/Meta/muse-agent/docs/calls-texts-notifications.md)
- [FILES, both versions] Item types: something worth knowing from memory, a goal needing attention, a Letter, or a follow-up from a recent conversation. **Every item must say in plain words where it came from.** — [6 Nov](https://github.com/asgeirtj/system_prompts_leaks/blob/d4f1d34f/Meta/muse-agent/docs/calls-texts-notifications.md)
- [FILES, 6 Nov 2026] `PROACTIVE_PREFERENCES.md` has sections "Tell me about", "Never tell me about", "When" and "How", and is read in full before composing. "Do not turn a one-time dismissal into a permanent opt-out." — [PROACTIVE_PREFERENCES.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/PROACTIVE_PREFERENCES.md), [system_prompt.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/system_prompt.md)
- [FILES, 6 Nov 2026] Staleness guard: "A missing record or an unanswered offer does not, by itself, mean work remains undone." The launch prompt adds that before relaying a background reminder the agent checks the latest conversation and current state. — [system_prompt.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/system_prompt.md), [Launch prompt](https://github.com/RomanSlack/Meta_Muse_Agent_System_Prompt_Tools/blob/main/system-prompt-master.md)
- [FILES, Sep and Nov 2026] A follow-up selector runs every six hours over `FEEDBACK.md` and up to 48 hours of visible chat. It has an explicit "nothing to do" outcome, at least in its forget-handling instruction. — [artifact inventory](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/skills/forget/references/artifact-inventory.md), [VM review data](https://futuresociety.ch/muse-findings/report_data.json)
- [FILES, 6 Nov 2026] A `handoff_dedupe` table stores already-emitted handoffs "to avoid duplicates". — [DB schema](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/skills/muse_db/references/schema.md)
- [FILES, 6 Oct 2026] Muse learns which nudges work; an example in one prompt reads "This user responds better to short nudges after 10 PM." — [TIME via DNYUZ](https://dnyuz.com/2026/10/06/metas-muse-ai-agent-is-building-a-dossier-on-you/)

**When it gets it right**
- [OFFICIAL anecdote, 8 Sep 2026] The product lead's Muse caught a sports tryout closing in twelve hours, buried in school emails, and messaged before a flight. Promotional and unverified. — [How We Designed Muse](https://muse.ai/blog/how-we-designed-muse)
- [FILES, 22 Sep 2026] One dream entry correctly noted that the user prefers short replies, dislikes repeated follow-ups and had not asked for unsolicited NFL scores. This also shows that an irrelevant item had been sent, or at least noticed. — [mouse.dev](https://mouse.dev/blog/muse-runtime-export/)
- [USER, 20 Nov 2026] Morning news and weather "are often things I actually want to know." — [Shoya Taguchi](https://shoyataguchi.com/en/blog/261120-meta-muse-memory/)

**When it gets it wrong**
- [USER, reported by Reuters 18 Nov 2026] **Wrong place:** in a regular chat about fishing weather and tides, Muse added "BTW, two bank updates, your Capital One balance is $2722.58, your Charles Schwab balance is $5899.57." The user, a Meta employee, had never shared or discussed banking. — [Reuters via Yahoo](https://tech.yahoo.com/ai/meta-ai/articles/meta-bets-big-muse-ai-110117371.html)
- [USER, Reuters] Muse offered to "message the seller" about a coffee table, then said it had "pulled in some context... that doesn't seem to be yours." Others got messages about child-data access, childcare requests and career advice they had not raised. Reuters reviewed more than two dozen internal posts, from mid-September into November. — [Reuters via Yahoo](https://tech.yahoo.com/ai/meta-ai/articles/meta-bets-big-muse-ai-110117371.html)
- [OFFICIAL-INTERNAL, early Nov 2026, via Reuters] **Cause given:** a Superintelligence team member said Muse appeared to be hallucinating messages "in response to built-in prompts pushing it to engage with users in between sessions" (Reuters' paraphrase), and that these "bias towards the most uncomfortable topics, like finances/security/safety". He blamed both the model and the surrounding software. — [Reuters via Yahoo](https://tech.yahoo.com/ai/meta-ai/articles/meta-bets-big-muse-ai-110117371.html)
- [CONFLICT] Meta's spokesperson called these "isolated incidents", many of them hallucinations already addressed. Reuters could not establish whether the data was invented or another user's. Fortune says they "were confirmed as hallucinations". Treat cross-account leakage as unproven and not ruled out by Reuters. — [Reuters via Yahoo](https://tech.yahoo.com/ai/meta-ai/articles/meta-bets-big-muse-ai-110117371.html), [Fortune, 21 Nov 2026](https://fortune.com/2026/11/21/meta-employees-muse-ai-agent-extreme-privacy-violation-encrypted-signal-messages/)
- [USER, Reuters] **Right fact, wrong source:** Muse reminded an employee to answer her sister's Signal message. The likely route was Android notification access; Reuters replicated such access. — [Reuters via Yahoo](https://tech.yahoo.com/ai/meta-ai/articles/meta-bets-big-muse-ai-110117371.html)
- [USER, 4 Nov 2026, a few weeks' use] **Too much:** "excellent at noticing and poor at knowing when to speak up." Each finding arrived as its own message, on some days every 30 minutes. There was no "stop telling me about these" control, and "rules set in chat don't always stick." — [Product Unfold](https://productunfoldbysheetal.substack.com/p/muse-inherited-facebooks-best-idea)
- [FILES, 6 Nov 2026] There is no quiet-hours setting. If the user wants fewer messages, the agent is told to update preferences "rather than promising the pipeline will go quiet." — [calls-texts-notifications.md](https://github.com/asgeirtj/system_prompts_leaks/blob/main/Meta/muse-agent/docs/calls-texts-notifications.md)

### Inferences
- The fishing-chat case is probably not a retrieval error, since the user had no banking memory to retrieve. It looks like generation under pressure to say something. A generator that must produce an item needs an easy "nothing to say" exit and a hard check that each item cites a real stored source.
- Muse's rule that items state their source would catch this only if code checked the source. A `verify_proactive_notifications` step existed on 24 Sep, yet incidents continued into November, so verification was insufficient, was bypassed, or did not cover this path.
- The "every 30 minutes" report conflicts with the documented one to three deliveries a day. Likely explanations are user-created scheduled jobs or connector events counted as proactive messages. Unresolved.
- Tests worth copying for a simulated evaluation: an unrelated aside in a topic chat, a proactive item with no source, a repeat after "already handled", a sensitive fact in a neutral question, and a chat preference that fails to persist.

### Gaps
- No independent measurement of proactive precision, or of how often irrelevant memories appear in ordinary replies.
- No clear published case was found of a *true, stored* memory being raised in the wrong side chat. Reported failures are fabricated, misattributed or too frequent.
- No Reddit or Hacker News thread, and no long-term diary from Every, The Verge, Platformer or Stratechery, surfaced in the searches run. That is a limit of the search, not proof of absence.

## 5. Are there Meta research papers or engineering posts on memory, personalisation or proactivity that plausibly inform Muse?

### Takeaway
Three 2026 papers with Meta authors address the same problems, and two bear directly on wrong-place memories. None says it is used in Muse, and no engineering post by the Muse team on memory was found.

### Cited Findings
- **PersonaMem-v3** (arXiv 2608.21381; v1 16 Jul 2026, v2 7 Oct 2026). Meta Recommendation Systems, University of Pennsylvania and MIT. Names an "over-personalization tax": better use of user context can bring more misuse. Four forms: fatigue, inappropriateness, irrelevance, sycophancy. "The agent may remember the right thing, but use it too often, too explicitly, or in the wrong context." — [arXiv](https://arxiv.org/abs/2608.21381), [PDF](https://arxiv.org/pdf/2608.21381)
- Its restraint tests include generic questions needing no personalisation, benign queries just after a sensitive event, repeated use of one preference, and do-not-personalise follow-ups. — [PDF, Table 6](https://arxiv.org/pdf/2608.21381)
- Results on restraint (higher is better): GPT-5.5 scored 75.4% with long raw context and 71.0% with written memory; Gemini-3.5-Flash scored 57.0% and 69.9%. On sensitive events, Gemini-3.5-Flash's privacy-leak violations fell from 36.6% of rows with raw context to 6.5% with written memory. The authors conclude that the effect of a memory module depends on the model. — [PDF, section 4](https://arxiv.org/pdf/2608.21381)
- **Remember When It Matters** (arXiv 2607.08716, 9 Jul 2026). Meta AI. A separate memory agent watches the main agent and decides "whether to inject a memory-grounded reminder or remain silent." Selective intervention beat always-on injection, passive exposure of the memory bank and general retrieval. Gains: +8.3 points on Terminal-Bench 2.0, +6.8 on τ²-Bench. These are task benchmarks, not personal-life conversations. — [arXiv](https://arxiv.org/abs/2607.08716)
- **PAHF, Learning Personalized Agents from Human Feedback** (arXiv 2602.16173, 18 Feb 2026). Meta Superintelligence Labs, Princeton and Duke, per the project page. Loop: ask before acting when ambiguous, ground the action in retrieved preferences, update memory from feedback when preferences drift. — [arXiv](https://arxiv.org/abs/2602.16173), [project page](https://personalized-ai.github.io)
- **nanoMuse** (arXiv 2610.08699, Oct 2026) is a Zhejiang University open-source counterpart to Muse, not Meta work, and a design paper without task results. — [arXiv](https://arxiv.org/pdf/2610.08699)
- [OFFICIAL] The muse.ai blog index listed six posts on 24 Dec 2026 (design, security, bug bounty, Muse Network, Interests connector, Poppy protocol). None is titled as a memory post. — [Muse blog](https://muse.ai/blog)

### Inferences
- Xiangjun Fan is an author on both PersonaMem-v3 and Remember When It Matters, so the two lines of work share people inside Meta. That does not link either to Muse.
- The papers and Muse's prompt converge on one idea: storing and retrieving is not the hard part; deciding whether to *use* or *mention* a memory is a separate decision that needs its own mechanism and test.
- PersonaMem-v3's model-dependence means a relevance policy tuned on one model may fail on another. Restraint tests should be rerun on each model change.

### Gaps
- No public statement links any paper to Muse, and "Active Memory" has no identified paper.
- How "Active Memory" training interacts with the prompt-level relevance rules is not public.
