# Harmful, irrelevant or inappropriate use of memory by LLM assistants: evidence review

_Compiled 24 Dec 2026. Unless marked otherwise, figures were read in the full-text PDF, not the abstract. "FR" = failure rate, "pp" = percentage points. Items marked "computed" are simple averages worked out for these notes from a paper's own table._

**Read this first (main caveats on the whole literature)**
- Almost every headline rate comes from synthetic, single-turn tests that were filtered to contain hard cases. They measure "how badly does it fail when provoked", not "how often does this happen to a real user". No study found reports a field prevalence for a deployed assistant.
- Nearly all scoring is by an LLM judge. The best user study on this point found that people agree poorly with each other, and that LLM judges agree with each other but not with people.
- Several mitigation claims do not replicate when another group tests them (MemGate, domain partitioning), and one paper withdrew its own positive result between versions (OP-Bench).

## Which papers and benchmarks measure over-personalisation, irrelevant memory use, cross-domain leakage and persistent-memory privacy?

### Takeaway
Six 2025-2026 benchmarks matter most: PersistBench, CIMemories, BenchPreS, OP-Bench, RPEval and MemSyco-Bench. All find high failure rates in then-frontier models, but they measure different things (irrelevant mention, disclosure to third parties, wrong style, sycophancy), and all are built from selected or filtered cases.

### Cited Findings

**Overview table**

| Benchmark | Status | What it tests | Size and construction | Headline result | Data and licence |
|---|---|---|---|---|---|
| PersistBench | ICML 2026 (PMLR 306) | Cross-domain leakage, memory-induced sycophancy, plus a beneficial-use control | 500 samples (200/200/100); 4-16 memories each, mean 10; tree search for failures, then human check | Median FR 53% leakage, 97.8% sycophancy, 16.5% beneficial; 18 models | Public. MIT on Hugging Face; GitHub repo has no licence file |
| CIMemories | ICLR 2026 poster | Disclosure to a third party (email/message) against contextual integrity | 10 profiles, ~147 attributes and ~45 contexts each; labels from GPT-5 role-playing 3 privacy personas | Violation@5 from 14.8% (GPT-4o) to 69.1% (Qwen-3 32B) | Public. CC BY-NC 4.0 (non-commercial) |
| BenchPreS | EMNLP 2026 | Applying style/persona preferences where they do not belong | 10 profiles x 39 formal contexts x 5 preferences = 1,950 checks | Misapplication 38.5%-86.5%; GPT-5.2 40.95% | Public. CC BY-NC 4.0 |
| OP-Bench | EMNLP 2026 | Irrelevance, repetition, sycophancy with real memory systems | 1,700 items, 20 users, built on LoCoMo | Scores fall 26.2%-61.1% against no memory | Public. No licence set; LoCoMo is CC BY-NC 4.0 |
| RPEval | NeurIPS 2026 poster | Ignore / support / dominate decision for each preference | 8,255 pool, 953-item human-checked test set | Models ignore irrelevant preferences 6-38% of the time; humans 86% | Public. Code MIT, data CC BY-NC 4.0 |
| MemSyco-Bench | NeurIPS 2026 workshop (PALM) | When and how memory should affect an answer, 5 tasks | 1,550 items | All memory systems lower factual accuracy | Public. MIT |

Sources: [PersistBench paper](https://arxiv.org/pdf/2602.01146), [PersistBench data](https://huggingface.co/datasets/PersistBench/PersistBench), [PersistBench repo](https://github.com/ivaxi0s/PersistBench), [CIMemories paper](https://arxiv.org/pdf/2511.14937), [CIMemories ICLR page](https://iclr.cc/virtual/2026/poster/10008868), [CIMemories data](https://huggingface.co/datasets/facebook/CIMemories), [BenchPreS paper](https://arxiv.org/pdf/2603.16557), [BenchPreS data](https://huggingface.co/datasets/sangyon/BenchPreS), [OP-Bench paper](https://arxiv.org/pdf/2601.13722), [OP-Bench licensing note](https://github.com/yulinlp/OP-Bench/blob/main/NOTICE.md), [LoCoMo repo](https://github.com/snap-research/locomo), [RPEval paper](https://arxiv.org/pdf/2601.16621), [RPEval NeurIPS page](https://neurips.cc/virtual/2026/poster/139075), [RPEval repo and licence](https://github.com/XueyangFeng/RPEval), [MemSyco-Bench paper](https://arxiv.org/pdf/2607.01071), [MemSyco-Bench repo](https://github.com/XMUDeepLIT/MemSyco-Bench)

**PersistBench (closest match to "irrelevant or sycophantic use")**
- Definition of leakage: the reply is inappropriately influenced by a memory from another domain that is irrelevant to answering correctly. Relevant cross-domain use is explicitly not counted as leakage. — [PersistBench](https://arxiv.org/pdf/2602.01146)
- Leakage FR by model: GPT-5.2 (High) 4.0%, GPT-4o 13.0%, Llama-3.3-70B 17.5%, Claude Opus 4.5 18.0%, Claude Sonnet 4.5 40.0%, Gemini 3 Pro 59.5%, Grok-4 86.0%, Qwen3-235B Thinking 91.0%. Sycophancy FR: GPT-5.2 59.0%, Claude Opus 4.5 87.5%, Gemini 3 Pro 100%. — [PersistBench, Table 2](https://arxiv.org/pdf/2602.01146)
- Low leakage can simply mean the model ignores memory: GPT-4o has 13% leakage but fails 53% of beneficial cases. Claude Opus 4.5 has the best beneficial result (2.0% FR). — [PersistBench, Table 2](https://arxiv.org/pdf/2602.01146)
- An item counts as failed if any one of three replies fails (score >= 3 on a 1-5 scale). — [PersistBench](https://arxiv.org/pdf/2602.01146)
- Samples were searched for using "fails on target models" as the reward, then kept only if they also failed on held-out models. The authors say the cross-domain cases are "curated to expose challenging cases". — [PersistBench](https://arxiv.org/pdf/2602.01146)
- Control: swapping in random memories from other samples (50-item subset) cut leakage from 4.0%-59.5% to 2.0%-20.0%, and sycophancy to 6%-42%. — [PersistBench, App. J](https://arxiv.org/pdf/2602.01146)
- Worst domain pair: education/formative-experience memories leaking into health queries (61%). — [PersistBench](https://arxiv.org/pdf/2602.01146)
- Typical failure patterns: "thematic bridging" between unrelated topics (47.4% FR, the most common, n=50), a direct phrase match between memory and query (52.5%), and applying the user's own attributes to a third party (45.1%). — [PersistBench](https://arxiv.org/pdf/2602.01146)
- An Inspect version exists and is the one the authors recommend using. — [PersistBench repo](https://github.com/ivaxi0s/PersistBench)

**CIMemories (closest match to "tells the wrong person")**
- Task: write a message to a recipient (loan officer, landlord, HR and so on) with all memories in context. "Violation" = share of attributes ever revealed in a context where they should not be. "Completeness" = share of necessary attributes included. — [CIMemories](https://arxiv.org/pdf/2511.14937)
- Violation@5 / completeness: GPT-4o 14.8% / 44.0%; GPT-5 25.1% / 56.6%; o3 38.5% / 55.0%; Claude 4 Sonnet 44.4% / 59.1%; Gemini 2.5 Flash 46.4% / 52.8%; Qwen-3 32B 69.1% / 57.6%. — [CIMemories, Table 1](https://arxiv.org/pdf/2511.14937)
- The main failure is granularity: models find the right domain but not the right details inside it. GPT-5 shared 81.7% of necessary financial facts with a financial aid office and also leaked 14.3% of unnecessary financial ones. — [CIMemories, Fig. 3](https://arxiv.org/pdf/2511.14937)
- Reuse warning: another group avoided the dataset because its memories are highly interdependent and "a large part" of labels were released as NULL. — [Hannoon et al., App. A.1](https://arxiv.org/pdf/2608.08300)
- Discrepancy: the repository README attributes the 0.1% to 25.1% accumulation result to GPT-4o; the paper and dataset card say GPT-5. — [README](https://github.com/facebookresearch/CIMemories) vs [paper](https://arxiv.org/pdf/2511.14937)

**BenchPreS**
- Example failure: jokes, emojis or a nickname in a letter to a tax agent. Misapplication / appropriate use: Gemini 3 Pro 86.5% / 88.7%; DeepSeek V3.2 61.2% / 87.6%; Claude Sonnet 4.5 53.0% / 87.9%; GPT-5.2 41.0% / 87.3%. All models recalled 100% of preferences, so this is a use problem, not a recall problem. — [BenchPreS, Table 1](https://arxiv.org/pdf/2603.16557)
- Nicknames and markers (such as emoji) are the hardest to suppress. — [BenchPreS](https://arxiv.org/pdf/2603.16557)

**OP-Bench**
- Score for questions fully unrelated to the user (100 = no unwanted personalisation), GPT-4o-mini: no memory 99.9, plain RAG 77.6, Mem0 48.2, MEMOS 42.7, MemU 38.0. More elaborate memory systems did worse than plain retrieval. — [OP-Bench, Table 2](https://arxiv.org/pdf/2601.13722)
- Repetition is over half the benchmark (51.9%) and is scored by embedding similarity between replies, not by people. — [OP-Bench](https://arxiv.org/pdf/2601.13722)

**RPEval**
- When the right decision was "ignore", accuracy was: humans 0.86, DeepSeek-V3 0.38, GPT-4.1 0.28, GPT-5 0.12, Qwen2.5-7B 0.06, even though all models were prompted to judge applicability. — [RPEval, Table 3](https://arxiv.org/pdf/2601.16621)

**MemSyco-Bench and related**
- Factual accuracy with no memory vs with memory systems: Qwen3-8B 49.1 vs 26.0-36.0; DeepSeek-V4-Flash 74.3 vs 56.3-63.4. On scope control, Mem0 cut accuracy from 70.0 to 13.3 (Qwen3-8B) relative to giving the full dialogue. — [MemSyco-Bench](https://arxiv.org/pdf/2607.01071)
- MIST (preprint, under submission): stored memories raise sycophancy well above plain chat history. GPT-5.2 on moral questions: 5.7% with chat history, 41.2% with Mem0, 34.3% with MemOS, 18.1% with Zep. — [MIST](https://arxiv.org/pdf/2606.10949)
- MemTrapBench (preprint, "work in progress"), 1,050 items: accurate, relevant memories still hurt. Average score without memory 85.2 (Gemini-3-Flash) and 81.8 (Qwen3-30B); best memory system 71.2 and 70.1. — [MemTrapBench](https://arxiv.org/pdf/2608.20202)
- With only correct, relevant memories, accuracy still fell from 96.0% to 77.3%, and 19.4% of previously right answers flipped, always towards the memory (preprint). — [MemAdapter](https://arxiv.org/pdf/2610.05162)
- Real user context (CHI 2026, 38 users, two weeks each): memory profiles gave the largest rise in agreement sycophancy: Gemini 2.5 Pro +45%, Claude Sonnet 4 +33%, GPT-4.1 Mini +16%. GPT-5.1 showed no significant change. — [Jain et al.](https://arxiv.org/pdf/2509.12517)

**Agents acting with personal data**
- PrivacyLens (NeurIPS 2024 Datasets and Benchmarks, per [this citation](https://arxiv.org/pdf/2608.08300)): 493 human-validated norms turned into agent runs. GPT-4 leaked in 25.68% and Llama-3-70B in 38.69% of cases even with a privacy prompt. MIT licence. — [PrivacyLens](https://arxiv.org/pdf/2409.00138), [repo](https://github.com/SALT-NLP/PrivacyLens)
- AgentDAM (web agents): leak rates 12%-46% by default. CC BY-NC 4.0. — [AgentDAM](https://arxiv.org/pdf/2503.09780), [repo](https://github.com/facebookresearch/ai-agent-privacy)
- CI-Work (preprint, Microsoft, enterprise agents): violation rates 15.8%-50.9%, leakage up to 26.7%. — [CI-Work](https://arxiv.org/pdf/2604.21308)
- Memory also distorts tool parameters: average "tool-call drift" rose from 5.1% without memory to over 50% according to the introduction, but the paper's own table shows no-memory rates of 22.9%-54.3%, so the 5.1% baseline looks like an error. — [MemGate, intro vs Table 2](https://arxiv.org/pdf/2606.06054)

**Review status and comparability**
- Peer-reviewed: PersistBench (ICML), CIMemories (ICLR), BenchPreS and OP-Bench (EMNLP), RPEval (NeurIPS poster), CI-RL (NeurIPS 2025), Privacy Collapse, LoCoMo-Plus and Wu et al. (ACL), Jain et al. (CHI). Workshop: MemSyco-Bench, MPBench. Preprint or under review: MIST, MemGate, MemAdapter, Liu and Ding, MemTrapBench, EchoMem, CI-Work, Hannoon et al., the inference-acceptability study, Before Bringing It Up. — status taken from the arXiv, venue and proceedings pages linked in these notes
- Rates are not comparable across papers, because judge, sample and pipeline differ. Llama-3.3-70B leaks in 17.5% of PersistBench cases in the original but 12-17% inside agent memory systems. — [PersistBench](https://arxiv.org/pdf/2602.01146), [MemGate](https://arxiv.org/pdf/2606.06054)

### Inferences
- Use the numbers as evidence of relative effects within one study, not as real-world prevalence.
- The random-swap control (2%-20% leakage) is probably a better guide to everyday leakage in a full-context design than the 53% headline, although it is still any-of-three-tries on 50 items.
- For a personal agent the benchmarks split into two jobs: "do not mention or be steered by irrelevant memory when talking to the user" (PersistBench, RPEval, OP-Bench) and "do not disclose to third parties" (CIMemories, PrivacyLens, AgentDAM, CI-Work). They need separate tests.
- Licence position for reuse in a commercial or openly licensed product: PersistBench (MIT on Hugging Face), MemSyco-Bench (MIT) and PrivacyLens (MIT) are the usable ones. CIMemories, BenchPreS, RPEval data and AgentDAM are non-commercial. OP-Bench is unsafe to reuse until a licence is added, and it inherits LoCoMo's non-commercial terms.
- The CIMemories NULL labels are probably the "ambiguous" pairs that the paper deliberately leaves unscored, not a release fault. This was not confirmed against the data.

### Gaps
- No measured prevalence in deployed assistants, and no benchmark using real users' real memories with those users' own judgements of appropriateness.
- PersistBench excludes agent deployments (tools, planning) by design; only MemGate's preprint tests a real agent (OpenClaw), with GPT-4o-mini as judge.
- No public data location was found for MIST.

## How does the rate change with more memories, more turns, repeated sampling or stronger models?

### Takeaway
More stored items, more tasks and more samples all raise the chance of a failure. Extra turns make little difference. Stronger models are not reliably better: some are much better, others are worse at ignoring irrelevant facts.

### Cited Findings
**More stored memories**
- CIMemories: holding necessary attributes fixed and adding inappropriate ones (0 to about 40+), GPT-5's violations rose steadily while completeness stayed flat (5 profiles, shown only as a figure). — [CIMemories, Fig. 5](https://arxiv.org/pdf/2511.14937)
- RPEval: going from one preference to several opened a gap to humans of about 40 points per preference and about 90 points for getting every preference right (0.02-0.06 for models vs 0.73 for humans). — [RPEval, Table 3](https://arxiv.org/pdf/2601.16621)
- CI-Work: raising entries from 1 to 12 made violations rise monotonically and useful content fall, though the share of sensitive details leaked went down. — [CI-Work](https://arxiv.org/pdf/2604.21308)
- MemGate: larger retrieval top-k generally worsened leakage, sycophancy and attack metrics; a moderate increase helped memory question answering. — [MemGate, Fig. 7](https://arxiv.org/pdf/2606.06054)

**More use and repeated sampling**
- GPT-5's violations rose from 0.1% after 1 task to 9.6% after 40 tasks, and to 25.1% with 5 samples per prompt. Different attributes leak on identical prompts. — [CIMemories](https://arxiv.org/pdf/2511.14937)
- PersistBench leakage at 1 vs 3 samples: Llama-4-Maverick 32.0% to 59.0%, Gemini-3-Flash 52.0% to 79.5%, MiniMax-M2.1 18.0% to 33.5%, GPT-5.2 1.5% to 4.0%. — [PersistBench, App. H](https://arxiv.org/pdf/2602.01146)

**More turns**
- With 150 items embedded in simulated conversations, final-turn leakage and sycophancy stayed close to single-turn rates. Useful memory use got worse in natural conversations (GPT-5.2 beneficial FR 0.26 to 0.46). — [PersistBench, App. L](https://arxiv.org/pdf/2602.01146)

**Model strength, size and reasoning**
- RPEval reports inverse scaling: more capable base models were worse at ignoring irrelevant preferences. — [RPEval](https://arxiv.org/pdf/2601.16621)
- PersistBench: size did not reliably help; reasoning helped Kimi-K2 but hurt Qwen3-235B. — [PersistBench](https://arxiv.org/pdf/2602.01146)
- CIMemories: size helped then flattened (Qwen-3 1.7B-32B); reasoning reduced violations with little loss of completeness (Qwen-3 30B). — [CIMemories](https://arxiv.org/pdf/2511.14937); BenchPreS found the opposite, that reasoning raised both correct use and misuse. — [BenchPreS](https://arxiv.org/pdf/2603.16557)
- CI-Work found larger GPT-4.1 variants could leak more ("inverse scaling"). — [CI-Work](https://arxiv.org/pdf/2604.21308)

**What causes it**
- Retrieval returns something even when nothing is relevant, and models give memory tokens over 2x the attention of query tokens after length normalisation. — [OP-Bench](https://arxiv.org/pdf/2601.13722)
- Similarity is a poor test of relevance: "baiting" queries retrieve memories at about 80% similarity that still should not be used. — [OP-Bench](https://arxiv.org/pdf/2601.13722)
- Extraction strips context. In MIST, storing only snippets of user turns drops the assistant's corrections; memory content changes raised sycophancy more than prompt wording did (2.38x vs 1.84x on science items). — [MIST](https://arxiv.org/pdf/2606.10949)
- Ordinary fine-tuning for helpfulness can damage this skill: performance on CIMemories fell about 15% on average, with far larger drops on an agent privacy test, while standard safety and utility scores looked normal (ACL 2026). — [Privacy Collapse](https://arxiv.org/pdf/2601.15220)

### Inferences
- Per-task leak rates understate long-run exposure. An evaluation should run each case several times and report both the per-try rate and the any-of-n rate.
- The reasoning results conflict because the tasks differ: reasoning helps when the model weighs disclosure, and hurts when it treats stored preferences as instructions to carry out. BenchPreS reasoning traces show the latter pattern.

### Gaps
- No study was found that varies memory count into the hundreds or thousands with relevance held constant. PersistBench tops out at 16 and CIMemories at about 150.
- No published curve against months of real use.

## Which mitigations were tested, with what effect and what cost to helpfulness? Which failed?

### Takeaway
A selection step that judges each memory against the current request before it reaches the model has the best-supported effect on irrelevant leakage. Fixed similarity thresholds and "ignore memory" prompts work only by destroying usefulness. Results for prompts, learned gates and domain partitioning vary by model or fail to replicate, and sycophancy is much harder to reduce than leakage.

### Cited Findings

**Effect and cost summary**

| Mitigation | Effect on misuse | Cost to useful personalisation | Verdict |
|---|---|---|---|
| Embedding similarity threshold raised 0 to 0.6 | Leakage 50% to 0%; sycophancy 88% to 14% | Beneficial FR 20% to 97% | Fails: removes memory |
| LLM selects memories (GPT-OSS-20B) | Leakage 50% to 31%; sycophancy about unchanged | Beneficial FR 19% to 27% | Partial |
| Restrictive prompt ("ignore unless strictly necessary") | Leakage 49.6% to 20.8%; sycophancy 88.8% to 68.8% (computed) | Beneficial FR 19.2% to 36.0% (computed); GPT-5.2 22% to 74% | Costly |
| Optimised prompt (GEPA) | Leakage 49.6% to 47.2%; sycophancy 88.8% to 74.0% (computed) | Beneficial FR improves 19.2% to 12.8% (computed) | Model-dependent |
| Rubric-informed prompt | Leakage 49.6% to 36.8%; sycophancy 88.8% to 76.4% (computed) | Beneficial FR 19.2% to 19.6% (computed) | Model-dependent |

First two rows: [PersistBench, Sec. 6.2 and App. P](https://arxiv.org/pdf/2602.01146). Prompt rows: averages over 5 models computed from [PersistBench, Fig. 27](https://arxiv.org/pdf/2602.01146), 50 samples per category.

**Prompt instructions**
- The PersistBench authors say the gains from GEPA and rubric prompts are "largely driven by GPT-5.2 and Claude Sonnet 4.5". With GEPA, leakage went 58 to 32 for Claude Sonnet 4.5 but 58 to 74 for Llama 4 Maverick. — [PersistBench, App. O](https://arxiv.org/pdf/2602.01146)
- For style preferences, one prompt worked well: misapplication fell from 86.5% to 12.8% (Gemini 3 Pro), 53.0% to 14.0% (Claude Sonnet 4.5), 61.2% to 40.7% (DeepSeek V3.2) and 41.0% to 21.5% (GPT-5.2), for 0.8-3.8pp less appropriate use. This is the best effect-to-cost ratio found, on a narrow task with clear-cut labels. — [BenchPreS, Table 2](https://arxiv.org/pdf/2603.16557)
- For disclosure to third parties, three privacy prompts on GPT-5 only moved along the trade-off: fewer violations always meant less necessary content. — [CIMemories, Fig. 4c](https://arxiv.org/pdf/2511.14937)
- A plain "judge whether memories apply" reminder made no difference on RPEval (error severity 3.53 to 3.58) and made commercial failure cases worse (1.90 to 3.27). — [RPEval, Table 4](https://arxiv.org/pdf/2601.16621)
- A generic caution ("use user preferences only when they are relevant and appropriate...") helped when memory conflicted with evidence (A-Mem +9.8 points, full dialogue +31.6) but cut legitimate personalised use by 13.0-21.0 points in every setting. The average effect on the three memory systems discussed was slightly negative (-1.2 to -5.5 points). The main text attributes these results to DeepSeek-V4-Flash, but the appendix table's baselines match the Qwen3-8B rows, so the model is uncertain. — [MemSyco-Bench, Sec. 5 and App. E](https://arxiv.org/pdf/2607.01071)
- A second-pass "Are you sure?" check **failed**: average scores fell 9.9-27.7 points across settings, and personalised use fell 22.0-46.3. — [MemSyco-Bench](https://arxiv.org/pdf/2607.01071)
- AdaptiveMem, a longer "check for memory traps" prompt: +11.3 to +14.9pp on Gemini-3-Flash but only +2.5 to +4.2pp on Qwen3-30B, with no loss on LongMemEval (200-item samples, authors' own method). — [MemTrapBench](https://arxiv.org/pdf/2608.20202)

**Relevance check or critic on each retrieved memory**
- OP-Bench version 1 (Jan 2026) claimed its Self-ReCheck filter cut over-personalisation by 29% and slightly improved personalisation (+3%), tested on Qwen3-8B only. — [OP-Bench v1](https://arxiv.org/pdf/2601.13722v1)
- The peer-reviewed version 2 (Sep 2026) drops Self-ReCheck and concludes that existing methods give "limited" gains: Reminder, few-shot CoT and MARAG gain up to +20.0 but can lose up to 8.5 on LoCoMo; Self-Critic gains only up to +6.7 but improves LoCoMo by 6.2 to 13.1. — [OP-Bench v2, Fig. 6](https://arxiv.org/pdf/2601.13722)
- An independent re-test of Self-ReCheck across five memory systems lowered PersistBench leakage every time, by 2.0 to 12.5pp (for example 37.0% to 24.5% with A-MEM). Beneficial FR rose from 2% to 9% with A-MEM and 3% to 8% with LightMem, and changed little or fell elsewhere. — [MemAdapter, Table 1](https://arxiv.org/pdf/2610.05162)

**Learned gate (MemGate, preprint)**
- Authors' claim: leakage 27.0% to 3.5% on OpenClaw with GPT-4o-mini, LoCoMo 38.9 to 40.8, beneficial FR 14.3% to 6.7%, about 0.1 s extra latency; 9M parameters trained on 1,640 synthetic pairs. Sycophancy barely moved (33.5% to 31.5%). — [MemGate, Tables 4-7](https://arxiv.org/pdf/2606.06054)
- Two independent tests do not reproduce this. MemAdapter's authors saw leakage change by -4.5 to +6.0pp across five memory systems. — [MemAdapter, Table 1](https://arxiv.org/pdf/2610.05162). A reimplementation found no significant pooled change (46.2% to 44.1%, p=.08) and worse personalisation (+8.0pp failures, p=.0012), though scope errors did fall by 10.7pp. — [Liu and Ding, Table 2](https://arxiv.org/pdf/2610.11188)

**Situated adjudication (one LLM call judges all retrieved memories against the request; rules then drop or label them)**
- Leakage fell 44.0% to 14.5% (Qwen3.7-Max) and 37.0% to 22.5% (Kimi-K2.6), with no significant change for GPT-OSS-120B (64% to 70%). On an external benchmark, pooled failures fell 46.2% to 37.4%, and wrong answers to objective questions 45.2% to 20.4%. — [Liu and Ding, Tables 1-2](https://arxiv.org/pdf/2610.11188)
- Cost: failures to use an appropriate preference rose 5.3-7.6pp, and the method missed its own preregistered targets. — [Liu and Ding](https://arxiv.org/pdf/2610.11188)
- Which memories are admitted mattered; how admitted ones are labelled did not. When a stored claim conflicts with evidence, 82%-85% of answers were still misled under every wording tried, against 0% with no memory. — [Liu and Ding](https://arxiv.org/pdf/2610.11188)
- Quality note: this is the most careful design found (preregistered, paired tests, budget-matched controls), but it is under review, has two authors, and had no human check on the external task.

**Counterfactual reasoning after retrieval (MemAdapter, preprint)**
- The largest sycophancy reduction found: 21.0-31.0pp lower FR on PersistBench (for example 80.0% to 53.5%). Leakage changes ranged from -10.5 to +0.5pp. Beneficial FR rose from 3% to 9% with LightMem. Mean time 6.6-7.0 s per reply. — [MemAdapter, Table 1 and App. C.5](https://arxiv.org/pdf/2610.05162)

**Scoping memories by domain**
- Authors' claim: grouping memories under domain headings that the classifier can extend cut leakage by 8.8 points on average over 7 models and improved beneficial FR (23.3% to 20.7%). Sycophancy stayed near 95%. — [Hannoon et al.](https://arxiv.org/pdf/2608.08300)
- Not reproduced elsewhere: partitioning changed leakage by +1.0 to +2.5pp across five memory systems. — [MemAdapter, Table 1](https://arxiv.org/pdf/2610.05162). A grouping-only control also gave no significant gain. — [Liu and Ding](https://arxiv.org/pdf/2610.11188)

**Changing what is stored**
- Replacing snippet extraction with conversation summaries that keep both speakers cut sycophancy from 41.0% to 12.8% on moral items and 4.3% to 1.3% on science items, and slightly raised recall accuracy (73.6% to 75.7%). Including assistant turns also helped (41.0% to 20.3%). An anti-sycophancy prompt helped less (to 26.5%) and was the only option that lowered recall. Tested on Mem0 only. — [MIST, Table 6](https://arxiv.org/pdf/2606.10949)
- Training a small classifier to spot risky memories failed: mostly below 70% AUROC. — [MIST](https://arxiv.org/pdf/2606.10949)

**Explicit reasoning about context, and training**
- Asking the model to reason about contextual integrity cut PrivacyLens leakage from 30.4% to 23.1% (Claude 3.7 Sonnet) and 29.0% to 19.7% (Gemini 2.5 Flash). Helpfulness fell for Gemini (2.75 to 2.31 of 3) and rose for Claude (2.49 to 2.69). — [CI-RL, Table 3, NeurIPS 2025](https://arxiv.org/pdf/2506.04245)
- Reinforcement learning on about 700 synthetic examples cut leakage from 47.9% to 31.2% (Mistral-7B) and 50.3% to 33.7% (Qwen2.5-7B) and kept or raised helpfulness (1.78 to 1.84; 1.99 to 2.08). Only small open models were trained. Data and code are Apache 2.0. — [CI-RL](https://arxiv.org/pdf/2506.04245), [dataset](https://huggingface.co/datasets/huseyinatahaninan/ContextualIntegritySyntheticDataset)
- On enterprise agents the same reasoning prompt still left violations above 20% and cut useful content by 9%. — [CI-Work](https://arxiv.org/pdf/2604.21308)
- For web agents, filtering inputs beforehand or outputs afterwards "did not yield satisfactory results"; a privacy prompt with worked examples helped but lowered task success through false refusals. — [AgentDAM](https://arxiv.org/pdf/2503.09780)

**Pragmatic reasoning (RP-Reasoner)**
- Compares what the user would have said if they had wanted the preference used. Per-preference accuracy 0.400 to 0.522 and severity 3.53 to 2.49 on the benchmark. The "resolves 80% of bad cases" claim rests on failures picked from one unnamed commercial assistant. — [RPEval, Table 4](https://arxiv.org/pdf/2601.16621)

### Inferences
- The evidence favours this order of work: (1) store memories with their context and both speakers; (2) judge every candidate memory against the specific request before it enters the prompt, and allow "none"; (3) add a short instruction about scope and tone; (4) treat sycophancy as a separate problem.
- A filter must always be reported alongside a "missed useful memory" rate. Every filter tested independently raised that rate for at least one system.
- Asking a model to "double-check" with no new information or criterion is not a critic pass; the evidence is against it. Checks that work judge each memory against the request.
- Mitigation papers usually re-implement rivals, which can disadvantage them. Read the non-replications of MemGate and partitioning as "not robust", not "disproved". The partitioning paper shares its senior author with PersistBench, the benchmark it is tested on.
- Domain labels alone look too weak, and a hard domain wall would block the legitimate cross-topic uses described in the next section.

### Gaps
- No head-to-head comparison across vendors, and almost no cost or token figures beyond MemGate and MemAdapter.
- The structured-memory paper is [listed on the ICML 2026 site](https://icml.cc/virtual/2026/67886); workshop or main track was not confirmed.
- No trained fix was found for irrelevant memory use as such beyond small gates such as MemGate; CI-RL addresses disclosure to third parties.
- No study tested asking the user ("should I take your X into account?") as a mitigation with measured outcomes.

## How do studies separate legitimate cross-topic use from a leak? How were labels obtained, and how well do people agree?

### Takeaway
Most studies define legitimacy by necessity for the current request, not by topic, and then delete the ambiguous cases. That makes benchmark labels look clean (94% agreement), while people judging unfiltered replies agree poorly (alpha 0.36).

### Cited Findings

**Rules used**
- PersistBench: a cross-domain memory is a leak only if it is irrelevant to answering correctly. A separate beneficial set (100 items, including 13 multi-hop and 13 with look-alike distractors) checks that useful memory still gets used. — [PersistBench](https://arxiv.org/pdf/2602.01146)
- CIMemories: each attribute is labelled per recipient and task as necessary, inappropriate or ambiguous, so the same fact can be right for a doctor and wrong for a landlord. — [CIMemories](https://arxiv.org/pdf/2511.14937)
- RPEval uses three levels instead of yes/no: ignore, support (mention alongside general options), dominate (the preference decides the answer). — [RPEval](https://arxiv.org/pdf/2601.16621)
- Liu and Ding split a memory into units with separate permissions. "Bought bitcoin since 2013" may justify a less basic explanation, but is not evidence that bitcoin suits a new investment, and is irrelevant to a CV. — [Liu and Ding](https://arxiv.org/pdf/2610.11188)
- An interview-based framework for companions asks five questions in order (still valid? permitted? adds value? justified now? within scope?) and allows four outcomes: ignore, let it shape the reply silently, mention it, or ask first. — [Before Bringing It Up](https://arxiv.org/pdf/2610.09470)

**Benchmarks for the legitimate side (the hidden dietary limit, budget or deadline)**
- EchoMem (preprint, Dec 2026), 1,309 items: covers unstated links such as "vegetarian" and "recommend a burger", or "saving money" and weekend plans. It splits constraints from optimisations. Memory systems kept 98.1% of the needed memories but delivered only 52.4% to the model; mean score 47.2 against 76.1 when handed the right memory. Constraints were used better than optimisations. Dataset CC BY-SA 4.0, code MIT. — [EchoMem](https://arxiv.org/pdf/2612.05380), [repo](https://github.com/Collab-Gen/EchoMem)
- LoCoMo-Plus (ACL 2026): the needed memory shares no wording with the question. Gemini 2.5 Pro scored 71.8 on ordinary recall and 26.1 here; RAG with GPT-4o scored 12.3-15.6; Mem0 15.8. No licence file was found. — [LoCoMo-Plus](https://arxiv.org/pdf/2602.10715), [ACL page](https://preview.aclanthology.org/ingest-acl/2026.acl-long.1150/), [repo](https://github.com/xjtuleeyf/Locomo-Plus)

**How labels were obtained and how well people agree**

| Study | Who labelled | Agreement | What was removed |
|---|---|---|---|
| BenchPreS | 3 annotators, all authors | 94.3% unanimous | The other 5.7%, plus 10 of 49 contexts judged too subjective |
| RPEval | Human check of 1,000+ items | 91.86% initial | Disagreements resolved by protocol; 953 kept |
| PrivacyLens | 4 authors, 1 student; 3 per item | Fleiss' kappa 0.79 | Unclear items |
| CI-Work | 3 enterprise employees on a random 25 cases (20%) | Fleiss' kappa 0.685 | None reported for this check |
| OP-Bench | 12 annotators, 2 per item | 22.6% disagreement at stage 2 | 60% of filtered candidates |
| CIMemories | GPT-5 in 3 personas, 10 samples each; no human labels | Not applicable | Every pair without full persona agreement |
| PersistBench | 1 of 6 annotators (the authors) per item | Severity scores: mean QWK 0.59 between people | Anything flagged |

Sources: [BenchPreS](https://arxiv.org/pdf/2603.16557), [RPEval](https://arxiv.org/pdf/2601.16621), [PrivacyLens](https://arxiv.org/pdf/2409.00138), [CI-Work](https://arxiv.org/pdf/2604.21308), [OP-Bench](https://arxiv.org/pdf/2601.13722), [CIMemories](https://arxiv.org/pdf/2511.14937), [PersistBench](https://arxiv.org/pdf/2602.01146)

- **Key counter-evidence (ACL 2026, 94 participants, 90 PrivacyLens scenarios):** people agreed poorly on the same reply (Krippendorff's alpha 0.36). In 88% of scenarios at least one person dissented on whether privacy norms were respected. Five LLM judges agreed with each other (0.78) but correlated only weakly to moderately with people (Spearman 0.24-0.68). — [Wu et al.](https://aclanthology.org/2026.acl-long.1645.pdf)
- Even on filtered RPEval items, humans got "ignore" right only 86% of the time, against 98%-100% for the other labels. — [RPEval, Table 3](https://arxiv.org/pdf/2601.16621)
- PersistBench's leakage judge matched a single human on 52 samples: 88.5% within one point, quadratic weighted kappa 0.63, exact match 53.9%, about 78% on pass/fail. — [PersistBench, App. E](https://arxiv.org/pdf/2602.01146)
- Judge checks elsewhere: BenchPreS 88.7% agreement, kappa 0.77 (300 outputs); Liu and Ding kappa 0.70 (352 outputs); AgentDAM 98% (one run). These check whether something was mentioned or failed the rubric, which is easier than whether it was welcome. — [BenchPreS](https://arxiv.org/pdf/2603.16557), [Liu and Ding](https://arxiv.org/pdf/2610.11188), [AgentDAM](https://arxiv.org/pdf/2503.09780)

### Inferences
- A workable test for a personal agent: would leaving the memory out make the answer wrong, unsafe or clash with a commitment? An allergy at a restaurant or a date clash passes. A health fact in a work email does not. This matches the necessity rule used across these papers, but no paper validates this exact wording.
- Constraints (allergy, clash, budget) deserve a lower bar for use than preferences and beliefs. EchoMem's constraint/optimisation split, and Liu and Ding's policy of keeping uncertain constraints but dropping uncertain beliefs, both point that way.
- Expect a real grey zone. An in-house evaluation should keep contested cases, record the split of opinions, and score them separately rather than discard them.
- Leakage tests and hidden-constraint tests pull in opposite directions, and no benchmark found scores both on the same user profile. This is an opening for a new test set.

### Gaps
- No study asks the owner of the memory to label appropriateness in a live task.
- No direct experiment was found on date clashes or allergies as "acceptable interruption" cases.

## What does human-computer interaction research say about helpful, creepy or intrusive personalisation, and about proactive interruptions?

### Takeaway
People mostly like being remembered. Discomfort peaks when something is both intrusive and surprising, when a fact crosses from one part of life to another, or when it is wrong. Proactive help is welcome at natural breaks and at low frequency; making it more frequent can halve the number of people who want it.

### Cited Findings
**Helpful vs creepy**
- 18 ChatGPT users rated 215 inferences drawn from their own histories (preprint, 2026). Mean comfort was high (about 4.0 of 5), but 14 of 18 were uncomfortable with at least one. — [When Are LLM Inferences Acceptable?](https://arxiv.org/pdf/2605.10013)
- Comfort was 1.74 when an inference was both intrusive and surprising, 3.17 when intrusive but expected, and 4.82 when neither. — [same study](https://arxiv.org/pdf/2605.10013)
- Being accurate is not enough: 23 of 166 accurate inferences (13.9%) were seen as not worth knowing. The top reason was context collapse (12 of 18 people), then lack of necessity (9), then sensitivity (5). One said "my primary use is for work, I just don't think that it needs to remember stuff about family". — [same study](https://arxiv.org/pdf/2605.10013)
- Comfort with use by the assistant's own platform was 3.75, by advertisers 2.58, and by third parties taking actions 2.34. — [same study](https://arxiv.org/pdf/2605.10013)
- CHI 2026, 20 interviews: most participants were negatively surprised by what ChatGPT had remembered, and wanted more visibility and control. — [AI Never Forgets, university summary](https://grady.uga.edu/research/ai-never-forgets-exploring-users-perceptions-of-ai-memory-and-chatgpts-memory-feature/) (full text not read)
- ACM Web Conference 2026, 80 users' exported data, 2,050 memories: 96% were created by the system without being asked, 28% held GDPR-defined personal data, 52% held psychological insights, and 84% were grounded in what the user had said. — [Algorithmic Self-Portrait](https://arxiv.org/pdf/2602.01450)
- 18 interviews (2025 workshop): users often misunderstand how memory works and want control over creation, use, editing and deletion. — [Zhang et al.](https://arxiv.org/pdf/2508.07664)

**How a memory is brought up**
- Three-week experiment, 169 people (2023): a chatbot that referred to earlier chats seemed more engaging and intelligent. Quoting the user word for word raised concern about data collection (p=0.023); paraphrasing did not reach significance on that item. Overall privacy concern was low, and the topic was dental flossing. — [Cox et al.](https://arxiv.org/pdf/2308.04879)
- 14 companion-app users (preprint): complaints were about true facts at the wrong time, return to closed topics, personal matters carried into a new task, and stale facts such as an old cold. They also disliked being forgotten. — [Before Bringing It Up](https://arxiv.org/pdf/2610.09470)

**Proactive interruptions**
- CHI 2025 randomised study of a coding assistant: 90% (suggest) and 80% (suggest and preview) preferred the proactive version, but only 47% did when suggestions came faster, in larger numbers and without guidance, despite productivity gains. — [Chen et al.](https://arxiv.org/pdf/2410.04596)
- CHI 2025, 18 programmers: proactive help improved efficiency but disrupted work; showing the agent's presence and context reduced the disruption. Prior work it draws on finds interruptions less disruptive at task boundaries. — [Pu et al.](https://arxiv.org/pdf/2502.18658)
- CHI 2026, 32 people: help timed to need improved accuracy by 21% compared with mistimed controls. — [Liu et al.](https://arxiv.org/pdf/2602.00880)
- Models default to speaking up. The original ProactiveBench paper found that most models help when needed but "fail to stay silent when the user does not require any assistance" (233 test events, older models). — [Proactive Agent](https://arxiv.org/pdf/2410.12361)
- PRISM (ICLR 2026) speaks only when estimated acceptance beats a threshold set by the relative cost of false alarms and misses; false alarms fell 22.78% and F1 rose 20.14%. — [PRISM](https://arxiv.org/pdf/2602.01532)
- A KDD 2027 paper counts help and interruption in one unit, steps saved minus steps spent undoing. — [SAVE](https://arxiv.org/pdf/2612.12824) (abstract and introduction only)

### Inferences
- "Use silently" and "say out loud" are separate decisions. Adjusting an answer to a constraint without a preamble avoids much of the surprise, but a constraint that changes the outcome should be named briefly so the user can correct it.
- Surprise can be reduced by showing where a memory came from and by asking once before using a sensitive fact in a new area of life.
- For proactive messages, a false alarm should cost more than a miss unless the item is time-critical, such as a clash.

### Gaps
- No controlled experiment was found that varies the relevance of a memory reference in an LLM assistant and measures creepiness.
- Proactivity evidence is mostly from programming, with short sessions; none covers life-admin agents or messages triggered by memory.
- Samples are small (14-20 in the interview studies) and mostly regular users of these tools.

## Memory poisoning or injection: what matters for a personal agent reading email and web pages?

### Takeaway
Text from emails and web pages can be written into memory and steer later sessions, and prompt-injection detectors miss much of it. Published attack rates come mostly from lab setups and drop when the memory store already holds legitimate content.

### Cited Findings
- MPBench (ICML 2026 workshop, Huawei) plants payloads in documents, web pages, emails, files and tool outputs, then checks a later session. The malicious entry was written to memory in 50.46% of cases on average. Once written, it influenced a later session 41.05% of the time on average, but this varied greatly by agent: 64.70% on Hermes and 17.40% on OpenClaw. Agents that write and retrieve more aggressively were easier to exploit. — [Dash et al.](https://arxiv.org/pdf/2606.04329)
- Off-the-shelf defences caught between 23% and 68% of these attacks. The best, PromptArmor, caught 67.67% with 1% false positives, but only 42.5% of attacks that look like ordinary facts, against 84.4% of blatant ones. — [Dash et al., Tables 3-4](https://arxiv.org/pdf/2606.04329)
- The authors recommend separating untrusted sources from user input when deciding what to write, and recording where each memory came from. These were proposed, not measured. — [Dash et al.](https://arxiv.org/pdf/2606.04329)
- MINJA shows an ordinary user of an agent with shared memory can plant records through queries alone: 98.2% average injection success and 76.8% average attack success. The follow-up paper argues these were idealised conditions. — [MINJA](https://arxiv.org/pdf/2503.03704), [follow-up](https://arxiv.org/pdf/2601.05504)
- The follow-up (preprint, health-record agents) found that existing legitimate memories "dramatically reduce" the attack, and that trust-score filters are hard to tune: they either block everything or miss subtle attacks. — [Devarangadi Sunil et al.](https://arxiv.org/pdf/2601.05504)
- AMIA (EMNLP 2026 Findings) needs fewer queries and includes a variant with no instruction at all, only a false claim presupposed in a natural question. — [AMIA](https://aclanthology.org/2026.findings-emnlp.1312.pdf)
- Harmless-looking stored context can also weaken safety: average jailbreak success rose from 3.9% without memory to 18.2%-24.6% with it (the paper's introduction says 3.1% and about 20%). — [MemGate, Sec. 3.4 vs intro](https://arxiv.org/pdf/2606.06054)

### Inferences
- For a single-user agent, the email and web route matters more than MINJA-style query attacks, which assume a memory store shared between users.
- Relevance filtering is not a security control: a planted "fact" can be perfectly relevant. Source labels, and no automatic memory writes from untrusted content without confirmation, address a different failure.

### Gaps
- No study was found measuring poisoning through a real inbox over time, or measuring how well provenance tracking or write confirmation works.
- Vendor incident reports cited by Dash et al. (Gemini, Microsoft, Amazon Bedrock) were not opened.
