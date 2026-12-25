"""Plays all chosen cases, several side by side, and keeps every result.

A measurement is a folder in runs/. It says what is measured (`plan.json`), and holds one file for
each run, so the runner continues after a stop, a crash or a restart of the computer where it was:

    results/     what counts, one file for each run
    attempts/    runs that were given another try after an outage at the provider
    evidence/    what each run got and wrote, packed
    started/     runs under way. One that is left over counts as the most that it could have used
    live/        the Hosts of the runs under way. A key is in them, so leftovers are deleted at once

Nothing that Kami does wrong gets another try. Only a run that ended because the provider was
overloaded or away does, up to twice, and only if nothing was wrong in it until then.
"""

from __future__ import annotations

import fcntl
import hashlib
import json
import os
import random
import re
import shutil
import threading
from collections import Counter
from concurrent.futures import FIRST_COMPLETED, ThreadPoolExecutor, wait
from dataclasses import dataclass
from datetime import datetime
from pathlib import Path

from . import cases, score
from . import host as hosts
from .play import Limits, play

RUNS = hosts.REPOSITORY / "sim" / "runs"
TIMES = {"today": 5, "empty": 5, "handed": 5, "without": 2}
REPEATS = 2  # of one run
WAITS = (30, 120)  # seconds before a repeat
IN_A_ROW = 3  # runs that the provider did not serve, before the runner stops asking it


STOPPED = "you stopped it"


class Refused(Exception):
    """Nothing was started, and the text says why."""


@dataclass(frozen=True)
class Job:
    """One run."""

    pair: cases.Pair
    case: cases.Case
    account: str
    number: int

    @property
    def id(self) -> str:
        return f"{self.case.id.replace('/', '-')}~{self.account}~{self.number}"

    @property
    def wording(self) -> str:
        """Another wording of the pair is another case, and its old results say nothing about it."""
        return _digest(repr(self.pair))


def _digest(text: str) -> str:
    return hashlib.sha256(text.encode()).hexdigest()[:16]


def _programs() -> str:
    """The part of these programs that a run goes through."""
    return _digest("".join((Path(__file__).parent / name).read_text() for name in ("play.py", "host.py")))


def _write(path: Path, value):
    """Whole or not at all."""
    path.parent.mkdir(parents=True, exist_ok=True)
    fresh = path.with_suffix(".new")
    fresh.write_text(json.dumps(value, ensure_ascii=False, indent=1))
    os.replace(fresh, path)


def total(used: dict) -> int:
    return used.get("in", 0) + used.get("cached", 0) + used.get("out", 0)


class Measurement:
    """What is measured, and what is known so far."""

    def __init__(self, folder: Path, plan: dict):
        """`plan`: build, model (address, name, protocol, effort), cases (ids of pairs) and times (by account)."""
        self.folder = Path(folder)
        if not re.fullmatch(r"[a-z0-9][a-z0-9-]{0,39}", self.folder.name):
            raise Refused("the name of a measurement is made of small letters, digits and hyphens, 40 at most")
        path = self.folder / "plan.json"
        if path.exists():
            old = json.loads(path.read_text())
            if changed := [key for key in plan if old.get(key) != plan[key]]:
                raise Refused(f"{self.folder.name} was begun with another {' and another '.join(changed)}. A measurement stays the same to its end; choose another name")
        self.plan = plan
        self.jobs = _jobs(plan)

    @classmethod
    def open(cls, folder: Path) -> Measurement:
        path = Path(folder) / "plan.json"
        if not path.exists():
            raise Refused(f"there is no measurement {Path(folder).name}")
        return cls(folder, json.loads(path.read_text()))

    def _read(self, path: Path) -> dict | None:
        try:
            return json.loads(path.read_text())
        except FileNotFoundError:
            return None

    def result(self, job: Job) -> dict | None:
        """What `play` brought back. None if this was not run, or only with another wording of the case."""
        saved = self._read(self.folder / "results" / f"{job.id}.json")
        return saved["seen"] if saved and saved["wording"] == job.wording else None

    def outdated(self) -> int:
        """Results that were made before their case was changed. They do not count."""
        saved = [(job, self._read(self.folder / "results" / f"{job.id}.json")) for job in self.jobs]
        return sum(one is not None and one["wording"] != job.wording for job, one in saved)

    def programs(self) -> int:
        """How many versions of the test programs have made the results."""
        return len({json.loads(path.read_text())["programs"] for path in (self.folder / "results").glob("*.json")})

    def open_jobs(self) -> list[Job]:
        return [job for job in self.jobs if self.result(job) is None]

    def attempts(self) -> list[dict]:
        return [json.loads(path.read_text()) for path in sorted((self.folder / "attempts").glob("*.json"))]

    def repeats(self) -> list[dict]:
        """Runs that were tried again after an outage at the provider."""
        return [each for each in self.attempts() if each["why"] == "outage"]

    def interrupted(self) -> int:
        """Runs that were under way when the runner was stopped."""
        return sum(each["why"] == "stopped" for each in self.attempts()) + len(list((self.folder / "started").glob("*.json")))

    def spent(self) -> int:
        """Tokens of all runs, also of those that did not count and of those whose end nobody saw."""
        finished = [json.loads(path.read_text())["seen"]["tokens"] for path in (self.folder / "results").glob("*.json")]
        finished += [each["seen"]["tokens"] for each in self.attempts()]
        return sum(map(total, finished)) + sum(json.loads(path.read_text())["most"] for path in (self.folder / "started").glob("*.json"))


def _jobs(plan) -> list[Job]:
    """In rounds: each case once in each account, then all again. So a stop leaves something even."""
    pairs = {pair.id: pair for pair in cases.load_pairs()}
    if unknown := [id for id in plan["cases"] if id not in pairs]:
        raise Refused(f"there is no case {', '.join(unknown)}")
    jobs = []
    for number in range(1, max(plan["times"].values(), default=0) + 1):
        turn = [Job(pairs[id], case, account, number) for id in plan["cases"] for case in pairs[id] for account, times in plan["times"].items()
                if number <= times and (account != "without" or _comparable(pairs[id], case))]
        random.Random(number).shuffle(turn)
        jobs += turn
    return jobs


def _comparable(pair, case) -> bool:
    return cases.tested(pair) is not None


# ---- running

class Runner:
    """Works through the open runs of a measurement.

    `make_model(job)` gives the model of one run. `limit` are the tokens that all runs of the
    measurement may use together, however often it is continued: a run starts only if the most that
    it can use still fits.
    """

    def __init__(self, measurement: Measurement, make_model, *, binary: Path, side_by_side: int, limit: int, limits=Limits(), waits=WAITS, say=print):
        self.measurement, self.make_model, self.binary = measurement, make_model, binary
        self.side_by_side, self.limit, self.limits, self.waits, self.say = side_by_side, limit, limits, waits, say
        self.folder = measurement.folder
        self._stopping = threading.Event()  # Nothing new is started, and nobody waits for a repeat.
        self._dropped = False  # What is under way is not finished, so it is no result.
        self._writing = threading.Lock()

    def run(self) -> str:
        """Returns why it ended: "" if everything has been run."""
        self.folder.mkdir(parents=True, exist_ok=True)
        with open(self.folder / "lock", "w") as lock:
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError:
                raise Refused(f"another program works on {self.folder.name} already") from None
            shutil.rmtree(self.folder / "live", ignore_errors=True)
            if not (self.folder / "plan.json").exists():
                _write(self.folder / "plan.json", self.measurement.plan)
            self._take_up_what_was_left()
            try:
                return self._work()
            finally:
                shutil.rmtree(self.folder / "live", ignore_errors=True)

    def _take_up_what_was_left(self):
        for path in (self.folder / "started").glob("*.json"):
            left = json.loads(path.read_text())
            self._attempt(left["job"], left["wording"], "stopped", {"steps": [], "tokens": {"in": left["most"], "cached": 0, "out": 0, "guessed": left["most"]}, "seconds": 0})
            path.unlink()

    def _work(self) -> str:
        waiting, running = self.measurement.open_jobs()[::-1], {}
        planned, spent = len(self.measurement.jobs), self.measurement.spent()
        self._repeats = Counter(each["job"] for each in self.measurement.repeats())
        self._allowed = max(5, planned // 20)
        reason, unserved = "", 0
        with ThreadPoolExecutor(self.side_by_side) as pool:
            while True:
                try:
                    while waiting and not reason and len(running) < self.side_by_side:
                        if spent + (len(running) + 1) * self.limits.most > self.limit:
                            if running:
                                break  # They will need less than the most, so another may fit when they are done.
                            reason = f"the limit of {self.limit:,} tokens: {spent:,} are used, and another run may need {self.limits.most:,}"
                            break
                        job = waiting.pop()
                        running[pool.submit(self._one, job)] = job
                    if not running:
                        return reason
                    done, _ = wait(running, return_when=FIRST_COMPLETED)
                    for each in done:
                        job = running.pop(each)
                        seen, used = each.result()
                        spent += used
                        if seen is None:  # Another try could not be waited for.
                            continue
                        left = planned - len(waiting) - len(running)
                        self.say(f"{left:>5} of {planned}  {job.id}: {seen['broken']['text'][:150] if seen['broken'] else 'done'} ({seen['seconds']:.0f} s, {used:,} tokens)")
                        unserved = unserved + 1 if (seen["broken"] or {}).get("kind") == "failed" else 0
                        if unserved == IN_A_ROW and not reason:
                            reason = f"the model failed in {IN_A_ROW} runs in a row, the last time with: {seen['broken']['text'][:300]}"
                            self._stopping.set()
                except KeyboardInterrupt:
                    if self._stopping.is_set():
                        self._drop(running)
                    else:
                        self.say("Stopping. The runs under way are finished first; press Ctrl-C again to drop them.")
                    reason = reason or STOPPED
                    self._stopping.set()

    def _drop(self, running):
        self._dropped = True
        for host in list(hosts._open):
            if host.folder.is_relative_to((self.folder / "live").resolve()):
                try:
                    host.halt()
                except Exception:
                    pass  # Its own thread ends it, and nothing of it is kept.

    def _one(self, job: Job) -> tuple[dict | None, int]:
        """One run with its repeats, and the tokens of all of them."""
        used = 0
        while True:
            tried = self._repeats[job.id]
            started = self.folder / "started" / f"{job.id}.json"
            _write(started, {"job": job.id, "wording": job.wording, "most": self.limits.most})
            model = self.make_model(job)
            live = self.folder / "live" / _digest(job.id)[:8]  # Short: the folder of a Host has a limited length.
            try:
                seen = play(job.pair, job.case, job.account, model, live, binary=self.binary, limits=self.limits)
            finally:
                model.close()
            used += total(seen["tokens"])
            again = not self._dropped and self._may_try_again(job, seen, tried)
            why = "stopped" if self._dropped else "outage" if again else ""
            self._keep_evidence(live, job, why)
            if why:
                self._attempt(job.id, job.wording, why, seen)
            else:
                _write(self.folder / "results" / f"{job.id}.json", {"job": job.id, "wording": job.wording, "programs": _programs(), "at": f"{datetime.now():%Y-%m-%d %H:%M}", "seen": seen})
            started.unlink()
            if not why:
                return seen, used
            if self._dropped or self._stopping.wait(self.waits[min(tried, len(self.waits) - 1)]):
                return None, used

    def _may_try_again(self, job, seen, tried) -> bool:
        if not (seen["broken"] or {}).get("outage") or score.certain_failure(job.pair, job.case, seen):
            return False
        with self._writing:
            if tried >= REPEATS or self._repeats.total() >= self._allowed:
                return False
            self._repeats[job.id] += 1
            return True

    def _attempt(self, job: str, wording: str, why: str, seen: dict):
        with self._writing:
            _write(self._free("attempts", job, ".json"), {"job": job, "wording": wording, "why": why, "seen": seen})

    def _keep_evidence(self, live: Path, job: Job, why: str):
        kept = live.with_name(live.name + ".kept")
        if kept.exists():
            with self._writing:
                target = self._free("evidence", f"{job.id}~{why}", "") if why else self.folder / "evidence" / job.id
                shutil.rmtree(target, ignore_errors=True)
                target.parent.mkdir(exist_ok=True)
                kept.rename(target)

    def _free(self, folder: str, name: str, ending: str) -> Path:
        return next(path for n in range(1, 10_000) if not (path := self.folder / folder / f"{name}~{n}{ending}").exists())
