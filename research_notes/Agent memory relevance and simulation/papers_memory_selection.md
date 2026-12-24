# How LLM agents should write, organise, retrieve and gate long-term memories: evidence from the academic literature

**How to read the evidence labels.** `[R]` = I read the results section or tables. `[A]` = abstract, introduction or conclusion only. `[S]` = search-result summary only, treat as a lead. "Preprint" means I found no peer-review statement in the paper. "Vendor" means the authors sell or maintain a memory product.

**Benchmark reminders.** LoCoMo: about 10 long two-person chats, about 26k tokens each, 1,540 non-adversarial questions. LongMemEval-S: 500 questions over about 115k tokens of chat. Both score question answering about the past, where the question itself signals that memory is needed. Scores from different papers are not comparable (see key question 5).

## Which approaches exist, and what are their measured results, costs and latencies?

### Takeaway

The best-supported general recipe is raw or lightly structured dated episodes, hybrid (keyword plus vector) search, and a strong reranker or LLM filter; the retrieval step moves accuracy far more than the choice of how memories are written. No architecture wins everywhere: full context wins while history is small, structured state wins for counting, state tracking and long histories, and always-visible memory wins for implicit constraints that no search query would find.

### Cited Findings

**Comparison table (each row is internally comparable only)**

| Study | Setup | Result | Cost or latency | Status |
|---|---|---|---|---|
| [Yuan et al. 2603.02473](https://arxiv.org/abs/2603.02473) `[R]` | LoCoMo, GPT-5-mini, k=5. Accuracy for vector / BM25 / hybrid + LLM rerank | Raw 3-turn chunks 77.9 / 59.2 / 81.1; Mem0-style facts 72.2 / 49.4 / 77.3; session summaries 70.1 / 62.7 / 73.3 | Raw chunks need zero write-time LLM calls | Header says ICLR 2026 conference paper; one benchmark, one answer model |
| [EMem 2511.17208](https://arxiv.org/abs/2511.17208) `[R]` | LoCoMo, GPT-4o-mini, LLM judge | EMem .780, EMem with graph .780, Nemori .744, full context .723, Mem0 .613, Zep .585, LangMem .513, RAG-4096 .302 | ~738 context tokens vs 23,653 for full context | Preprint; baselines copied from the Nemori paper |
| Same `[R]` | LongMemEval-S, GPT-4.1-mini | EMem 83.0, with graph 84.9, Nemori 74.6, full context 65.6 | as above | as above |
| [Mem0 2504.19413](https://arxiv.org/abs/2504.19413) `[R]` | LoCoMo, LLM judge | Full context 72.90; Mem0 graph 68.44; Mem0 66.88; Zep 65.99; best RAG 60.97; LangMem 58.10; ChatGPT memory 52.90; A-Mem 48.38 | Total latency median/p95: full context 9.87/17.12 s; Mem0 0.71/1.44 s; graph 1.09/2.59 s; Zep 1.29/2.93 s; A-Mem 1.41/4.37 s; LangMem 18.53/60.40 s | Vendor |
| [Zep 2501.13956](https://arxiv.org/abs/2501.13956) `[R]` | LongMemEval-S | GPT-4o: Zep 71.2 vs full context 60.2; GPT-4o-mini 63.8 vs 55.4 | 2.58 s vs 28.9 s (GPT-4o); 1.6k vs 115k tokens | Vendor; no plain RAG baseline in the table |
| [TierMem 2602.17913](https://arxiv.org/abs/2602.17913) `[R]` | LoCoMo, GPT-4.1-mini | Summaries only .755; raw logs .873; router that escalates from summary to raw .851 | 1.24 s; 17.18 s; 6.76 s | Preprint |
| [SmartSearch 2603.15599](https://arxiv.org/abs/2603.15599) `[R]` | LoCoMo, raw text, name-weighted substring search, CPU rerankers, no LLM before the answer | 91.9% with 3,141 tokens, +14.8 points over full context in its own harness | ~650 ms on CPU | Vendor preprint |
| [MERIT 2609.05441](https://arxiv.org/abs/2609.05441) `[R]` | Tool-using agent, updated facts, 20-episode histories, GPT-4.1-mini, 270 probes. Task success | Full replay .96; LLM summary .88; vector + LLM conflict resolver .81; vector + recency .78; key-value fact store .77; vector in time order .72; hybrid .58; plain vector .50 | Per episode ×10⁻⁴ USD: replay 102.7; summary 17.2; resolver 7.9; recency 9.3; facts 7.6; plain vector 8.8 | Independent authors, preprint; synthetic |

**Full context**
- On ConvoMem (75,336 synthetic enterprise QA pairs), long context scored 70–82% vs 30–45% for Mem0 under 150 conversations. The authors recommend long context up to roughly 30–50 conversations, tolerable to about 150, then retrieval. At 300 conversations accuracy fell from 82% to about 65% at about $0.08 per response. [ConvoMem 2511.10523](https://arxiv.org/abs/2511.10523) `[R]`, preprint, Salesforce.
- With prompt caching at a 90% discount, a Mem0 pipeline becomes cheaper than resending a 100k-token history after about 10 turns (13 turns at 30k, 9 at 500k). Costs: writing $0.0435 per ~101.6k-token conversation, reading $0.0013 per query; long context $0.0265 for the first turn, ~$0.0036 for cached turns. Accuracy strongly favoured long context (GPT-5-mini): LoCoMo 92.85 vs 57.68, LongMemEval 82.40 vs 49.00, PersonaMem v2 69.75 vs 62.48. [2603.04814](https://arxiv.org/abs/2603.04814) `[R]`, preprint; only one flat memory system, extracted by a small model, was tested.
- Whether full context beats retrieval depends on the answering model. On LongMemEval-S (n=100), full context minus RAG was +2.6 points for GPT-4o-mini, −30.7 for Claude Sonnet (63% of its errors were refusals) and +14.0 for Gemini 2.5 Flash. [MemDelta 2606.29914](https://arxiv.org/abs/2606.29914) `[R]`, preprint.

**Always-injected memory and profiles**
- On implicit "you should have been reminded" tasks, a Letta-style always-visible core memory scored 62.29 vs full context 60.00, Mem0 53.20, plain RAG 51.62 and A-Mem 41.42, all on GPT-4.1. [TriggerBench 2606.23459](https://arxiv.org/abs/2606.23459) `[R]`, preprint.
- On PersonaMem v2 (5,000 questions), episodes plus profile scored 53.25, profile only 48.30, episodes only 43.93. [EverMemOS 2601.02163](https://arxiv.org/abs/2601.02163) `[R]`, vendor preprint.
- A profile is also the larger source of irrelevant personalisation (details under key question 2). [PRISK 2608.28833](https://arxiv.org/abs/2608.28833) `[R]`.
- A curated always-loaded map under a fixed budget starts strong and decays as items are evicted: recall of early content fell from 96.3 to 72.2 over nine simulated weeks. [Ground Truth First 2607.21962](https://arxiv.org/abs/2607.21962) `[R]`, single author promoting own library.

**Retrieval design: granularity, keys, reranking**
- In the 3 writes × 3 retrievers grid, retrieval method moved average accuracy by 14–23 points and write strategy by 3–8. Retrieval precision@5 correlated with accuracy at r = 0.98. Retrieval failures explained 11–46% of questions, failure to use retrieved text 4–8%, hallucination 0.4–1.4%. [2603.02473](https://arxiv.org/abs/2603.02473) `[R]`.
- Removing the LLM relevance filter from EMem cut LoCoMo accuracy .780→.748, and .780→.733 in the graph variant. [2511.17208](https://arxiv.org/abs/2511.17208) `[R]`.
- SmartSearch found 98.6% of gold evidence by search, but without ranking only 22.5% survived the token budget. Adding a small cross-encoder raised its accuracy from 76.8 to 84.7. [2603.15599](https://arxiv.org/abs/2603.15599) `[R]`.
- LongMemEval (ICLR 2025): indexing each session by its text plus extracted facts raised recall@5 .706→.732 (and .582→.644 for single rounds). Replacing the raw text with summaries or facts lowered QA accuracy, except for multi-session reasoning. Filtering by an inferred time range raised recall on temporal questions by 11.3% (rounds) and 6.8% (sessions) on average, but needed a strong LLM to infer the range. [2410.10813](https://arxiv.org/abs/2410.10813) `[R]`.
- SeCom (ICLR 2025): topic-coherent segments beat fixed units on LoCoMo (GPT-4 score): segments 71.57, single turns 65.58, sessions 63.16, full history 54.15, summaries 53.87 (BM25 for the first three). Compressing text before indexing mattered: removing it cost 9.46 points. [2502.05589](https://arxiv.org/abs/2502.05589) `[R]`.
- EverMemOS also found semantic segmentation better than fixed chunks and slightly better than true session boundaries (89.16 vs 87.66 with GPT-4.1-mini). [2601.02163](https://arxiv.org/abs/2601.02163) `[R]`.
- RMM (Google): learning a reranker from which memories the answer cited raised LongMemEval accuracy from 58.8 (RAG) to 61.2. Tuning the retriever without a reranker collapsed it to 31.0. [2503.08026](https://arxiv.org/abs/2503.08026) `[R]`.
- Embedding choice alone moved verbatim RAG on LongMemEval-S from 47.2 to 53.4 (n=500, p=.004). [MemDelta](https://arxiv.org/abs/2606.29914) `[R]`.
- On PersonaMem v2 (180 questions), sentence retrieval using 5% of the history matched full history (54.4 vs 54.4 with Claude Opus 5.5; 40.6 vs 43.3 with GPT-5.6-terra). An oracle given only the evidence beat full history by 15.6 points on both. Compact contexts fell 16.7 to 33.3 points on "ask to forget" questions, because they kept the preference and dropped the request to forget it. [2610.14952](https://arxiv.org/abs/2610.14952) `[R]`, single-author preprint, small n.
- An LLM-free recommender cascade reportedly beat A-Mem, HippoRAG 2 and others by 10–31 points on LongMemEval multi-session questions and matched a 64-call LLM reranker at 3.2× lower serving cost. [AgentMemRec 2610.34673](https://arxiv.org/abs/2610.34673) `[A]`.

**Model-driven search tools and file-system memory**
- In a 116-question LongMemEval-S subset, grep with inline results beat vector search in all 10 harness–model pairs (for example 93.1 vs 83.6 with Opus 4.6 in one harness, 76.7 vs 75.0 in another). When results were delivered through files, vector won 5 of 10. The harness mattered as much as the retriever. [2605.15184](https://arxiv.org/abs/2605.15184) `[R]`, preprint. Caveats: the corpus held pre-extracted dated events, and one harness seeded every run with vector results.
- A file-and-grep harness had a better average rank than long context and eight memory systems across five task families (4.10 vs 4.93 for long context), yet was weak on LoCoMo (45.0 vs 61.5 long context, 67.3 for the paper's own method). [2606.04315](https://arxiv.org/abs/2606.04315) `[R]`, preprint, Qwen3-32B.
- On 51 hard problems needing organised state (ledgers, trees, state tracking), a markdown-file agent scored .59; EMem .25, Mem0 .30, Mem0 graph .22, plain retrieval .06. [StructMemEval 2602.11243](https://arxiv.org/abs/2602.11243) `[R]`, preprint, small n.
- MemGPT: letting the model page and search memory raised deep-memory-retrieval accuracy from 35.3 to 93.4% with GPT-4 Turbo, and 32.1 to 92.5% with GPT-4. The baseline saw only a lossy summary. [2310.08560](https://arxiv.org/abs/2310.08560) `[R]`. Zep's authors later got 94.4% on the same test by simply loading the whole 60-message conversation, so the test does not separate systems. [2501.13956](https://arxiv.org/abs/2501.13956) `[R]`.

**Hierarchical, topic-structured and graph memory**
- Adding a graph gave no gain on LoCoMo with GPT-4o-mini and about one point with GPT-4.1-mini in [EMem](https://arxiv.org/abs/2511.17208) `[R]`, and +1.6 points in [Mem0](https://arxiv.org/abs/2504.19413) `[R]` with about 1.5× the latency and no multi-hop benefit.
- Graph memory gained with tenure. Weeks 3/6/9: graph 75.9/79.0/90.4, curated map 81.2/79.6/78.4, vector 75.3/68.8/74.7, layered hybrid 80.2/85.8/93.2, full history 82.4/85.8/88.9. The interaction was p = .063 under the main judge and .031 under a second judge. The hybrid read about half the tokens of full history at week 9. [2607.21962](https://arxiv.org/abs/2607.21962) `[R]`, 6 simulated users × 3 replicates.
- A navigation agent over a file-like hierarchy beat embedding retrieval (LoCoMo 51.6 vs 43.4; LongMemEval 55.9 vs 30.2) but needed about 5 LLM calls per question. [HORMA 2606.11680](https://arxiv.org/abs/2606.11680) `[R]`, vendor-affiliated preprint.
- KITE, a topic-vocabulary index with query plans and no vectors, reports LoCoMo 93.5 and LongMemEval-S 86.0 at ~1.6k tokens. [2610.41521](https://arxiv.org/abs/2610.41521) `[R]`, vendor preprint, not independently replicated.

**Reflection and consolidation**
- Generative Agents scored memories by recency, importance and relevance, and added periodic reflection. In a 100-person believability ranking, the full system scored 29.89 (TrueSkill), without reflection 26.88, without reflection and planning 25.64, human crowdworkers 22.95, and with no memory 21.21. This measures believability, not recall accuracy. [2304.03442](https://arxiv.org/abs/2304.03442) `[R]`.
- Repeated LLM rewriting of memories first helps, then harms (see key question 6). [2605.12978](https://arxiv.org/abs/2605.12978) `[R]`.

**Learned or RL-trained memory managers**
- Memory-R1 on LoCoMo (Qwen-2.5-7B, LLM judge): RL 62.74 vs Mem0 45.68. The same model with plain supervised fine-tuning reached 58.76; on LLaMA-3.1-8B it was 61.51 (RL) vs 61.13 (supervised), so most of the gain is fine-tuning rather than RL. [2508.19828](https://arxiv.org/abs/2508.19828) `[R]`, preprint.
- Mem-α trained a 4B memory writer on 32 H100 GPUs for three days: .642 average vs .588 long context and .567 BM25 top-2, all with 32k-limited Qwen3-32B baselines. Untrained, the same 4B model scored .389. [2509.25911](https://arxiv.org/abs/2509.25911) `[R]`, preprint.

**Action tasks rather than question answering**
- DolphinBench (600 tasks where the request does not say memory is needed): with one agent, built-in memory 65.67%, Mem0 70.67, Hindsight 69.50, Honcho 68.50, Supermemory 59.17, at total costs of $61 to $346. With Claude Code and Sonnet 5: built-in 26.33, Mem0 32.33, Honcho 35.83. Rankings changed with the harness. [2609.24971](https://arxiv.org/abs/2609.24971) `[R]`, written by the Mem0 team.
- MemoryArena (linked multi-session tasks): every method scored low, external memory did not reliably beat long context, and long-context agents were the fastest (average 74 s per subtask for its GPT-5-mini-class agent vs 99–133 s with memory systems and 90–107 s with RAG). Memory helped only when traces exceeded what the model could handle. [2602.16313](https://arxiv.org/abs/2602.16313) `[R]`, preprint.
- Typed state in code answered aggregate questions ("how many trips last year?") at 99%, vs 43% and 6% for two retrieval systems; code running over all raw records reached 100%. The typed state did not help ordinary recall (−1.3 points when removed, p = .67). [User as Code 2606.16707](https://arxiv.org/abs/2606.16707) `[R]`, company preprint, own benchmark.

**Build cost and latency**
- LoCoMo latency per turn: plain RAG .78 s, SimpleMem 1.06, Nemori 1.13, A-Mem 1.18, MAGMA 1.46, full context 1.73, MemoryOS 32.37. Building A-Mem took about 15 hours; Nemori used 7.04M tokens and SimpleMem 1.3M. Weaker models corrupted structured writes (17.9% format errors with GPT-4o-mini, 30.4% with Qwen-2.5-3B in Nemori). [2602.19320](https://arxiv.org/abs/2602.19320) `[R]`, preprint.
- Mem0 ingestion took about 120 minutes, over 1,000 calls and over $0.50 per LongMemEval-S instance, vs about 60 seconds and $0.01 for RAG. [MemDelta](https://arxiv.org/abs/2606.29914) `[R]`.

### Inferences

- **Best measured bet for one main chat plus topic chats:** keep raw dated episodes as the source of truth; add a small always-visible layer for standing constraints, commitments and upcoming dates; run hybrid search with a reranker on every turn; and also give the model a search tool. No study tested this exact combination. The nearest is the "layered hybrid" in 2607.21962, a synthetic study by one author.
- Extracted facts are worth more as extra search keys than as replacements for the text.
- A fixed-key state table (current value, valid dates) earns its place for counts, current status and date checks, not for general recall.
- Full context should be the default while a user's whole history is small, and must remain a baseline in any evaluation.
- RL-trained managers are not yet a practical first choice: training is expensive, gains over supervised fine-tuning are small, and baselines are weak.

### Gaps

- No head-to-head of all these families with the same model, judge, token budget and latency accounting, on personal-assistant tasks.
- Latency figures come from different hardware, networks and years; most papers do not separate search time from write time.
- I did not read results for A-Mem, HippoRAG 2, LightMem, Hindsight, GAM or MemAgent in their own papers; their numbers here come from other papers' tables.

## What does the evidence say about deciding WHETHER to retrieve or use memory, separately from ranking?

### Takeaway

Evidence for personal memory is thin, but it points one way: retrieve automatically on every turn and filter afterwards, instead of asking the model to decide whether to search. Models rarely search when they should, and when memory is already in the prompt most models over-use it, so the "should I use this?" decision needs its own step and its own test.

### Cited Findings

**Leaving the decision to the agent loses recall**
- PraxisMemBench compared memory supplied at set points with the agent choosing when to search. Tool-session success fell 26.34→10.42% and memory QA 10.71→2.86% in one system (19.12→8.33 and 3.57→0 in another). Agents searched at least once in only 57.3% of sessions. [2610.20022](https://arxiv.org/abs/2610.20022) `[R]`, preprint. Caveat: the autonomous requests were also less specific, so this is not a clean ablation.
- MemCog, a system whose prompt tells the agent to explore memory unprompted, lost 14.6 points of recall@5 (59.51→44.90) on proactive cases when that instruction was removed, but only 0.35 points on LoCoMo. Ordinary QA benchmarks therefore hide this failure. [2605.28046](https://arxiv.org/abs/2605.28046) `[R]`, company preprint, own benchmark.
- Tenure's author reports that another product (Hindsight) moved from a model-selected memory tool to automatic recall before each call, because the model sometimes finished turns without using it. [2605.11325](https://arxiv.org/abs/2605.11325) `[R]`, single-author preprint promoting own tool.

**Similarity is a poor test of need**
- In TriggerBench the trigger often shares no words with the constraint, so embedding search misses it. GPT-4.1 with full context scored 73.36 on clean cases but 36.68 when the same turn also contained another request. Plain recall stayed near 98% up to 100k tokens while proactive recall fell. [2606.23459](https://arxiv.org/abs/2606.23459) `[R]`, 1,265 tasks.
- Models trade missed reminders against false ones: GPT-5.2 (high reasoning) scored 94.88 on cases needing a reminder and 43.94 on cases that did not; GPT-4o scored 42.62 and 82.7. Saying "remind me" explicitly raised one category from 57.4 to 100. [2606.23459](https://arxiv.org/abs/2606.23459) `[R]`.
- LoCoMo-Plus tests implied constraints ("I'm on a diet" … "I want a late-night snack"). Accuracy fell from LoCoMo to LoCoMo-Plus: Mem0 57.24→15.80, SeCom 57.53→14.90, A-Mem 59.64→17.20, best RAG 45.32→15.55, Gemini 2.5 Pro with full context 71.78→26.06. [2602.10715](https://arxiv.org/abs/2602.10715) `[R]`, preprint.
- For emotional-support chats, the best embedding model found the right memory first in under 10% of cases (46.4% within the top 10). Asking the LLM to reason about the user's need first improved memory-type choice from about .49–.53 to .58–.59, still far from ideal. [ENPMR-Bench 2605.27240](https://arxiv.org/abs/2605.27240) `[R]`, preprint, over 1,800 dialogues.

**Using what is already in context**
- MemCalib labels each memory item as ignore, constrain or control. On 1,500 test cases, the best model (GPT-5.6-SOL) got everything right in only 28.4% of cases; it over-used at least one item in 53.3% and under-used in 35.8%. Claude Sonnet 4.6: 19.1%, 65.4%, 37.9%. All models except Qwen3-8B over-used more than they under-used. Standard training fixed one direction and worsened the other. [2609.24259](https://arxiv.org/abs/2609.24259) `[R]`, preprint, LLM judge with 96.7% human agreement on 150 judgements.
- PRISK (13 models; [EMNLP 2026](https://aclanthology.org/2026.emnlp-main.679)): in a 2×2 test (N = 800 per risk), the always-present profile drove irrelevant personalisation (β = −2.05, p < .001) while retrieved memory had almost no effect (β = −0.01, not significant) and partly corrected the profile's bias. Asking the model to self-check raised the relevance score from 15.6 to 91.0 for Claude Haiku 4.5 and 21.5 to 81.0 for Gemini 2.5 Pro, but did not fully fix deeper bias. [2608.28833](https://arxiv.org/abs/2608.28833) `[R]`. (Overlaps with the over-personalisation researcher.)
- In coding, memory left resolve rates within 0.4 points of no memory over 8,000 episodes; most delivered entries were irrelevant, and 51–80% of relevant ones went unused. [MemUse 2611.01718](https://arxiv.org/abs/2611.01718) `[R]`, preprint, different domain.

**Precision is rarely measured**
- PrecisionMemBench scores which items were returned, including items that must not be. Most systems had recall of .88–1.00 with precision of .05–.22. After topic drift, off-topic items made up 74–94% of what most systems returned. [2605.11325](https://arxiv.org/abs/2605.11325) `[R]`. Caveats: only 89 cases over 35 memories, and the author's own product scored a perfect 1.00.

**Gates that work in other settings**
- TARG decides whether to search from the model's uncertainty in a short draft. It cut retrieval 70–90% with equal or better accuracy than always retrieving on five open-domain QA sets. A simple "do you need to search?" prompt also worked on Natural Questions (39.4 at 22.8% retrieval vs 38.8 never, 37.4 always; Qwen2.5-7B). [2511.09803](https://arxiv.org/abs/2511.09803) `[R]`, TMLR 2026.
- Sufficient Context (ICLR 2025): an LLM can judge whether context is enough to answer with 93% accuracy. Models given insufficient context tended to hallucinate more than abstain. Combining sufficiency with model confidence improved the share of correct answers among those given by 2–10%. [2411.06037](https://arxiv.org/abs/2411.06037) `[R]`.
- TierMem's trained "is the summary enough?" router caught 71.7% of hard cases (F1 40.6). An untuned GPT-4.1-mini router caught 76.4% with the same final accuracy (.851). [2602.17913](https://arxiv.org/abs/2602.17913) `[R]`.
- MemGuide, for task-oriented dialogue, selects memories by the user's intent and by which task details are still missing; success rose 88→99% with 2.84 fewer turns. [2505.20231](https://arxiv.org/abs/2505.20231) `[A]`.

### Inferences

- Uncertainty-based gates such as TARG probably do not transfer. A model can know that it does not know a public fact; it cannot sense that an unseen personal fact exists.
- Four decisions should be separate and logged separately: search (cheap, always), relevant enough to show, how strongly it should shape the answer (ignore, constrain, decide), and whether to mention it.
- Run a second route that does not depend on similarity: standing constraints and dated commitments checked against each turn.
- The always-visible layer both fixes missed constraints and causes over-personalisation. It should hold constraints and commitments, not general traits or interests, and tests need negative cases.

### Gaps

- No study isolates a pre-retrieval "is memory needed?" gate on personal memory while holding the request constant.
- No study measures the cost and latency of a per-turn relevance classifier in a live assistant.
- Thresholds for precision against recall in personal use are not established.

## What is known about topic- or domain-scoped memory, routing between scopes, and cross-topic conflicts such as a date clash?

### Takeaway

Topic structure helps as a way to cut and label memories and as a ranking signal, and hard filters help when labels are certain. I found no study that tests a main chat alongside topic chats, routing between them, or a date clash across them, so that part of the design rests on inference.

### Cited Findings

**Evidence for scoping**
- Filtering to the correct namespace before search raised top-20 recall .432→.533, cut similarity computations 58×, and removed wrong-scope results (.084→0); reader accuracy rose .053–.068. Searching globally, then filtering a deep candidate list (500), nearly matched recall. LLM checks of eligibility from text alone were weak (ROC-AUC .626 and .522) and dropped needed evidence. [2610.07309](https://arxiv.org/abs/2610.07309) `[R]`, preprint, 3,767 queries. **Limits: "namespace" means a persona with trusted labels, and all correct evidence sits inside it. It says nothing about facts that belong to another topic.**
- STITCH (ACL Findings 2026) tags each memory with topic scope, event type and entities. Removing topic scope was the most damaging ablation: F1 .844→.463 (small), .682→.257 (medium), .592→.213 (large). On long histories STITCH beat the best baseline (.592 vs .282); on LoCoMo it lost to full context (.703 vs .811). [2601.10702](https://arxiv.org/abs/2601.10702) `[R]`, [published version](https://aclanthology.org/2026.findings-acl.584). Large set: 61 questions from 2 trajectories.
- STITCH's label errors show the risk of routing: in the authors' error analysis, 78.4% of cases chose a label the question did not support and 71.8% had the wrong level of detail (cases can show both). The authors recommend hierarchical labels or deferring the choice over a one-shot commitment. [2601.10702](https://arxiv.org/abs/2601.10702) `[R]`.
- Topic documents plus a recent buffer and agentic reading scored 64.7 on MemoryAgentBench vs 45.5 for the best baseline (GPT-5-mini). [Infini Memory 2606.10677](https://arxiv.org/abs/2606.10677) `[R]`, preprint.
- Topic-coherent segments beat turns and sessions (SeCom, EverMemOS, key question 1).
- Mixing in 1, 2 and 4 unrelated topic histories hurt full context more than retrieval or structured memory. [MemEye 2605.15128](https://arxiv.org/abs/2605.15128) `[R]`, figure only, multimodal, 371 questions.
- Splitting an always-loaded index by life domain and loading details on demand cut prompt cost 14.9× with no accuracy loss on 500-record states. [User as Code](https://arxiv.org/abs/2606.16707) `[R]`.
- One book chapter reports that dynamic topic retrieval beat both unstructured retrieval and fixed topic partitions. [Springer](https://doi.org/10.1007/978-3-032-29292-6_19) `[S]`.

**Evidence that hard separation has a price**
- With separate stores for personal and procedural memory, completion was 84.7/84.5% on tasks needing one store, 80.1% when both were needed, and 77.9% when they depended on each other. 72.9% of late-stage failures concerned relations between memories. [PraxisMemBench](https://arxiv.org/abs/2610.20022) `[R]`.

**Conflict and clash detection (nearest evidence)**
- User as Code runs written rules whenever stored state changes. On 40 cross-session cases (travel documents, drug interactions, scheduling conflicts, deadlines), it raised alerts in 100% (95% CI 91–100), vs 90% for Mem0 and 52.5% for the same system without precomputed alerts. On 20 hard cases with date arithmetic: 85% vs 80% for Mem0 (p = .69, no real difference) and 55% for full context. [2606.16707](https://arxiv.org/abs/2606.16707) `[R]`, own benchmark, tiny n, no false-alarm rate in the parts I read.
- CalConflictBench presents calendar conflicts over a simulated year. A zero-shot model had 45% error, adding a preference memory 41%, supervised training 27%, RL 12%. It tests which event to keep, given that the clash is already known. [PEARL 2601.11957](https://arxiv.org/abs/2601.11957) `[R]`, preprint.
- STALE includes changes in one attribute that silently invalidate another; the best model reached 55.2% overall (key question 6). [2605.06527](https://arxiv.org/abs/2605.06527) `[R]`.
- MOSAIC checks a new memory against its neighbours at write time; six baselines caught 2–14% of injected errors. [2607.16211](https://arxiv.org/abs/2607.16211) `[S]`.
- MemoryArena's group travel planning, which needs many linked constraints, had near-zero success for every method. [2602.16313](https://arxiv.org/abs/2602.16313) `[R]`.

### Inferences

- Use the topic as a **boost and a label, not a wall**: search the current topic and the global store together, favour the current topic, and always let strong global matches through.
- Keep a **shared layer across topics** for dates, commitments, health and safety constraints, and people. A date clash can only be found if both dates sit in one structure.
- Detect clashes in ordinary code when a dated item is written (interval overlap, travel time, deadline order), then let the model decide whether to raise it. Neither similarity search nor hoping the model notices is supported by the results above.
- Trusted boundaries (another person, another workspace) should be hard filters. Topic labels guessed by a model should not be.

### Gaps

- **No direct evidence** on main chat vs topic chats, routing accuracy between them, how much a wrong route costs, or date clashes across topics. This needs its own evaluation.
- No measured false-alarm rate for automatic clash detection.
- Nothing found on how scoping affects users' trust or their expectations of what one chat knows about another.

## How much do distracting or irrelevant context items harm answers?

### Takeaway

Related-but-wrong items do real damage, commonly 6–11 points from a single hard distractor and far more on multi-step reasoning, and the damage grows with context length. Random filler is less harmful, and one careful agent study found no measurable distraction cost at small memory budgets, so precision matters most for near-misses and stale values.

### Cited Findings

- One hard distracting passage beside the correct one lowered accuracy by 6–11 points on Natural Questions, depending on the model, including Llama-3.3-70B. Weak distractors hurt less. Training on hard distractors raised accuracy on out-of-domain sets by up to 6.7–7.6 points for a 3B model. [2505.06914](https://arxiv.org/abs/2505.06914) `[R]`. The paper also cites earlier work finding that stronger retrievers return more distracting irrelevant passages.
- GSM-DC (reasoning): with one vs fifteen irrelevant items at depth 5, step accuracy fell 43→19% for Grok-3-Beta and 26→2% for GPT-4.1. [2505.18761](https://arxiv.org/abs/2505.18761) `[R]`, synthetic arithmetic.
- GSM-IC: an instruction to ignore irrelevant information raised accuracy from 72.4 to 77.8% on code-davinci-002. [2302.00093](https://arxiv.org/abs/2302.00093) `[S]`, old model.
- NoLiMa removes word overlap between question and fact. At 32k tokens, 11 of 13 models scored half or less of their short-context score. GPT-4o fell from 99.3% in short contexts to 69.7% at 32k, and Llama 3.1 70B from a 94.3 base score to 42.7. GPT-4.1 held up to about 16k. [2502.05167](https://arxiv.org/abs/2502.05167) `[R]`, 7,540 tests per length.
- Chroma tested 18 models: one distractor reduced performance, four reduced it further, and coherent haystacks were harder than shuffled ones. On 306 LongMemEval questions, every model did significantly better with about 300 focused tokens than with about 113k. Claude models tended to abstain; GPT models tended to answer confidently and wrongly. [Chroma, Context Rot](https://www.trychroma.com/research/context-rot) (page read through a summarising fetch), not peer-reviewed; Chroma sells a vector database.
- With only the evidence in context (1.1% of the text), accuracy beat full history by 15.6 points for both models tested. [2610.14952](https://arxiv.org/abs/2610.14952) `[R]`, n = 180.
- **Counter-evidence:** MERIT found no distraction cost on tasks that did not need memory (success .94–.98 with memory vs .96 without, all adjusted p = 1.00) at budgets of about 4,000 characters for retrieval. Injected distractor records had no significant effect, but injected **stale** records cut success by .28–.43. [2609.05441](https://arxiv.org/abs/2609.05441) `[R]`.
- LongMemEval found the best amount of retrieved text depends on the reader: Llama 3.1 8B dropped sharply beyond 3k tokens while GPT-4o kept improving past 20k. [2410.10813](https://arxiv.org/abs/2410.10813) `[R]`.

### Inferences

- The dangerous items are near-misses: an old value of the same fact, a similar event with a different date, the same topic for another person. A topical relevance filter will not remove them; time and status checks will.
- For strong current models, a small set (roughly 700–4,000 tokens in the better systems) is a reasonable starting point, tuned per model.
- Distraction in personal assistants is likely to show up as unwanted mentions and skewed advice more than as wrong answers, which these studies do not measure.

### Gaps

- Most distractor studies use trivia or arithmetic and 2024–25 models. I found no dose–response curve for irrelevant personal memories in assistant replies.
- "The Power of Noise" (2401.14887), often cited for random documents helping, was downloaded but its results not read.

## Are there studies where simple baselines match or beat complex systems, and which results failed to replicate or were criticised?

### Takeaway

Yes, repeatedly: raw text with good retrieval, or plain full context, matches or beats extraction-based memory products on standard QA benchmarks. Published LoCoMo scores are unreliable across papers, because the evaluation setup alone can move a baseline by 14 points and vendors have publicly contradicted each other's numbers.

### Cited Findings

**Simple methods matching or beating complex ones**
- Raw chunks beat extracted facts and summaries under every retriever except BM25, where summaries led. [2603.02473](https://arxiv.org/abs/2603.02473) `[R]`.
- Mem0 72.7% vs plain RAG with the same embedder 73.9% on 88 matched LongMemEval-S cases (p = 1.0; 90% CI −10.8 to +8.4). [MemDelta](https://arxiv.org/abs/2606.29914) `[R]`. The interval is wide and only 2 of 6 question types are covered.
- MemoryAgentBench (ICLR 2026, GPT-4o-mini backbone), overall score: HippoRAG-v2 41.6, BM25 41.5, long-context GPT-4o-mini 42.2, MIRIX with GPT-4.1-mini 37.7, MemGPT 28.3, Zep 24.0, Mem0 21.1. Long-context GPT-5-mini reached 60.6. [2507.05257](https://arxiv.org/abs/2507.05257) `[R]`; parsed from flattened PDF text, so check individual cells before quoting.
- In Mem0's own paper, full context beat Mem0 (72.90 vs 66.88). [2504.19413](https://arxiv.org/abs/2504.19413) `[R]`.
- MERIT's hybrid of facts plus retrieval did worse than facts alone on updated facts (.58 vs .77 at 20 episodes), because adding plain retrieval reintroduced old values. [2609.05441](https://arxiv.org/abs/2609.05441) `[R]`. More components is not automatically better.

**Evidence the other way**
- Structured systems beat simple retrieval on state tracking and ledgers ([StructMemEval](https://arxiv.org/abs/2602.11243) `[R]`), aggregate questions ([User as Code](https://arxiv.org/abs/2606.16707) `[R]`), long tenure ([2607.21962](https://arxiv.org/abs/2607.21962) `[R]`) and, in one test, most LoCoMo questions with strong models ([QEMem 2610.22668](https://arxiv.org/abs/2610.22668) `[R]`: 91.43 vs Mem0 73.57 with Opus 4.5).

**Problems with the evidence base**
- The same full-context baseline scored 77.1 to 91.2% on LoCoMo depending on the evaluation framework. [SmartSearch](https://arxiv.org/abs/2603.15599) `[R]`.
- A LoCoMo audit reports 99 of 1,540 answer keys wrong (6.4%) and a judge that accepted 62.81% of deliberately wrong answers. [locomo-audit](https://github.com/dial481/locomo-audit) `[S]`, not peer-reviewed; the auditors propose their own benchmark ([Penfield](https://penfieldlabs.substack.com/p/proposal-a-new-benchmark-for-long)).
- **Mem0 vs Zep:** Zep claimed 84% on LoCoMo. Mem0's CTO measured 58.44% ± 0.20 over 10 runs. Zep acknowledged a calculation error and gave 75.14% ± 0.17. Mem0's paper had reported 65.99. The thread closed without agreement. [zep-papers issue 5](https://github.com/getzep/zep-papers/issues/5) `[R]`. Both sides are vendors.
- The same system outputs scored 59.97 under one judge and 32.45 under another. [Nous 2606.22030](https://arxiv.org/abs/2606.22030) `[A]`.
- F1 and LLM-judge rankings of memory systems disagree, and LoCoMo and LongMemEval-S now fit in common context windows, so they may no longer test memory. [2602.19320](https://arxiv.org/abs/2602.19320) `[R]`. Lenient judge prompts can reverse rankings. [2606.04315](https://arxiv.org/abs/2606.04315) `[R]`.
- MemPalace's "100% on LoCoMo" used the top 50 results; raw recall@10 was 60.3%. [2604.21284](https://arxiv.org/abs/2604.21284) `[S]`.
- Memory-R1's headline F1 gain differs between versions of the paper (28% vs 68.9%). [2508.19828](https://arxiv.org/abs/2508.19828) `[A]`.
- Zep's authors could not reproduce MemGPT's result with GPT-4o-mini because the published method lacked detail. [2501.13956](https://arxiv.org/abs/2501.13956) `[R]`.
- Logs from a fixed top-k retriever cannot by themselves show whether a memory was worth retrieving; some randomisation is needed. [2611.03289](https://arxiv.org/abs/2611.03289) `[A]`.

**A conflict between sources.** Mem0 scores anywhere from about 49 to 73% on LongMemEval-S and 57 to 74% on LoCoMo across the papers above, depending on version, model, judge and token budget. Treat every single-number ranking of products as unsettled.

### Inferences

- Any new design should be judged against three cheap baselines with the same model and judge: full context, raw chunks with hybrid search and reranking, and no memory.
- Complex memory is justified by specific question types (current state, counts, implied constraints), so report those separately instead of one average.
- Vendor papers and single-author library papers dominate the top of the leaderboard; none of the 90%+ LoCoMo claims here has independent replication that I found.

### Gaps

- I did not search OpenReview discussions, so reviewer criticism of the ICLR and NeurIPS papers is not covered.
- I did not verify the LoCoMo audit's error list myself.

## What works for temporal updates, contradictions, forgetting, and provenance?

### Takeaway

Keep old facts but mark them as replaced, with dates and sources; resolve conflicts either when writing or just before answering, because models shown both values often act on the old one. Overwriting text in place, repeatedly rewriting summaries, and relying on labels alone all have measured failures.

### Cited Findings

**Updates**
- MERIT, updated facts: 73% of retrieval failures were the agent acting on the old value **while the current value was also in its context**. Showing the same items in time order with session labels raised success .59→.88. Recency weighting and time ordering added .11–.46, and an LLM pass that removes replaced values added .26–.43. When users changed a fact without saying so, plain similarity retrieval fell to .29–.39 while conflict resolution and summaries stayed at .94–.99. [2609.05441](https://arxiv.org/abs/2609.05441) `[R]`, 98,590 episodes, three synthetic domains, single revisions only.
- STALE (400 scenarios, 1,200 queries): best model 55.2% (Gemini 3.1 Pro), GPT-5.4 15.7%. With GPT-4o-mini: LightMem 17.8, plain 8.7, Mem0 8.3, Zep 6.0, A-Mem 5.1. Models often recognised the new state when asked directly (Gemini 92%) but still accepted a question built on the old one (30%). LightMem retrieved the new evidence 77.5% of the time yet flagged only 3.3% of old entries for update. A write-time adjudicator by the same authors reached 68.0%. [2605.06527](https://arxiv.org/abs/2605.06527) `[R]`, preprint.
- MemoryAgentBench: with facts revised over long inputs, multi-hop accuracy was at most 7% for every GPT-4o-mini memory system; single-hop was 48 for BM25, 54 for HippoRAG-v2, 18 for Mem0 and 7 for Zep. [2507.05257](https://arxiv.org/abs/2507.05257) `[R]`; parsed table.

**Contradictions**
- On MemConflict no system won overall (best average .5539) and none recognised conflicts explicitly more than about 25% of the time. [2605.20926](https://arxiv.org/abs/2605.20926) `[R]`.
- On SubtleMemory, perfect retrieval gave 85.4% with GPT-5.4 vs 70.0 for the best system (A-Mem), and contradictory cases were hardest. [2606.05761](https://arxiv.org/abs/2606.05761) `[R]`.
- "Newest wins" is not enough: some conflicts cannot be resolved from the record, and extraction can lose the relation between the two statements. Models notice such conflicts more often than they ask the user. [TANGLE 2608.13921](https://arxiv.org/abs/2608.13921) `[A]`.
- Weighting facts by source reliability made no difference on LoCoMo but won clearly (100 vs 67 for last-write-wins) on a controlled test with unreliable sources. [2606.22030](https://arxiv.org/abs/2606.22030) `[A]`.

**Do not erase or keep rewriting**
- PACMI: updating memories in place matched other methods on current facts but scored .42 on questions about the past, vs 1.00 when history was kept. Checking whether the question assumes an old value was the most useful single step for such questions (3 vs 50 errors in 100). Propagating changes to dependent memories gave no significant gain in answers (3 vs 11 errors in 300, p = .057). [2610.05732](https://arxiv.org/abs/2610.05732) `[R]`, 100 cases, dependency graph supplied by hand.
- Repeated consolidation degraded memory: on 19 ARC-AGI tasks GPT-5.4 had solved perfectly without memory, accuracy fell to 52.6–54% after streamed consolidation. WebShop success fell .64→.20 as examples grew from 8 to 128 in one method. The effect appeared across seven frameworks. Raw episodes alone were competitive. [2605.12978](https://arxiv.org/abs/2605.12978) `[R]`, [NeurIPS 2026 poster](https://neurips.cc/virtual/2026/loc/atlanta/poster/148715). Caveat: problem-solving memory, not personal facts.
- Never overwriting extracted facts was the largest single gain in User as Code (+19.0 points on LoCoMo), and regenerating structure from all facts beat editing it step by step (+12.3). [2606.16707](https://arxiv.org/abs/2606.16707) `[R]`.
- In the tenure study, facts written vaguely were missed 24.2% of the time vs 1.6% when written clearly. A cold filed in a "temporary condition" slot overwrote a permanent allergy. Its rule: replace, never erase. [2607.21962](https://arxiv.org/abs/2607.21962) `[R]`.

**Forgetting**
- For task agents, deleting records that had repeatedly led to poor results improved accuracy in 3 of 4 agents when a strict (human-based) evaluator scored outcomes (for example 38.67→42.06 with 1,012→784 records); with a rough automatic evaluator it helped only 1 of 4. Deleting by age and use shrank memory by about 70% at little cost in most agents. Adding everything unfiltered spread errors. [2505.16067](https://arxiv.org/abs/2505.16067) `[R]`, GPT-4o-mini, four task agents, needs an outcome signal.
- Requests to forget are a weak spot for compact contexts (−16.7 to −33.3 points vs full history). [2610.14952](https://arxiv.org/abs/2610.14952) `[R]`, 30 questions.

**Provenance**
- Links from summaries to raw logs added 1.5 points overall and 4.2 on escalated questions; systems relying on summaries lacked the needed evidence in 14.7–23.3% of LoCoMo questions. [TierMem](https://arxiv.org/abs/2602.17913) `[R]`.
- Planted memories caused wrong actions in 2–93% of attempts across six models. Labelling the source cut this to 0–1% for four models but left 15% and 67% for two; enforcement in code gave 0% unless the user approved the action. Enforcement cost 3–14 points of unassisted completion. Merging trusted and untrusted entries made the user's own statements distrusted. [2611.36401](https://arxiv.org/abs/2611.36401) `[R]`, single author, synthetic.
- MERIT found that neither time signals nor conflict resolution protects against corrupted records. [2609.05441](https://arxiv.org/abs/2609.05441) `[R]`.

### Inferences

- Store with each memory: who said it, when, in which chat, the date it applies to, its status (current, replaced, retracted, uncertain) and a link to the original message.
- Do both: compare a new item with its near neighbours when writing, and show retrieved items oldest-first with dates and status when reading. The read-time step is cheap and has the cleanest causal evidence.
- Build any summary or profile from the raw records each time, not from the previous summary.
- Treat a request to forget as a hard rule applied in code to every layer, not as another memory to be retrieved.
- Ask the user when a conflict cannot be settled from dates and sources and the outcome matters.

### Gaps

- No study found with several successive revisions of real personal facts over months; the strongest evidence uses single synthetic revisions.
- No tested rule for when old personal memories should fade; decay formulas are common but rarely ablated.
- Little evidence on users' tolerance for being asked to settle conflicts.
