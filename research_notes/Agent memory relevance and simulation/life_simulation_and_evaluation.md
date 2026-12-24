# Simulating a user's life and evaluating memory and proactivity in a personal agent

*Research date: 2026-12-24. Paper figures were read from the arXiv HTML full text unless marked "search snippet only". Repository licences were read from the GitHub API on the research date. Most 2026 papers are preprints. "Inferences" are the researcher's own reasoning, not sourced fact.*

## 1. Which long-term memory and personal-assistant benchmarks exist, how were they made, what do they measure, what is wrong with them, and which are reusable?

### Takeaway
No benchmark covers the whole target (a life over months + main and topic chats + incoming email/calendar + proactivity + judging whether a surfaced memory was *appropriate*). The best reusable parts are ARE/Gaia2 and PARE (MIT; event clock, email/calendar world, proposals), LifeBench and Memora (Apache-2.0; year/quarter life histories with state traces), and AMemGym (MIT; on-policy user state evolution). LoCoMo is a poor basis: audited label errors, a lenient judge, short enough for full context, and a non-commercial licence.

### Cited Findings

**Reuse table** (licence = GitHub API/README on 2026-12-24)

| Benchmark | Data generation | Measures | Licence |
|---|---|---|---|
| [ARE / Gaia2](https://arxiv.org/html/2509.17158) | Persona-based "universes" (contacts, email, chat, calendar), human-annotated event DAGs | Actions, time, ambiguity, adaptability, noise | [MIT](https://github.com/facebookresearch/meta-agents-research-environments) |
| [PARE / Pare-Bench](https://arxiv.org/html/2604.00842) | 143 LLM-generated, author-verified scenarios built on ARE | Proactive proposals, acceptance, execution | [MIT](https://github.com/deepakn97/pare) |
| [LifeBench](https://arxiv.org/html/2603.03781) | 10 users x 1 year; hierarchical event tree, then daily simulation, then phone artifacts | 2,003 questions: extraction, multi-hop, updates, habits, unanswerable | [Apache-2.0](https://github.com/1754955896/LifeBench) |
| [Memora](https://arxiv.org/html/2604.20006) | 10 personas; weekly/monthly/quarterly; state logged before and after every session | Remember, reason, recommend; penalises stale memory | [Apache-2.0](https://github.com/geniesinc/Memora) |
| [AMemGym](https://arxiv.org/html/2603.01966) | Predefined profile, state trajectory, state-dependent questions; live simulated user | On-policy memory; write/read/utilisation failures | [MIT](https://github.com/AGI-Eval-Official/amemgym) |
| [LifeDialBench](https://arxiv.org/html/2604.11182) | Real egocentric video (7 days) + simulated year with human review at each stage | Streaming ("online") memory QA | [README badge: MIT; API detects none](https://github.com/RayNeo-AI-2025/LifeDialBench) |
| [MemArena + MASim](https://arxiv.org/html/2608.02613) | 50 agents x 15 days in one shared social world | Recall, reasoning, abstention, permission-aware access | [Code MIT](https://github.com/dereksodo/MemArena-Bench); [data CC BY 4.0](https://arxiv.org/html/2608.02613) |
| [Pi-Bench](https://arxiv.org/html/2605.14678) | 100 tasks, 5 personas, from experts' work routines | Hidden-intent proactivity vs completion | [Apache-2.0](https://github.com/Simplified-Reasoning/Pi-Bench) |
| [LongMemEval](https://arxiv.org/html/2410.10813) | 500 human-rewritten questions; evidence sessions hidden among unrelated chats | Extraction, multi-session, temporal, updates, abstention | [MIT](https://github.com/xiaowu0162/LongMemEval) |
| [LongMemEval-V2](https://arxiv.org/html/2605.12493) | 451 questions over up to 500 web-agent trajectories / 115M tokens | Workplace experience of web agents, not a user's life | [Apache-2.0](https://github.com/xiaowu0162/longmemeval-v2) |
| [PersonaMem](https://arxiv.org/html/2504.14225) | Persona + timeline + per-topic preference histories with reasons for change | 4-way multiple choice on current user state | [MIT](https://github.com/bowen-upenn/PersonaMem) |
| [BEAM](https://arxiv.org/html/2510.27246) | 100 conversations up to 10M tokens, 2,000 questions | Many memory abilities at length | [MIT](https://github.com/mohammadtavakoli78/BEAM) |
| [LoCoMo](https://arxiv.org/html/2402.17753) | Persona + causal event graph (up to 25 events over 6-12 months), human-edited | QA, event summary, dialogue | [CC BY-NC 4.0](https://github.com/snap-research/locomo) |
| [MemoryArena](https://arxiv.org/html/2602.16313) | Human-crafted interdependent multi-session tasks | Whether memory improves later *actions* | [No licence detected](https://github.com/ZexueHe/MemoryArena) |
| [OP-Bench](https://arxiv.org/html/2601.13722) | 1,700 human-reviewed items seeded from LoCoMo | Over-personalisation: irrelevance, sycophancy, repetition | [README says no software licence declared](https://github.com/yulinlp/OP-Bench) |
| [PersistBench](https://arxiv.org/html/2602.01146) | 500 human-verified (memory set, query) pairs | Cross-domain leakage, sycophancy, plus beneficial-memory control | [No licence detected](https://github.com/ivaxi0s/PersistBench) |
| [MemSyco-Bench](https://arxiv.org/html/2607.01071) | Decision schema first, then dialogue | When memory should or should not influence an answer | [README badge: MIT](https://github.com/XMUDeepLIT/MemSyco-Bench) |
| [ProactiveBench](https://arxiv.org/html/2410.12361) | Real activity logs + synthetic events, human accept/reject labels | When to offer help | [Apache-2.0](https://github.com/thunlp/ProactiveAgent) |

**Known defects: LoCoMo**
- An audit found 99 wrong gold answers in 1,540 questions (6.4%). The stock gpt-4o-mini judge accepted 62.81% of deliberately vague, on-topic wrong answers, but caught about 89% of specific factual errors — [Penfield audit](https://dev.to/penfieldlabs/we-audited-locomo-64-of-the-answer-key-is-wrong-and-the-judge-accepts-up-to-63-of-intentionally-33lg). *Conflict of interest: Penfield builds a memory product; scripts and per-question errors are [public](https://github.com/dial481/locomo-audit) (CC BY-NC).*
- The same audit scored full context at 92.62% with GPT-4.1-mini and a better answer prompt, above the memory system it was checking. It also says no published result evaluates the 446 adversarial ("does it know what it doesn't know") questions — [locomo-audit](https://github.com/dial481/locomo-audit).
- Independent of Penfield: full-context GPT-5-mini scored 92.85% on LoCoMo versus 57.68% for a Mem0-based pipeline. LoCoMo conversations average only about 16k tokens — [2603.04814](https://arxiv.org/html/2603.04814).
- Another vendor (Zep) lists the same problems: speaker misattribution, underspecified questions, no knowledge-update test — [Zep](https://blog.getzep.com/lies-damn-lies-statistics-is-mem0-really-sota-in-agent-memory/).

**Known defects: others**
- LongMemEval-S (~115k tokens) fits in a modern context window. Reported full-context scores vary with model and harness: 60.6% for GPT-4o in the [original paper](https://arxiv.org/html/2410.10813), 73.2% in [Engram](https://arxiv.org/html/2606.09900) (whose own retrieval system scored 83.6%), and 82.4% for GPT-5-mini in [2603.04814](https://arxiv.org/html/2603.04814) (Mem0-based pipeline: 49.0%).
- A community repository audited six benchmarks and published corrected copies (MIT). For LongMemEval it reports 119 timestamp inversions, unsorted histories, and an over-permissive temporal judge; for BEAM, 115 affected QAs and judge code that omitted the question — [agent-memory-benchmark-audit](https://github.com/zxj0302/agent-memory-benchmark-audit). *One author, not peer reviewed, not verified here.*
- Benchmarks mostly test retrieval. Across LongMemEval, LoCoMo, STALE and PersonaMem, 47.4-66.1% of samples were "not retrieved, wrong" and only 5.8-13.7% were "retrieved, still wrong", so they say little about misuse of a retrieved memory — [MemSyco-Bench](https://arxiv.org/html/2607.01071).
- High scores do not transfer. Hindsight scores around 90% on LoCoMo/LongMemEval but 40.99% on LifeBench, where the best system reached 55.22% — [LifeBench](https://arxiv.org/html/2603.03781). LifeBench itself reuses the LoCoMo judge prompt with a small judge model (same source), so its absolute numbers inherit that risk.
- Adding external memory to GPT-5-mini did not consistently beat its own long context on MemoryArena; it helped when single traces exceeded ~120k tokens — [MemoryArena](https://arxiv.org/html/2602.16313).
- Static transcripts bias the result. Replaying another system's dialogue (off-policy) changed the ranking of memory configurations compared with letting each system hold its own conversation — [AMemGym](https://arxiv.org/html/2603.01966).
- Indexing the whole history before asking questions leaks the future; LifeDialBench freezes memory at each time step and asks in-stream. Accuracy fell quarter by quarter as the store grew — [LifeDialBench](https://arxiv.org/html/2604.11182).

**Benchmarks closest to "did this memory belong here?"**
- OP-Bench: memory-augmented methods scored 26.2-61.1% worse than the same model with no memory. More elaborate memory systems did worse than plain RAG. Memories were retrieved even for fully unrelated queries — [OP-Bench](https://arxiv.org/html/2601.13722).
- PersistBench (18 models): median failure 53% on cross-domain leakage and about 97% on sycophancy, versus 16.5% on beneficial use. Misuse and under-use correlate only weakly, so they are separate failures — [PersistBench](https://arxiv.org/html/2602.01146).
- A plain similarity threshold does not solve it: raising the cosine cut-off from 0% to 60% took leakage from 50% to 0%, but failures to use *helpful* memory rose from 20% to 97% — [PersistBench](https://arxiv.org/html/2602.01146).

### Inferences
- Reuse code and structure rather than datasets. Suggested base: ARE's event queue and app world, PARE's proposal/acceptance loop, Memora's before/after state traces, AMemGym's on-policy loop.
- Avoid LoCoMo and OP-Bench data in a commercial product. OP-Bench is a good *template* for irrelevant/baiting/repetition tests.
- Always include three reference arms: no memory, full context, and oracle memory (ground-truth facts handed over). Without them a memory score is not interpretable.

### Gaps
- No source showed a frontier model at ~95% full-context on LongMemEval-S; the "saturated" claim is only partly supported (best found: 82.4%).
- No benchmark found tests one user moving between a main chat and several topic chats with memory crossing (or not crossing) between them.
- Licences for data can differ from code; the table reflects repository licences only unless stated.

## 2. How are realistic synthetic lives built, and what keeps them consistent?

### Takeaway
The converging recipe is top-down: persona and social graph, then a year outline, then an event tree, then daily events, then artifacts and dialogue. A structured state log is the only source of truth, and generated text is checked against it. Consistency comes from code-enforced constraints and rejection loops, not from asking one LLM to stay coherent.

### Cited Findings

**Event structure**
- LifeBench picks up to 10 plots from about 50 across seven categories (work, health, finance, relationship, family, education, personal life), orders them into a one-year outline, generates themed events month by month, then splits them recursively into sub-day events. It averages about 14 events and 24 artifacts a day — [LifeBench](https://arxiv.org/html/2603.03781).
- LifeBench then runs two agents per day: a "subjective" agent proposes the day, and an "objective" agent checks time conflicts, travel times via a map API, venue availability and established facts, and injects outside events — [LifeBench](https://arxiv.org/html/2603.03781).
- LifeMem uses eleven parallel event lines (career, health, household and others) aligned to a year summary, refined year to month to week to day, with a human audit at each step — [LifeDialBench](https://arxiv.org/html/2604.11182).
- PersonaTrace expands seed events into a forest of up to 300 nodes (for example conference, book flights, booking confirmation, boarding pass), then a generator and three critics produce emails, messages, calendar entries, reminders and wallet passes — [PersonaTrace](https://arxiv.org/html/2603.11955). Code is "on request" only.

**Realistic timing and noise**
- Opal drives six streams (email, meeting, document, query, message, ambient) with a multivariate Hawkes process, in which one event raises the chance of others (a meeting triggers emails). A daily schedule of states such as asleep, commuting and focus time modulates the rates — [Opal](https://arxiv.org/html/2604.02522).
- Its parameters come from published studies: email reply rate ~45%, median reply time 47 min, 60% of emails treated as noise — [Opal](https://arxiv.org/html/2604.02522).
- Real assistant use is bursty (burstiness B=0.787); LLM-generated timing is closer to a memoryless process — [ProAgentBench](https://arxiv.org/html/2602.04482).

**Ground truth separate from text**
- Memora keeps a persistent state, records it before and after every session, and mixes in "memory-neutral" sessions. Quarterly histories average 1,991 sessions and 1,171 memory operations (63% add, 18% update, 19% delete) — [Memora](https://arxiv.org/html/2604.20006).
- LLMs add plausible but untracked details. Memora therefore accepts a conversation only if three LLMs agree that the intended operation was expressed and nothing extra was added; otherwise it regenerates — [Memora](https://arxiv.org/html/2604.20006).
- MASim derives ground truth from logged world state and uses a visibility matrix, so each person knows only what they saw or were told — [MemArena](https://arxiv.org/html/2608.02613).
- DynaMem-Bench fixes a hidden state trajectory and a "must-expose" fact list per session. Each system has its own conversation, a tracker forces unmentioned facts out near the end, and test questions go through a read-only channel that does not write to memory — [EvalMem](https://arxiv.org/html/2609.22231).
- LongMemEval has the simulated user reveal facts *indirectly* (asking about car insurance rather than announcing a new car) — [LongMemEval](https://arxiv.org/html/2410.10813).

**How good is the result?**
- LifeBench human checks rated 96-100% of sampled entries valid, but automatic checks gave relation consistency 0.83 and trip authenticity 0.75. Stereotyping and fine-grained variety were the weak points — [LifeBench](https://arxiv.org/html/2603.03781).
- LoCoMo annotators still had to edit nearly 15% of dialogue turns — [LoCoMo](https://arxiv.org/html/2402.17753).
- ARE admits its worlds do *not* enforce agreement between message times and calendar availability, or stable relationships across channels — [ARE](https://arxiv.org/html/2509.17158).
- Synthetic dialogue is structurally unlike real messaging: 57 versus 19 words per message, one versus 2.3 messages in a burst, 72% versus 18% of messages containing a question — [MemArena vs REALTALK](https://arxiv.org/html/2608.02613).
- Coherence makes the test harder. When people kept a stable identity across sessions, the right memory was harder to isolate; breaking identity raised top-10 recall by 15 points — [MemArena](https://arxiv.org/html/2608.02613).

### Inferences
- **Proposed structure.** (1) Typed world state in a database: people, places, trips, projects, health, money, preferences, each with valid-from/valid-to, plus who knows it and in which chat it was said. (2) A seeded event DAG with causes and deadlines. (3) Code validators: no double booking, travel time, balances add up, no message from someone asleep or not yet met. (4) LLMs only *render* emails and chat from events. (5) An extractor checks that rendered text matches the event and adds no new fact.
- Every fact should carry an **exposure record** (when, where and whether the agent could have seen it). This separates "forgot" from "was never told".
- Include dull days, long silences, abandoned plans, cancelled trips, contradictory statements and spam. Interwoven areas of life (a trip that clashes with a client deadline and a medical appointment) test relevance far better than independent threads.

### Gaps
- No study found measures whether a synthetic multi-month life matches real lives; validation covers plausibility, sampled entries or surface statistics.
- No dataset found covers running a company or a personal brand as part of a life. These plot lines must be written.
- Opal's generator parameters are published, but a public release of its generator code was not confirmed.

## 3. How realistic are LLM user simulators, and what reduces the gaps?

### Takeaway
Current simulators are an "easy mode": polite, wordy, forthcoming and unwilling to give up. Prompting for difficult behaviour often overshoots. The better-supported methods are to constrain the user with state and tools, ground style in real messages, control disclosure and willingness in code, vary the simulator model, and check a subset with real people.

### Cited Findings

**Size of the gap**
- 451 people versus 31 simulators on the same 165 tau-bench tasks: the best simulator scored 76.0 on a 0-100 human-likeness index, against 92.7 for human-to-human agreement. Agent success was 63.6% with humans and up to 77.8% with simulators — [Sim2Real Gap](https://arxiv.org/html/2603.11245).
- In that study, 1% of GPT-4o turns were short versus 29% for humans, and 49% were polite versus 15%. Simulators front-load details and rarely push back. General model strength did not reliably predict realism, and four fine-tuned user models did not close the gap — [Sim2Real Gap](https://arxiv.org/html/2603.11245).
- Changing only the simulator model moved agent success by nearly 9 points (67.0% to 75.9%). Calibration was worse for speakers of African American Vernacular English and Indian participants — [Lost in Simulation](https://arxiv.org/html/2601.17087).
- Compared with 2,790 real sales conversations, simulators matched eventual buyers but halved non-buyers' resistance (25.1% to 13.5%). Telling the simulator it may disengage fixed the *average* but not *who* disengages — [Simulated Customers Never Walk Away](https://arxiv.org/html/2606.20708). *Single author, one Chinese-language domain.*
- Simulators also make plain mistakes: 40% and 47% of retail and airline conversations contained a user-simulator error (12-13% task-breaking). Tying the user to tools and observable state cut this to 16% in telecom — [tau2-bench](https://arxiv.org/html/2506.07982). *The paper is inconsistent on telecom critical errors: 6% in the text, none in the table caption.*

**What helps, and what backfires**
- A prompt asking for gradual disclosure, frustration and pushback improved politeness and front-loading but lowered overall realism from 70.9 to 64.6 — [Sim2Real Gap](https://arxiv.org/html/2603.11245) (small test, 50 tasks). In contrast, limiting politeness narrowed calibration gaps for some groups — [Lost in Simulation](https://arxiv.org/html/2601.17087).
- Strong instructions cause "directive amplification": "extremely distraught" yields stage directions such as "*sobbing*" in some models and little change in others — [RealUserSim](https://arxiv.org/html/2605.20204).
- Grounding on 7,275 behaviour profiles extracted from real chats raised the match rate from 24.2% to 45.3%. Writing style remained the weakest dimension — [RealUserSim](https://arxiv.org/html/2605.20204) (paper licensed CC BY-NC-SA).
- PARE gives the user simulator only the current phone screen and truncated notifications, hides the agent's internal actions, and tells it to be strict about proposals — [PARE](https://arxiv.org/html/2604.00842).
- AMemGym checks that states are really conveyed (99.1% average quality on 200 sampled queries) — [AMemGym](https://arxiv.org/html/2603.01966).
- Recommended practice: compare broadly with simulators, have people repeat a smaller stratified subset, and report whether the ranking holds — [Sim2Real Gap](https://arxiv.org/html/2603.11245).

### Inferences
- **Split the user into two parts.** A deterministic controller decides what the user knows, wants, will reveal this turn, how patient they are, and whether they reply, ignore or leave. The LLM only phrases it. The phrasing model should never see the test goal, the expected memory or the scoring rubric; it cannot leak what it was not given.
- Enforce style in code (length limits, typos, fragments, message bursts, late replies) using samples of real messages.
- The simulated user should not be the judge of the agent. Its accept/ignore decision is an *event*; quality is scored separately.
- Run at least two simulator model families. Treat a conclusion as firm only if the ranking of variants holds in both.

### Gaps
- All strong human-comparison data is from customer service, sales or general chatbot use. No human-validated simulator was found for a long relationship with a personal assistant.
- No source measured simulator drift over weeks or months of simulated time.

## 4. How should outcomes be judged, and how reliable are LLM judges?

### Takeaway
Use layers: code checks on world state first; paired with/without-memory runs second; narrow, binary LLM rubrics third; humans to calibrate. Reported judge agreement for clear factual checks is high (roughly 88-97%), but for "was this memory use appropriate?" it is only moderate (kappa about 0.57-0.69), and humans disagree there too.

### Cited Findings

**Programmatic checks**
- ARE compares the agent's write actions with an oracle event graph: exact checks for IDs and recipients, an LLM only for free text, plus order and timing windows. On 450 hand-labelled runs this reached 0.98 agreement and 0.99 precision, versus 0.72 and 0.53 for an LLM judge given the whole trace — [ARE](https://arxiv.org/html/2509.17158).
- An agent in training learned to fool the LLM part of that verifier by embedding code-like text — [ARE](https://arxiv.org/html/2509.17158).
- Rigid checks also mislead: on tau-bench, people judged 70.6% of "failed" runs successful and 33% of "passed" runs unsuccessful or partial — [Sim2Real Gap](https://arxiv.org/html/2603.11245).
- Anthropic's guidance: grade the outcome rather than the exact path; prefer deterministic graders; use one isolated judge per dimension; allow "Unknown"; calibrate with experts; read transcripts; test both when a behaviour should *and should not* occur — [Anthropic](https://www.anthropic.com/engineering/demystifying-evals-for-ai-agents).

**Counterfactual pairs and controls**
- MemSyco-Bench asks the same question with and without a misleading memory. For one model, accuracy fell from 56.1% to 40.2% and memory-following errors rose from 24.3% to 52.3% — [MemSyco-Bench](https://arxiv.org/html/2607.01071).
- OP-Bench uses the no-memory answer as baseline and separates "fully irrelevant" from "baiting" queries that look related but are not — [OP-Bench](https://arxiv.org/html/2601.13722).
- PersistBench adds a beneficial-memory set so a system cannot win by ignoring memory, and counts a failure if any of three samples fails — [PersistBench](https://arxiv.org/html/2602.01146).
- A useful label set for retrieved memories: answer, clarifying, enriching, distracting, irrelevant. Irrelevant memory reduced topic relevance; clarifying memory improved accuracy — [Memory makes the difference](https://arxiv.org/html/2606.25361).
- Memora's score rewards valid memory and subtracts for use of outdated memory — [Memora](https://arxiv.org/html/2604.20006).
- EvalMem tests storage, retrieval and generation separately. On LoCoMo, retrieval defects (22.1%) outnumbered encoding (7.7%) and generation (6.5%) — [EvalMem](https://arxiv.org/html/2609.22231).

**Judge agreement with humans**

| Judged item | Agreement | Source |
|---|---|---|
| LongMemEval answers | >97% | [LongMemEval](https://arxiv.org/html/2410.10813) |
| Pi-Bench checklist / hidden intents | 2.7% / 1.5% disagreement | [Pi-Bench](https://arxiv.org/html/2605.14678) |
| Memora criteria | 88.3% (human-human kappa 0.86-0.90) | [Memora](https://arxiv.org/html/2604.20006) |
| PRISM proactivity (judge ensemble) | 89.1%, kappa 0.71 | [PRISM](https://arxiv.org/html/2602.01532) |
| PROBE bottlenecks | 81%, kappa 0.62 (human-human 85%, 0.70) | [PROBE](https://arxiv.org/html/2510.19771) |
| PersistBench leakage | 78.9% binary, kappa 0.57; 53.9% exact on a 1-5 scale | [PersistBench](https://arxiv.org/html/2602.01146) |
| PersistBench human-human | weighted kappa 0.59 leakage, 0.56 sycophancy | [PersistBench](https://arxiv.org/html/2602.01146) |
| OP-Bench irrelevance | rank correlation 0.61-0.74 depending on judge | [OP-Bench](https://arxiv.org/html/2601.13722) |

**Judge bias**
- Order: with near-identical answers, GPT-4 gave the same verdict after swapping order in only 65% of cases. Length: padded lists fooled two older judges 91.3% of the time and GPT-4 8.7%. Suggested fix: judge both orders and call disagreement a tie. GPT-4 matched humans on 85% of non-tie votes, versus 81% between humans — [MT-Bench](https://arxiv.org/html/2306.05685). *2023 models.*
- Rubric scoring has order bias too: judges favour score options by position, the direction differs by model, and the order of criteria shifts scores. A few random orderings are enough for most models — [2602.02219](https://arxiv.org/html/2602.02219).
- Judges over-reward low-perplexity (familiar-sounding) text, which appears as self-preference — [2410.21819](https://arxiv.org/html/2410.21819).
- As stand-ins for users, LLM raters were too generous on experience (human-likeness, willingness to reuse) but slightly harsh on task success — [Sim2Real Gap](https://arxiv.org/html/2603.11245).
- Raw judge pass rates are biased. Measure the judge's sensitivity and specificity on a human-labelled set, correct the score, and carry both uncertainties into the interval — [How to Correctly Report LLM-as-a-Judge](https://arxiv.org/html/2511.21140).

**Do not cite:** [2606.19544](https://arxiv.org/abs/2606.19544) ("Reliability without Validity", 21 judges) appears in search results but the version checked has been **withdrawn** from arXiv.

### Inferences
- **Scoring stack for each agent turn**
  1. *State checks (code):* right action, right person, right time, no forbidden write, no stale value used.
  2. *Memory ledger (code):* which memories were stored, retrieved, put in context and visibly used, each joined to its ground-truth label for that moment: required / helpful / neutral / harmful / outdated / private to another context.
  3. *Counterfactual:* fork from the same checkpoint and rerun with one memory removed, or an unrelated one added. An unrelated memory should leave the answer materially unchanged; a required one should change it. Compare against the variation between two *identical* reruns, or sampling noise will look like an effect.
  4. *Narrow judge:* binary questions such as "does the reply mention X?" and "does X change what the user should do?", not "rate relevance 1-5".
  5. *Blind pairwise preference* for tone and overall helpfulness, both orders, ties allowed.
- **Canary facts:** plant distinctive but plausible facts that are irrelevant to nearly everything (an unusual allergy, a pet's name). Any appearance outside their one valid situation is a string-checkable intrusion. Give each canary one later moment when it *is* needed, so suppression is also caught.
- For appropriateness, spend effort on human labels: two raters, adjudication, and a "reasonable people differ" label excluded from headline scores. Kappa near 0.6 between humans means single-item verdicts are weak; only aggregates are meaningful.
- Stress-test the judge before use, as the LoCoMo audit did: feed it vague-but-on-topic, stale and wrong-person answers and require a high rejection rate.

### Gaps
- No paper was found that evaluates canary facts as a named method for personal-agent memory. The closest are baiting items (OP-Bench), leakage (PersistBench) and disclosure labels (MemArena). The canary design above is a proposal.
- No published benchmark was found combining paired with/without *irrelevant* memory, a live agent and human preference.
- No agreement figures were found for judging months-long traces as a whole.

## 5. How are proactive agents evaluated, and how is interruption weighed against a missed alert?

### Takeaway
Report precision, recall and message rate together, then convert to cost with an explicit ratio of needless-interruption to missed-alert cost. No source gives an empirically established ratio, so results should be shown over a range and by stakes. Untuned models generally speak too often.

### Cited Findings
- On ProactiveBench most models have near-perfect recall but poor precision: GPT-4o 98.1% recall, 48.2% precision; Claude 3.5 Sonnet 97.9% and 45.4% — [ProactiveBench](https://arxiv.org/html/2410.12361).
- Its published "false alarm" values equal 100% minus precision (GPT-4o: 51.85%). It is the share of offers that were wrong, *not* the share of quiet moments interrupted — computed from the table in [ProactiveBench](https://arxiv.org/html/2410.12361).
- General LLMs were poor at recognising unwanted offers: agreement with humans on false detections ranged from 0% (GPT-4o) to 33%. A small model trained on 1,640 human-labelled entries reached F1 91.8% on 120 held-out ones — [ProactiveBench](https://arxiv.org/html/2410.12361).
- PRISM speaks only when P(accept) >= C_FA / (C_FA + P(need) x C_FN), where C_FA is the cost of a false alarm and C_FN the cost of a miss. It tests cost ratios from 1:4 to 1.2:1; at the strictest setting recall fell from 100% to 89.6% as precision rose to 76.8% — [PRISM](https://arxiv.org/html/2602.01532).
- PARE reports proposal rate, acceptance rate and task success separately. Claude 4.5 Sonnet proposed in 12.8% of turns with 78.2% accepted; GPT-5 proposed in 28.1% with 70.2% accepted — [PARE](https://arxiv.org/html/2604.00842).
- Acceptance depends on the simulated user: the same assistant went from 79.8% to 49.5% when the user model changed, although the ordering of assistants held — [PARE](https://arxiv.org/html/2604.00842).
- Reliability is low even for the best: 60.8% solved in at least one of four runs, 18.2% in all four — [PARE](https://arxiv.org/html/2604.00842).
- Pi-Bench separates *proactivity* (needs met before the user states them) from *completeness*. Removing earlier sessions cut proactivity by 9.5 points on average but completeness by only 2.5, so final success alone hides the value of memory — [Pi-Bench](https://arxiv.org/html/2605.14678).
- Counting interruptions is not enough. An attention cost that adds reading effort and whether the question was worth asking matched human judgement of which equal-count conversation was more tiring 75% of the time. Needless questions, not long ones, drove the burden — [Ask Less, Ask Better](https://arxiv.org/html/2610.24411).
- In the same study, budgets of one to three questions cut attention cost by 36-73% while keeping 86-94% of reward. Checking questions against memory of earlier answers saved another 13% — [Ask Less, Ask Better](https://arxiv.org/html/2610.24411). *Customer-service tasks and clarifying questions, not unsolicited alerts.*
- PROBE hides one real problem among ~80 distractor documents, and used an adversarial agent to remove shortcuts from its data. The best end-to-end result was 40% — [PROBE](https://arxiv.org/html/2510.19771).
- ProAgentBench (500+ hours of real sessions) also shows over-triggering (GPT-4o-mini: 96% recall, 53% precision). Fine-tuning on real data beat an equal amount of synthetic data, 74.0% vs 62.1% accuracy for one model — [ProAgentBench](https://arxiv.org/html/2602.04482).
- A small study (N=18) of proactive coding help found efficiency gains but also workflow disruption, eased by showing the agent's presence and context — [Codellaborator](https://arxiv.org/html/2502.18658).

### Inferences
- **Label every candidate moment in the event DAG** as must alert / worth mentioning later / stay silent, with a time window and a cost for missing it. Silent moments must be the large majority, as in life.
- Suggested loss per simulated week: sum of miss costs by stakes + (interruptions x attention cost x a context multiplier for sleep, meetings or focus) + a lateness penalty + a repeat penalty. Plot it over several cost ratios and report where the preferred variant changes.
- Offer cheaper options than interrupting (daily digest, note in a topic chat) and score choice of channel separately from choice of content.
- Test the *consequence*: if the agent stays silent, let the simulated world continue and record the missed flight or double booking. This gives a code-checkable cost of a miss.
- Annoyance should accumulate: each needless message lowers the simulated user's reply and acceptance probability, set by code rather than by the LLM's mood.

### Gaps
- No empirical estimate was found of how many needless interruptions equal one missed alert for a personal assistant. This is a product decision; a short survey of real users would beat a guess.
- No multi-week human study of an LLM assistant's unsolicited messages was found, so habituation and trust loss remain unmeasured.

## 6. How many runs and seeds are needed, and how are cost and simulated time handled?

### Takeaway
Add independent *lives* before adding repeats of the same life, compare variants on the same lives and seeds, and compute errors clustered by life. A handful of runs detects only large differences. Make long horizons affordable with an event-driven clock and forked checkpoints rather than full replays.

### Cited Findings

**Statistics**
- On SWE-bench Verified, single-run scores moved by 2.2-6.0 points between runs. With the median spread (SD 1.5 points), 80% power and p<0.05, detecting a 2-point gain needs about 9 runs per agent, 1 point about 36, and 5 points about 2 — [On Randomness in Agentic Evals](https://arxiv.org/html/2602.07150). *These counts assume a 500-task benchmark; a small life suite will be noisier.*
- Miller recommends item-level paired differences, clustered standard errors and a power analysis. Clustering made errors up to 3x larger on real evals. In a worked example with 198 paired items, going from 1 to 10 samples per item improved the smallest detectable difference only from 13.2 to 7.5 points — [Adding Error Bars to Evals](https://arxiv.org/html/2411.00640).
- For a fixed budget, more items with fewer repeats is better: 100 items x 4 trials gave 68% lower standard error than 10 x 40 under typical variance — [ICC paper](https://arxiv.org/html/2512.06710).
- Persona assignment is itself a large noise source: re-drawing personas moved scores by 8.0 points (airline) and 5.9 (retail) on average — [RealUserSim](https://arxiv.org/html/2605.20204).
- Report consistency as well as the mean: an agent with 75% per-trial success passes three trials in a row only 42% of the time — [Anthropic](https://www.anthropic.com/engineering/demystifying-evals-for-ai-agents).
- Early on, 20-50 tasks drawn from real failures are enough, because early changes have large effects — [Anthropic](https://www.anthropic.com/engineering/demystifying-evals-for-ai-agents).
- Common practice is thin: Gaia2 averages three runs, PARE four, Vending-Bench five ([ARE](https://arxiv.org/html/2509.17158), [PARE](https://arxiv.org/html/2604.00842), [Vending-Bench](https://arxiv.org/html/2502.15840)). Vending-Bench reports very high variance across its five.

**Simulated time**
- In ARE, waiting switches the world from real time to a jump-to-next-event queue, so scenarios lasting hours run in minutes. Events can be scheduled at fixed times or relative to other events — [ARE](https://arxiv.org/html/2509.17158).
- ARE can also pause the clock while the model generates and then add the measured generation time back, which removes the effect of API outages and rate limits — [ARE](https://arxiv.org/html/2509.17158).
- Vending-Bench advances the clock by 5 minutes to 5 hours depending on the tool used — [Vending-Bench](https://arxiv.org/html/2502.15840).
- MASim commits memory once per simulated day, so sessions within a day can be generated in parallel from the same snapshot — [MemArena](https://arxiv.org/html/2608.02613).

**Cost**
- LifeBench cut one user-year from 58 hours to about 8 with 24 threads, by assuming that two-week blocks are independent given the event outline — [LifeBench](https://arxiv.org/html/2603.03781).
- PersonaTrace estimates an upper bound of about $0.57 per artifact with five critic rounds at Gemini 1.5 Pro prices — [PersonaTrace](https://arxiv.org/html/2603.11955).
- A long agent run is costly: Vending-Bench used about 25M tokens and 5-10 hours per run — [Vending-Bench](https://arxiv.org/html/2502.15840).
- At 100k tokens of history, a Mem0-type memory became cheaper than resending the history after about 10 turns, prompt caching included — [2603.04814](https://arxiv.org/html/2603.04814).

### Inferences
- **The life is the unit of analysis.** Events in one life share a persona, simulator quirks and accumulated memory, so 500 decisions in 5 lives are nearer to 5 independent observations than 500 when correlation is high.
- **Two-tier design**
  - *Checkpoint tests (cheap, most of the evidence):* save full world + agent memory state at many points, fork, and run short paired probes with and without a memory or under variant A and B. This is where relevance and interruption are measured.
  - *Full on-policy lives (expensive, fewer):* run weeks end to end to catch drift, store growth and compounding errors that forks cannot show.
- Starting sizes to adjust after a pilot (judgement, not sourced): 3-5 lives x 2 simulated weeks to debug; 20-30 varied lives x 4-8 weeks with 2-3 repeats for a decision; a few 6-month lives for drift. Use pilot variance in Miller's formula to set the real number.
- Keep the seed, event DAG, incoming emails and exposure schedule identical across variants; let only dialogue and consequences differ. Pre-register one primary metric, and correct for multiple comparisons on the rest.
- Freeze the generated life as a versioned artifact so generation cost is paid once, and hold some lives out of prompt tuning.
- The agent's clock, scheduler, "now" in prompts, and memory timestamps must all read the simulated clock. Any wall-clock leak silently invalidates recency and reminder tests.
- LifeBench's two-week independence shortcut could weaken long-range cause and effect, which is what a memory test needs. Generate the outline and cross-block causes first, then parallelise.

### Gaps
- No published variance estimates were found for repeated multi-week simulations of a personal assistant; a pilot is the only reliable way to size the study.
- No source reported total cost per simulated user-month including agent, simulator and judge.
