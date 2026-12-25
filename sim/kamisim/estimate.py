"""What a measurement will take, before it starts: tokens, money and time.

A request of today's Kami is mostly instructions and tools, so its size is measured on the build
with a scripted model. How many requests a real model makes for one message nobody knows before,
so there is a low and a high number. Once some runs are done, they say it better.
"""

from __future__ import annotations

import tempfile
from collections import defaultdict
from dataclasses import dataclass
from pathlib import Path
from statistics import fmean

from . import cases, judge
from .host import ScriptedModel, plain_answer
from .play import play
from .run import Measurement, total

ENOUGH = 20  # runs, to go by them and not by the guess

# Requests for one message of the owner, and for the two hours around a mail.
MESSAGE, MAIL = (1, 4), (2, 15)
GROWS = (1.0, 1.3)  # A request holds what tools have returned before.
ANSWER = (150, 1500)  # tokens, with thinking
SECONDS = (3, 15)  # for one request
STARTING = 3  # seconds for a Host


@dataclass(frozen=True)
class Prices:
    """Dollars for a million tokens."""

    input: float
    output: float
    cached: float | None = None  # As much as the others, unless it is known.

    def of(self, used: dict) -> float:
        cached = self.input if self.cached is None else self.cached
        return (used["in"] * self.input + used["cached"] * cached + used["out"] * self.output) / 1e6


@dataclass(frozen=True)
class Expected:
    runs: int
    tokens: tuple[int, int]
    dollars: tuple[float, float] | None
    hours: tuple[float, float]
    from_runs: int  # How many finished runs it goes by. 0: a guess.
    judge_calls: int


def request_size(binary: Path) -> int:
    """Tokens of the first request in a chat, measured."""
    pair = next(p for p in cases.load_pairs() if p.case.now.says)
    model = ScriptedModel(plain_answer)
    sizes = []
    try:
        with tempfile.TemporaryDirectory(prefix="kami-size-") as folder:
            live = Path(folder) / "live"
            seen = play(pair, pair.case, "today", model, live, binary=binary)
            if seen["broken"]:
                raise RuntimeError(f"this build cannot live through a case: {seen['broken']['text']}")
            sizes.append(seen["tokens"]["in"] / sum(step["requests"] for step in seen["steps"]))
    finally:
        model.close()
    return round(fmean(sizes))


def expect(measurement: Measurement, size: int, side_by_side: int, prices: Prices | None) -> Expected:
    jobs = measurement.open_jobs()
    done = defaultdict(list)
    for job in measurement.jobs:
        seen = measurement.result(job)
        if seen and total(seen["tokens"]):
            done[_kind(job)].append(seen)
    count = sum(map(len, done.values()))
    low, high = ({"in": 0, "cached": 0, "out": 0, "seconds": 0.0} for _ in range(2))
    for job in jobs:
        if count >= ENOUGH and done[_kind(job)]:
            runs = done[_kind(job)]
            for end, factor in ((low, 0.8), (high, 1.25)):
                for part in ("in", "cached", "out"):
                    end[part] += factor * fmean(seen["tokens"][part] for seen in runs)
                end["seconds"] += factor * fmean(seen["seconds"] for seen in runs)
        else:
            for n, end in enumerate((low, high)):
                requests = sum((MAIL if step.mail else MESSAGE)[n] for step in job.case.steps)
                end["in"] += requests * size * GROWS[n]
                end["out"] += requests * ANSWER[n]
                end["seconds"] += STARTING + requests * SECONDS[n]
    questions = sum(any(step.expect.judge) or cases.only_forbids(step) or bool(step.expect.save or step.expect.no_save) for job in measurement.jobs for step in job.case.steps)
    return Expected(
        runs=len(jobs), tokens=(round(total(low)), round(total(high))), dollars=prices and (prices.of(low), prices.of(high)),
        hours=tuple(end["seconds"] / side_by_side / 3600 for end in (low, high)), from_runs=count if count >= ENOUGH else 0,
        judge_calls=judge.calls_for(questions) if questions else 0,
    )


def _kind(job) -> tuple:
    return job.account, any(step.mail for step in job.case.steps), len(job.case.steps)
