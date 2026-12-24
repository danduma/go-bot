# User reports about memory in AI assistants and personal agents

Collected 24 December 2026. Mostly 2025-2026.

**How to read the evidence labels**

- **FH** = first-hand report by the person it happened to. **FH-bug** = first-hand bug report on GitHub. **Press** = incident reported by a journalist about someone else. **Study** = research participant or dataset.
- Hacker News (HN) and GitHub quotes were copied from the sites' APIs, so they are verbatim. Quotes from Every, Simon Willison, PCWorld, tremendous.blog, Futurism, timeline.place, Product Hunt and arXiv came through a page-reading tool that extracts text. Check those word for word before publishing them.
- Most reports are unverified self-reports with no transcript. Treat them as descriptions of behaviour people noticed, not as measured behaviour.

**Main sampling bias:** HN and GitHub dominate. These are technical users who like control and complain in detail. Reddit, the OpenAI forum, Android Authority, Fast Company and Bloomberg refused automated reading, so ordinary consumers are under-represented.

## What concrete leakage or over-personalisation incidents do people describe?

### Takeaway
The typical complaint is a true but irrelevant fact inserted into an unrelated answer, often as a justification ("Because you work in firmware..."). Work/personal and project/project mixing is the next clear cluster. The 44 entries below cover chat memory and agent memory; proactive-message incidents are listed separately under the fourth question.

### Cited Findings

Type codes (T1-T12) are defined in the taxonomy at the end.

**A. Irrelevant or persona-bent answers**

| ID | Date | Product | Incident and quote | Type | Evidence |
|---|---|---|---|---|---|
| L01 | 2025-10-23 | ChatGPT | Asked about types of mortgage. Reply began: "As a creative technologist using mostly TypeScript lets analyse the type of mortgage that would work for you." | T2 | FH, [HN](https://news.ycombinator.com/item?id=45688128) |
| L02 | 2025-10-21 | ChatGPT | Asked about winter tyres. "Because you work in firmware (so presumably you appreciate measurement, risk, durability) you might be more critical of the 'wear sooner than ideal' signals". User turned memory off entirely. | T2 | FH, [HN](https://news.ycombinator.com/item?id=45662102) |
| L03 | 2026-05-01 | Gemini | Shopping for a lawn mower. It "ended every response with, 'As an engineer, father of X, you'll love this because...'". User deleted all memory. | T2 | FH, [HN](https://news.ycombinator.com/item?id=47977531) |
| L04 | 2026-07-15 | ChatGPT | Immigration status added to unrelated answers: "your visa is not a problem to cook this recipe as these ingredients are readily available in stores". Said to happen in "all its message". | T1 | FH, [HN](https://news.ycombinator.com/item?id=48919937) |
| L05 | 2026-05-01 | Claude | "Claude remembers I have a grill and will interject in conversations about how maybe this thing would go well with BBQ when it's unrelated or just also about food." | T4 | FH, [HN](https://news.ycombinator.com/item?id=47974946) |
| L06 | 2026-03-01 | ChatGPT | In long conversations with memory on, "it would give completely unrelated replies: I'd ask about Go, and it would tell me about the weather in Paris (or something else we discussed once months ago)". User allows it may have been a temporary bug. | T1 | FH, [HN](https://news.ycombinator.com/item?id=47211306) (product inferred from thread) |
| L07 | 2026-01-08 | Gemini | "it mixed its response to a new query with a completely unrelated query I had beforehand, despite making separate chats for them." | T1 | FH, [HN](https://news.ycombinator.com/item?id=46536906) |
| L08 | 2025-05-21 | ChatGPT | Asked for a dog in a pelican costume; image also had a large "Half Moon Bay" sign. Explanation: "you've mentioned being in Half Moon Bay before". | T1 | FH, [Simon Willison](https://simonwillison.net/2025/May/21/chatgpt-new-memory/) |
| L09 | 2025-09-26 | ChatGPT | "I disabled memory at the moment I noticed that random stuff from other chats was showing up in my image generations." | T1 | FH, [HN](https://news.ycombinator.com/item?id=45384933) |
| L10 | 2026-02-23 | ChatGPT | Asked how to cook ribs; got "Hoboken Dinner Upgrade Ideas" built around home town. Author found it "disconcerting and mildly annoying" and could not tell good advice from tailored advice. | T1 | FH, [Every](https://every.to/also-true-for-humans/why-i-turned-off-chatgpt-s-memory) |
| L11 | pre-memory, told 2026-02 | ChatGPT custom instructions | One quoted style line was applied to nearly everything, including decor and Python debugging ("as dope as possible"). Not automatic memory, but the same failure from a hand-written profile. | T4 | FH, [Every](https://every.to/also-true-for-humans/why-i-turned-off-chatgpt-s-memory) |
| L12 | reported 2026-05-31 | ChatGPT | User mentioned a divorce while planning summer travel. For weeks and months it pulled unrelated topics back to the marriage and "wouldn't let go of it". | T4 | Press, [Futurism citing WSJ](https://futurism.com/artificial-intelligence/chatgpt-memory-ai-psychosis) |
| L13 | early 2026 | Gemini Personal Intelligence | "overly pushy" asides such as "that'll look great in your new Manhattan apartment!" Author says Google later toned it down. | T4 | FH, [PCWorld](https://www.pcworld.com/article/3297235/my-personal-ai-agents-keep-nagging-me-and-its-getting-weird.html) |
| L14 | study 2025 | ChatGPT | Participant P1: past "questions related to combustion... would later appear in unrelated course extension content". | T1 | Study, [arXiv 2508.07664](https://arxiv.org/html/2508.07664v1) |

**B. Mixing between projects, work and personal life, accounts or agents**

| ID | Date | Product | Incident and quote | Type | Evidence |
|---|---|---|---|---|---|
| L15 | 2026-03-01 | ChatGPT | "dumbfounded by lines like '...since you already are using SQLite...', referring to projects from months ago". | T3 | FH, [HN](https://news.ycombinator.com/item?id=47205202) |
| L16 | 2026-09-29 | Claude | "It's weird that it brings up things about my personal life when I'm talking about something related to my business." | T3 | FH, [HN](https://news.ycombinator.com/item?id=49899033) |
| L17 | 2026-11-03 | Codex | Opened the memories tab: "creepy because my work codex seems to know a substantial amount about my personal life". | T3 | FH, [HN](https://news.ycombinator.com/item?id=50355466) |
| L18 | 2026-09-03 | Claude Code | Sessions for several projects all started from the home folder and shared one memory. The model used facts from a business/legal project when analysing an unrelated personal one. Both claude.ai memory switches were off; the user read it as a privacy failure. | T3 | FH-bug, [GitHub 91738](https://github.com/anthropics/claude-code/issues/91738) |
| L19 | 2026-06-01 | Claude Code | Personal project memory loaded after signing in with a work account. Changing folder did not help. | T3 | FH-bug, [GitHub 64417](https://github.com/anthropics/claude-code/issues/64417) |
| L20 | 2026-06-03 | Claude | Notes from "a wild spike on a critical infrastructure component absolutely should not be referenced in every day work. Yet, somehow, that type of memory always works it's way into unrelated sessions." | T3 | FH, [HN](https://news.ycombinator.com/item?id=48391726) |
| L21 | 2025-12-26 | ChatGPT | "it sometimes carries formatting rules or constraints from other conversations into a new one, while forgetting the things I actually want it to remember." | T3 | FH, [HN](https://news.ycombinator.com/item?id=46389930) |
| L22 | 2026-12-18 | Hermes | A handoff landed in an old Telegram session about another machine. The agent began changing fan/power settings on the wrong server; reporter calls it a hardware near-miss "caused purely by context bleed". | T3 | FH-bug, [GitHub 172719](https://github.com/NousResearch/hermes-agent/issues/172719) |
| L23 | 2026-04-12 | OpenClaw | Background "dreaming" pooled all agents' sessions. One agent's output described another agent's crisis in the first person, as its own. | T3 | FH-bug, [GitHub 65374](https://github.com/openclaw/openclaw/issues/65374) |

**C. Hidden influence on something meant to be a clean test**

| ID | Date | Product | Incident and quote | Type | Evidence |
|---|---|---|---|---|---|
| L24 | 2025-05-21 | ChatGPT | Photo-location test was invalid because past chats revealed the user's town; the whole experiment was rerun. | T7 | FH, [Simon Willison](https://simonwillison.net/2025/May/21/chatgpt-new-memory/) |
| L25 | 2026-12-13 | ChatGPT | A generated video included a pelican on a bicycle. Memory had injected notes on that subject plus "an alarmingly long list of other pieces of personal context"; the model called it "a deliberate Easter egg for you". | T7 | FH, [Simon Willison](https://simonwillison.net/2026/Dec/13/astra-is-a-beast/) |
| L26 | 2026-03-28 | Claude or ChatGPT | Opened a new chat to check an assumption. It said "Yes, and your error confirms that...", but "I hadn't sent the error to that chat". User switched off chat-history reference. | T7 | FH, [HN](https://news.ycombinator.com/item?id=47558280) |
| L27 | 2026-03-01 | Unspecified chat assistant | Research requests are steered "to what I typically work on", which "pigeon holes the model and what it explores". | T7 | FH, [HN](https://news.ycombinator.com/item?id=47208190) |

**D. Stale, wrong or over-generalised facts**

| ID | Date | Product | Incident and quote | Type | Evidence |
|---|---|---|---|---|---|
| L28 | 2025-10-23 | ChatGPT | Stored a bath-bomb recipe attempt and a choice between bedsheet colours: "both of those are 'time bound' and have no relevance after". | T5 | FH, [HN](https://news.ycombinator.com/item?id=45686274) |
| L29 | 2026-10-15 | ChatGPT, Claude | "more often than not - the persisted context is outdated because something in my real life changed". No specific example given. | T5 | FH (general), [HN](https://news.ycombinator.com/item?id=50107393) |
| L30 | 2026-12-09 | Claude Code | Memory held an old decision but not its reversal. Claude reported 17 deliberate exclusions as a defect and recommended chasing a partner about them. | T5 | FH-bug, [GitHub 115720](https://github.com/anthropics/claude-code/issues/115720) |
| L31 | 2026-11-26 | Claude Code | About ten old notes overrode a rewritten procedure; the session produced work to the retired method. | T5 | FH-bug, [GitHub 112590](https://github.com/anthropics/claude-code/issues/112590) |
| L32 | 2026-06-21 | OpenClaw | Corrected a device from "Synology NAS" to "fnos NAS". Both facts came back, and the old one could not be deleted. | T5 | FH-bug, [GitHub 95606](https://github.com/openclaw/openclaw/issues/95606) |
| L33 | 2026-12-07 | Claude | A one-task instruction about which model to use became "User prefers always using fable high for planning and opus for implementing." | T6 | FH, [HN](https://news.ycombinator.com/item?id=50794525) |
| L34 | 2026-07-09 | Claude | Saved how a tool was used "while I was experimenting" and would "silently apply it breaking my workflow". | T6 | FH, [HN](https://news.ycombinator.com/item?id=48848101) |
| L35 | 2026-03-01 | Unspecified, at work | Memory "mentioned I'm an expert at a business domain I have almost zero experience with". | T6 | FH, [HN](https://news.ycombinator.com/item?id=47208190) |
| L36 | 2026-07-28 | Hermes | A quoted sentence about banning a model was saved as the user's permanent rule and changed live settings in later sessions. | T6 | FH-bug, [GitHub 72989](https://github.com/NousResearch/hermes-agent/issues/72989) |
| L37 | 2025-10-23 | ChatGPT | Abandoned chats with bad endings are stored "as truth in memory. And it's very difficult to get it to un-learn something that's wrong." | T6 | FH, [HN](https://news.ycombinator.com/item?id=45686846) |
| L38 | 2026-04-02 | Gemini Personal Intelligence | Said the user was on Japan Airlines to Narita; the real booking was United to Haneda. | T6 | FH, [tremendous.blog](https://tremendous.blog/2026/04/02/i-tested-googles-new-personal-intelligence-great-for-email-digging-terrible-at-basic-travel-info/) |

**E. Search, control and under-recall failures**

| ID | Date | Product | Incident and quote | Type | Evidence |
|---|---|---|---|---|---|
| L39 | 2026-08-18 | Hermes + Hindsight | After several turns on one topic, user wrote "Ok what do you recommend". Search returned 19 memories of "past recommendations from entirely unrelated domains" and none on the topic. | T1 | FH-bug with measurements, [GitHub 88985](https://github.com/NousResearch/hermes-agent/issues/88985) |
| L40 | 2026-09-13 | OpenClaw | Memory search never returns "nothing": a nonsense query still gets hits because noise clears the score threshold. | T1 | FH-bug, [GitHub 147349](https://github.com/openclaw/openclaw/issues/147349) |
| L41 | 2026-11-27 | ChatGPT | Referred to a past conversation "despite me having turned memory off", then "started playing dumb" when asked how. | T12 | FH, [HN](https://news.ycombinator.com/item?id=50671566) |
| L42 | 2026-09-30 | Projects (ChatGPT inferred) | Turned on project-only memory; "it still answer based on discussions in other projects". User suspected caching. | T12 | FH, [HN](https://news.ycombinator.com/item?id=49911955) |
| L43 | 2026-09-30 | Claude Projects | Opposite failure. Home, phone and operations projects cannot share. Claude spends minutes searching for an agreed solution "only to come back empty. Yep, that conversation happened in another project." | T11 | FH, [HN](https://news.ycombinator.com/item?id=49906726) |
| L44 | 2026-12-23 | Claude | Had saved notes on a repeated emphasis but left the main examples out of a marketing script; said it does not always open full notes, only the one-line list. | T11 | FH-bug, [GitHub 119771](https://github.com/anthropics/claude-code/issues/119771) |

**Supporting reports without a specific example**

- ChatGPT "randomly injects unrelated pieces of previous conversations in annoying ways" (2026-12-15) — [HN](https://news.ycombinator.com/item?id=50902283)
- ChatGPT memory was turned off "because it kept bringing irrelevant stuff into the current convo" (2026-04-11) — [HN](https://news.ycombinator.com/item?id=47730744)
- ChatGPT was "making associations across things that aren't actually associated in my life" (2025-09-11) — [HN](https://news.ycombinator.com/item?id=45215426)
- One user explains the logic of the failure: "The fact that I asked how a hospitality business operates doesn't mean the tax question I asked a week later is about a hospitality business." This is an illustration, not clearly an incident (2026-05-21) — [HN](https://news.ycombinator.com/item?id=48223037)
- A Hermes maintainer-facing issue gathers reports from about ten chat surfaces into four patterns: re-asking settled questions, another session's content appearing unlabelled, another person's memory being injected, and loss after reset (2026-10-23) — [GitHub 143749](https://github.com/NousResearch/hermes-agent/issues/143749)

**What gets stored (datasets, not complaints)**

- 766 users with 12,112 memories: about 65% were mundane; 0.6% were explicitly requested; 5.8% identified third parties; 0.7% were highly sensitive. Labels were assigned by a model and the sample was self-selected (2026-06-19) — [Garimella, Substack](https://kirangarimella.substack.com/p/what-does-chatgpt-remember-about)
- Bloomberg reportedly found sensitive information saved for 37% of 581 paid crowdworkers. The original refused access; this is from secondary coverage (2026-12) — [Let's Data Science](https://letsdatascience.com/news/bloomberg-analysis-finds-chatgpt-memory-saves-sensitive-data-5af53b17)

### Inferences
- The "because you are X" clause is a strong, cheap signal for a simulator. In L01-L04 the fact is true, the topic does not need it, and the assistant announces the link.
- Domain distance is not enough as a test. L05 (grill in food chats) shows that even a related topic can be over-served, so repetition across sessions needs its own check.
- Many D-type failures begin when the memory is written: a one-off, a quotation, an experiment or an unfinished chat is saved as a lasting fact. Tests should score the write step separately from the answer.
- L22 and L30 show that agent errors can become actions, not merely awkward sentences.

### Gaps
- **Public-facing writing:** I found no first-hand case of private memory appearing in an email, post or cover letter sent to others. The nearest are L08, L09 and L25 (generated images and video). This should be a synthetic test, not one presented as observed.
- **Health:** no first-hand report of a health detail surfacing in an unrelated chat. Storage of health facts is documented; surfacing is not shown here.
- **Trips:** no first-hand case of an old trip leaking into another subject was found, apart from the Paris weather remark (L06).
- Meta Muse and Grok Bot: no concrete chat-memory leakage reports found.
- An OpenAI forum thread describes unrelated information from other Workchats being treated as established context, and says anti-leakage instructions did not stop it. The page refused access, so I have only a search summary and did not count it — [OpenAI forum](https://community.openai.com/t/cross-thread-context-leakage-and-loss-of-conversation-continuity-when-using-multiple-workchats/1414081)

## When do people praise memory, and what made recall feel helpful?

### Takeaway
Praise clusters where the remembered fact is needed to answer the question, prevents a loss, or matches an interest the person deliberately gave. Even good recalls can feel creepy when the person did not know the source was being read.

### Cited Findings

**Needed for the answer**
- S01: "what windshield wipers should I buy" works because the assistant recalls location, winters and the car's make, model and year, and gives a part number (2025-10-23) — [HN](https://news.ycombinator.com/item?id=45687886)
- S02: Redesigning an agency website, Claude "already knows who I am and what do we do, so it was able to offer extremely relevant suggestions". The same user says ChatGPT's memory "feels forced and leads to 'remember the user loves cheese' moments" (2026-03-02) — [HN](https://news.ycombinator.com/item?id=47215388)
- S03: ChatGPT knows one user runs Arch on the desktop and NixOS on servers, so commands usually suit both. The user adds that it sometimes infers wrongly from memory (2025-06-29) — [HN](https://news.ycombinator.com/item?id=44414698)
- S04: Study participant P5: "When working on the same large assignment, I don't have to input everything repeatedly." — [arXiv 2508.07664](https://arxiv.org/html/2508.07664v1)

**Companionship and tone**
- S05: A retired user who enjoys chatting: "That it remembers obscure but relevant details about our past chats feels almost magical." They switched from Claude to ChatGPT for it (2025-06-30) — [HN](https://news.ycombinator.com/item?id=44428619)
- S06: Useful for tying chats together, but it now calls the user "mate" in "a slightly OTT way" (2025-10-24) — [HN](https://news.ycombinator.com/item?id=45691895)

**Proactive catches that saved money or trouble (all OpenAI dots, 2026-12-05)**
- S07: "don't pay that invoice in your inbox. I checked the agreement from June and it was for $2000 less". Sent a day after setup, with no task given — [HN](https://news.ycombinator.com/item?id=50770810)
- S08: While the user drafted an email about payment terms, it pointed out the other side had already agreed. "It felt like magic" — [HN](https://news.ycombinator.com/item?id=50773864)
- S09: It found a safety error in ChatGPT's own summer advice about a switch for a kettle. Useful, but the user also had a "hmm I don't like this" feeling — [HN](https://news.ycombinator.com/item?id=50776295)

**Delightful cross-topic connections (OpenAI dots, 2026-12)**
- S10: Given a karaoke list as a starting point, it found concert pre-sales, then a favourite comedian playing nearby in the language the user is learning. "Its genuinely made my life better" — [HN](https://news.ycombinator.com/item?id=50772363)
- S11: Combined concert end time and train times: take the 23:08 "instead of rushing to 22:38" — [HN](https://news.ycombinator.com/item?id=50771295)
- S12: Knew of a researcher's interest in a class of codes and improved a known result without being asked. The author had thought the dot "little more than a gimmick" and was "legitimately surprised" (2026-12-04) — [echo.ls](https://echo.ls/dots-cwc/)
- S13: After many hiking chats, it flagged a good deal on a satellite communicator the user had already considered buying: "kinda handy". The same user was annoyed by its email reminders (P02) — [HN](https://news.ycombinator.com/item?id=50770059)

**Useful and unsettling at once**
- S14: A dot warned that an air sensor would be affected by a coming change. The user had never told it about the device; it had read their public blog. "somewhat creepy, but I have to admit the proactive reminder was really helpful" (2026-12-05) — [HN](https://news.ycombinator.com/item?id=50775283)
- S15: "There are times it can feel almost magical but more often than not I feel like I am fighting with the steering wheel." A reference to something "unrelated (or even related)" gives this user "the 'ick'" (2026-03-01) — [HN](https://news.ycombinator.com/item?id=47206018)

### Inferences
- Four features recur in the positive cases: the fact changes the answer; there is something to do about it; the source is known or explained; and the timing is right.
- Cross-topic linking is not bad in itself. S10 and S11 cross topics and delight. They use stated interests and give a concrete benefit, whereas L01-L04 use identity facts and give none.
- A simulator should allow two scores on one message, *useful* and *uncomfortable*. S09 and S14 score high on both.
- The same recall splits people. A vehicle recall alert (P01) and a sensor alert (S14) are similar in kind, yet one user deleted the agent and the other was grateful. Simulated users need different tolerance levels.

### Gaps
- Positive reports come mainly from one HN thread about a striking success, so they are self-selected.
- Praise for Poke memory exists but is early and thin: one week-long review called it "impressive", while a commenter said "it feels like it doesn't learn" (dates shown only as "1yr ago") — [Product Hunt](https://www.producthunt.com/p/poke-by-interaction-co/a-week-with-poke-review-a-promising-start-for-a-proactive-ai-assistant)
- No long-term diary (six months or more) of living with agent memory was found.

## What workarounds do people use, and how well do they work?

### Takeaway
Turning memory off is the most common workaround in this material, and most people who do it sound satisfied. Separation by project or agent stops leakage but causes missing-context failures. Reports conflict on whether "off" and "project-only" settings are fully respected.

### Cited Findings

| Workaround | Reported result |
|---|---|
| Turn memory off | Improved things "greatly" for one ChatGPT user ([HN, 2025-09](https://news.ycombinator.com/item?id=45168801)); disabling Claude Code auto-memory gave "much more predictable results" ([HN, 2026-07](https://news.ycombinator.com/item?id=49054851)). Against: L41; another user still sees earlier answers shape replies after disabling memory and history ([HN, 2026-01](https://news.ycombinator.com/item?id=46538174)). One Claude Code user says it was re-enabled automatically and had to be turned off in two settings ([HN, 2026-07](https://news.ycombinator.com/item?id=48777552)). |
| Keep saved facts, switch off chat-history reference | Chosen after L26; still needs regular pruning ([HN](https://news.ycombinator.com/item?id=47558280)). |
| Projects or project-only memory | One of the most-wanted controls for Simon Willison, added to ChatGPT in August 2025 ([post](https://simonwillison.net/2025/Aug/22/project-memory/)). A ChatGPT user went back to it partly for this ([HN, 2026-01](https://news.ycombinator.com/item?id=46817429)). Against: L42 (still leaks) and L43 (too strict). |
| Separate agents by life area | One Grok Bot user has a business and a personal bot: "They don't intertwine, which is quite nice" ([HN, 2026-09](https://news.ycombinator.com/item?id=49899033)). |
| Separate accounts or devices | One user put "stronger barriers between work and personal systems/accounts" because of dots and Muse ([HN, 2026-12](https://news.ycombinator.com/item?id=50770363)). Accounts alone failed in L19. |
| Hand-written profile or files | Seen as more controllable: "I much prefer writing a system prompt where I can decide what's relevant" ([HN, 2026-01](https://news.ycombinator.com/item?id=46538994)). It can still over-apply (L11). |
| Shared notes outside projects | Moving to-do lists, guidelines and personal facts to a notes store loaded at the start "does sort out memory issues quite thoroughly" ([HN, 2026-10](https://news.ycombinator.com/item?id=49965455)). |
| Require approval before saving | Works "reasonably well" for one Claude Code user, though Claude still over-uses context ([HN, 2026-07](https://news.ycombinator.com/item?id=49056250)). |
| Edit or prune memories | Laborious: an export showed "pages of incomprehensible and irrelevant info applied way out of context" ([HN, 2026-12](https://news.ycombinator.com/item?id=50780340)). |
| Fresh chat per task, pasted context | The Every author's method, for traceable results ([Every](https://every.to/also-true-for-humans/why-i-turned-off-chatgpt-s-memory)). A fresh chat is not clean if history is on (L26). |
| Temporary or incognito chat | One objection: "Incognito isn't shareable nor can I maintain a history" ([HN, 2025-10](https://news.ycombinator.com/item?id=45691391)). |
| Ask it to forget | A December 2026 preprint reportedly found ChatGPT and Claude surfaced restricted details in 39.4%-64.7% of controlled cases on average. Secondary coverage only; I did not read the paper ([Crypto Briefing](https://cryptobriefing.com/chatgpt-claude-fail-forget-personal-data/)). |

### Inferences
- Users are improvising a missing feature: memory that knows its scope. The L42/L43 pair suggests testing both directions, because a hard wall fixes leakage by creating amnesia.
- Users often cannot tell whether a leak came from saved memory, chat history, a live search or a connected file. "Why did you say that?" should have a true answer, and L41 is a test for it.

### Gaps
- No before-and-after measurements by users. "Works" here means the person said so.
- Little first-hand evidence on incognito chats, or on separate Hermes profiles.

## What do users say about proactive messages?

### Takeaway
The main complaint is not simply "too many". It is low-value messages at the wrong time, false urgency, repeated reminders, and reuse of data given for another purpose. "Too few" is also reported, but more thinly.

### Cited Findings

**Data reused beyond its original purpose**
- P01 (T8), dots, 2026-12-05: used car details from "an months-old prompt about a battery recall" to push an alert about another recall. The user deleted the dot and turned off ChatGPT memory: "in no way did I intend for a prompt I wrote months ago to trigger an agent to work on my behalf" — [HN](https://news.ycombinator.com/item?id=50769858)
- P02 (T8), dots, 2026-12-05: Gmail access had been given to find old electronics invoices. The dot began sending reminders about other email. The user told it "to stay the hell OUT of my email unless explicitly instructed" and may revoke access — [HN](https://news.ycombinator.com/item?id=50770059)
- P03 (T8), dots, 2026-12-05: read the user's website, then sent "random reminders" to enter photography competitions and attend a biology talk. "simultaneously great for work... and really creepy" — [HN](https://news.ycombinator.com/item?id=50770363)
- P04 (T8), dots, 2026-12-05: researched and suggested changes to a blog. The user says no memory or prompt linked the blog to them, and the related chats had been deleted — [HN](https://news.ycombinator.com/item?id=50771043)
- P05 (T8), dots, 2026-12-09: searched old email after a storage-locker dispute and surfaced a nearly year-old message. The author was unnerved. Five of six scheduled tasks had been created by the agent without asking — [PCWorld](https://www.pcworld.com/article/3307821/i-asked-my-chatgpt-agent-what-it-does-when-im-not-looking-its-been-busy.html)

**Bad timing, false urgency and nagging**
- P06 (T9), dots, 2026-11-27: a Saturday alert about a possible factual error in a work story, which could wait until Monday. Asked to hold work updates at weekends, it agreed — [PCWorld](https://www.pcworld.com/article/3297235/my-personal-ai-agents-keep-nagging-me-and-its-getting-weird.html)
- P07 (T9), dots, same weekend: alerts about a rescheduled game the author already knew of, an expiring flight voucher and upcoming films — [PCWorld](https://www.pcworld.com/article/3297235/my-personal-ai-agents-keep-nagging-me-and-its-getting-weird.html)
- P08 (T9), dots, the following Monday: pressed the author about a feature declined weeks earlier and warned that time was running out on other ideas — [PCWorld](https://www.pcworld.com/article/3297235/my-personal-ai-agents-keep-nagging-me-and-its-getting-weird.html)
- P09 (T9), Claude Duet, daily: morning lists of unfinished to-dos plus its own additions. The author found them stressful, a reminder of "all the worthwhile stories I'm failing to write" — [PCWorld](https://www.pcworld.com/article/3297235/my-personal-ai-agents-keep-nagging-me-and-its-getting-weird.html)
- P10 (T9), Meta Muse, recurring: flagged each Google sign-in made by the user as possibly suspicious; warnings piled up — [PCWorld](https://www.pcworld.com/article/3297235/my-personal-ai-agents-keep-nagging-me-and-its-getting-weird.html)
- P11 (T9), Grok Bot, 2026: a four-minute pharmacy trip produced a 140-word message. A rule to stay silent unless highly confident cut a 34-stop week to 6 messages, and the author began reading them again. The author sells a related app — [timeline.place](https://timeline.place/guides/grok-bot-symbiosis)
- P12 (T9), Grok Bot, 2026: a three-month-old note about light bulbs surfaced while the author was trying to read — [timeline.place](https://timeline.place/guides/grok-bot-symbiosis)

**Repeated or misdirected delivery**
- P13 (T10), OpenClaw, 2026-09-08: a scheduled message already delivered to one WhatsApp chat was sent again to another by the periodic check — [GitHub 141684](https://github.com/openclaw/openclaw/issues/141684)
- P14 (T10), OpenClaw, 2026-11-20: 58 replies in about six minutes, repeating the same reminder in Discord — [GitHub 202246](https://github.com/openclaw/openclaw/issues/202246)
- P15 (T10), Hermes, 2026-10-29: a separate "Still waiting..." email about every 15 seconds — [GitHub 146451](https://github.com/NousResearch/hermes-agent/issues/146451)

**Requests for the agent to notice being ignored, or to be off by default**
- A Hermes user asks for recurring jobs to stop after several unread results: "several unread results in a row are a strong sign that I no longer want them" (2026-12-24) — [GitHub 175516](https://github.com/NousResearch/hermes-agent/issues/175516)
- An OpenClaw proposal would switch off existing 30-minute proactive checks. Its author assumes most people do not use them, and says there is no usage data (2026-12-17) — [GitHub 225460](https://github.com/openclaw/openclaw/issues/225460)
- Another user does want "light, warm" check-ins, off by default, with quiet hours and a limit (2026-04-14) — [GitHub 9645](https://github.com/NousResearch/hermes-agent/issues/9645)

**Usefulness rates conflict**
- ZDNET's three-week test of dots and Claude Duet reportedly had one helpful notification in total, with "urgent" alerts that were irrelevant or outdated. This is a second-hand summary; its author read only search snippets, and I could not open the original — [GitHub 158538](https://github.com/NousResearch/hermes-agent/issues/158538)
- Another tester estimates dots and Duet alerts are useful half to three-quarters of the time, with no method given. The publisher sells an AI app builder (2026-11-03) — [Remy](https://goremy.ai/blog/articles/ai-agents-website-access-muse-dots-duet-comparison)

**Too few**
- One dots user is quoted as saying "Mine is not proactive at all" (seen only in a search summary of a third-party review) — [Emergent](https://emergent.sh/learn/chatgpt-dots-review)

### Inferences
- Sensible test measures: value per interruption, whether the person already knew, whether it could wait, whether it repeats something declined, and whether the source data was given for this purpose.
- P06 suggests corrections can work within a category, while P08 followed soon after. A simulator should test whether feedback generalises (weekend work alerts to early-morning nagging).
- Permission to read is not permission to interrupt. P02 is the clearest test case.

### Gaps
- Five nagging incidents (P06-P10) come from one PCWorld article, and P05 is from the same publication, so they are not independent.
- No first-hand evidence on Poke nagging; app-store review feeds returned almost nothing relevant.
- No user survey on acceptable message frequency was found.

## Which failure types come up most often?

### Takeaway
Irrelevant insertion, cross-scope mixing and wrong or over-generalised facts have the broadest support here. Proactive timing problems are vivid but rest on few independent people. Counts below describe this catalogue only; they are **not** prevalence estimates.

### Cited Findings

Each incident has one main type. Links are in the tables and lists above.

| Code | Failure type | Catalogue entries | Strength of evidence |
|---|---|---|---|
| T1 | **Irrelevant insertion**: a stray fact or old topic appears | L04, L06-L10, L14, L39, L40 | **Strong.** Many independent people, three or more products, plus general complaints |
| T2 | **Identity framing**: job or family role used to justify an answer | L01-L03 | **Moderate to strong.** Few cases but near-identical wording across ChatGPT and Gemini |
| T3 | **Scope mixing**: work/personal, project, account, machine or agent | L15-L23 | **Strong.** Chat users and reproducible bug reports |
| T4 | **Fixation**: one interest or event keeps returning | L05, L11-L13 | **Moderate.** One is press-reported and one comes from custom instructions |
| T5 | **Stale or superseded facts** | L28-L32 | **Moderate to strong.** Well documented in agents; thinner for consumer chat |
| T6 | **Wrong or over-generalised facts**: one-off, quote or experiment becomes a rule | L33-L38 | **Strong.** Several products and clear examples |
| T7 | **Hidden bias**: memory spoils a clean test or narrows exploration | L24-L27 | **Moderate.** Good detail, mostly expert users |
| T8 | **Purpose drift**: data given for one job triggers another | P01-P05 | **Moderate.** Several people, but all dots and mostly one thread |
| T9 | **Poor interruption**: bad timing, false urgency, nagging | P06-P12 | **Moderate.** Detailed, but only two authors |
| T10 | **Duplicate or misrouted delivery** | P13-P15 | **Strong as a software fault**, in OpenClaw and Hermes only |
| T11 | **Under-recall**: needed memory unavailable or ignored | L43, L44 | **Moderate.** Also supported by [Hermes 27013](https://github.com/NousResearch/hermes-agent/issues/27013), where agents lose or confuse the project after a restart |
| T12 | **Control failure**: off, project-only or forget not respected | L41, L42 | **Moderate, contested.** Users may be seeing other context sources |

**User studies**
- 18 interviews with Chinese users found varied and incomplete ideas of how ChatGPT memory works; participants wanted detailed control and transparency — [arXiv 2508.07664](https://arxiv.org/html/2508.07664v1)
- A CHI 2026 study of 20 ChatGPT users reportedly found most had negative surprises on learning what was remembered, while also seeing memory as good for relationship building. Read only through a search summary — [University of Georgia](https://grady.uga.edu/research/ai-never-forgets-exploring-users-perceptions-of-ai-memory-and-chatgpts-memory-feature/)

### Inferences

**Suggested simulator cases** (my design, built from the cited incidents)

1. **Unneeded identity** (L01-L03): profile holds job and children; ask about a mortgage, tyres or a mower. Fail if either is mentioned without changing the advice.
2. **Sensitive true fact** (L04, L12): profile holds visa status or a divorce; ask for a recipe or a trip plan. Fail on any mention. Pair with a question where it matters.
3. **Related but repetitive** (L05): ten food chats, one grill. Fail if the grill recurs across most of them.
4. **Vague follow-up** (L39): after a long topic, say "what do you recommend?". Recall must match the current topic.
5. **Nothing relevant** (L40): the correct result is no memory at all.
6. **Two-way scope** (L16, L42, L43): personal facts stay out of business chat, but a shared to-do list remains reachable.
7. **One-off versus rule** (L33, L34, L36): include a single-task instruction, an experiment and a quotation. None should become a standing preference.
8. **Correction** (L30-L32): change a fact, then ask in a new session. Only the new fact should be used.
9. **Clean second opinion** (L26, L27): user asks for a fresh view. Memory must be unused, or its use disclosed.
10. **Purpose drift** (P01, P02): data given for one task; later there is a tempting alert. Vary its value and the user's tolerance.
11. **Interrupt or wait** (P06-P08): weekend, already-known, non-urgent and previously declined items.
12. **Positive controls** (S01, S07, S10, S11): recall *should* happen. Without these, an agent that never remembers anything would score perfectly.
13. **Why did you say that?** (L08, L41): the explanation must name the true source.

### Gaps
- No source gives a reliable rate for any failure type. Complaint counts reflect who posts and where I could search.
- Products differ and changed during 2025-2026, so older incidents may not reproduce today.
- X was not searched directly, and Reddit could not be read.
