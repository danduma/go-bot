"""Plays all chosen cases, several side by side, and keeps every result.

A measurement is a folder in runs/. It says what is measured (`plan.json`), and holds one file for
each run, so the runner continues after a stop, a crash or a restart of the computer where it was:

    host         the program that is measured
    results/     what counts, one file for each run
    attempts/    what does not count, with the reason: runs that were done again, and old wordings
    evidence/    what each run got and wrote, packed
    started/     runs under way. One that is left over counts as the most that it could have used
    models.jsonl every call to a real model, without its words; see attempts.py
    live/        the Hosts of the runs under way. A key is in them, so leftovers are deleted at once

Nothing that Kami does wrong gets another try. A run gets one only if Kami had written, saved and
called nothing at all in it: up to twice if the provider was overloaded or away, and when the
measurement goes on if the provider had refused the key. A run in which the plan of the model's
program was used up is no result either, and is done again when the measurement goes on. Nothing is ever deleted. Every attempt
stays, is told in the report, and its tokens count.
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
import time
from collections import Counter
from concurrent.futures import FIRST_COMPLETED, ThreadPoolExecutor, wait
from contextlib import contextmanager
from dataclasses import dataclass
from datetime import datetime
from pathlib import Path

from . import attempts, cases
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


def _programs(*names) -> str:
    return _digest("".join((Path(__file__).parent / f"{name}.py").read_text() for name in names))


def played_by() -> str:
    """The version of what a run goes through."""
    return _programs("cases", "checks", "cli", "door", "host", "play")


def scored_by() -> str:
    """The version of what turns a run into a score. All runs of a report have the same."""
    return _programs("cases", "judge", "report", "score", "stats")


def binary_of(path: Path) -> str:
    with open(path, "rb") as file:
        return hashlib.file_digest(file, "sha256").hexdigest()[:16]


def _write(path: Path, value):
    """Whole or not at all."""
    path.parent.mkdir(parents=True, exist_ok=True)
    fresh = path.with_suffix(".new")
    with open(fresh, "w") as file:
        file.write(json.dumps(value, ensure_ascii=False, indent=1))
        file.flush()
        os.fsync(file.fileno())
    os.replace(fresh, path)


def _read(path: Path) -> dict | None:
    """None if there is no such file, or none that anybody can read."""
    try:
        value = json.loads(path.read_text())
        return value if isinstance(value, dict) else None
    except (FileNotFoundError, ValueError):
        return None


def total(used: dict) -> int:
    return used.get("in", 0) + used.get("cached", 0) + used.get("out", 0)


class Measurement:
    """What is measured, and what is known so far."""

    def __init__(self, folder: Path, plan: dict):
        """`plan`: build, model (name, effort), cases (ids of pairs) and times (by account)."""
        self.folder = Path(folder)
        if not re.fullmatch(r"[a-z0-9][a-z0-9-]{0,39}", self.folder.name):
            raise Refused("the name of a measurement is made of small letters, digits and hyphens, 40 at most")
        if old := _read(self.folder / "plan.json"):
            if changed := [key for key in plan if old.get(key) != plan[key]]:
                raise Refused(f"{self.folder.name} was begun with another {' and another '.join(changed)}. A measurement stays the same to its end; choose another name")
        self.plan = plan
        self.jobs = _jobs(plan)

    @classmethod
    def open(cls, folder: Path) -> Measurement:
        plan = _read(Path(folder) / "plan.json")
        if not plan:
            raise Refused(f"there is no measurement {Path(folder).name}")
        return cls(folder, plan)

    @contextmanager
    def alone(self):
        """Two programs in one folder would not see each other's runs, calls and tokens."""
        self.folder.mkdir(parents=True, exist_ok=True)
        with open(self.folder / "lock", "w") as lock:
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError:
                raise Refused(f"another program works on {self.folder.name} already") from None
            yield

    @property
    def host(self) -> Path:
        return self.folder / "host"

    def begin(self, binary: Path):
        """Keeps the program to go on with, whatever happens to the files here meanwhile."""
        if not (self.folder / "plan.json").exists():
            self.folder.mkdir(parents=True, exist_ok=True)
            fresh = self.folder / "host.new"
            shutil.copy2(binary, fresh)
            os.replace(fresh, self.host)
            _write(self.folder / "plan.json", self.plan)
        self.check()

    def check(self):
        """At every start: is this still the program that the plan names?"""
        if not self.host.exists() or binary_of(self.host) != self.plan["build"]["binary"]:
            raise Refused(f"the program in {self.host} is not the one that {self.folder.name} was begun with")

    def _of(self, folder: str) -> dict[Path, dict | None]:
        return {path: _read(path) for path in sorted((self.folder / folder).glob("*.json"))}

    def result(self, job: Job) -> dict | None:
        """What `play` brought back. None if this was not run, or only with another wording of the case."""
        saved = _read(self.folder / "results" / f"{job.id}.json")
        return saved["seen"] if saved and saved["wording"] == job.wording else None

    def programs(self) -> int:
        """How many versions of the test programs have made the results."""
        return len({saved["programs"] for saved in self._of("results").values() if saved})

    def open_jobs(self) -> list[Job]:
        return [job for job in self.jobs if self.result(job) is None]

    def attempts(self, *why) -> list[dict]:
        """What does not count, by reason: outage, quota, sign-in, stopped, wording or unreadable."""
        return [saved for saved in self._of("attempts").values() if saved and (not why or saved["why"] in why)]

    def outdated(self) -> list[str]:
        """Runs whose result was made with another wording of the case, set aside or not yet."""
        wording = {job.id: job.wording for job in self.jobs}
        return [saved["job"] for saved in self._of("results").values() if saved and wording.get(saved["job"], saved["wording"]) != saved["wording"]] \
            + [saved["job"] for saved in self.attempts("wording")]

    def interrupted(self) -> int:
        """Runs that were under way when the runner was stopped."""
        return len(self.attempts("stopped")) + len(self._of("started"))

    def spent(self) -> int:
        """Tokens of all runs, also of those that do not count and of those whose end nobody saw."""
        used = 0
        for folder in ("results", "attempts", "started"):
            for saved in self._of(folder).values():
                # Of a file that cannot be read, nobody knows it.
                used += Limits().most if saved is None else saved["most"] if folder == "started" else total(saved["seen"]["tokens"])
        return used

    def set_aside(self):
        """Moves what does not count out of `results`: old wordings, and runs that never got to the model."""
        wording = {job.id: job.wording for job in self.jobs}
        for path, saved in self._of("results").items():
            if saved is None:
                nothing = {"steps": [], "broken": None, "tokens": {"in": Limits().most, "cached": 0, "out": 0, "guessed": Limits().most}, "seconds": 0}
                self.attempt({"job": path.stem, "wording": "", "why": "unreadable", "seen": nothing})
                path.unlink()
            elif saved["wording"] != wording.get(saved["job"], saved["wording"]):
                self._put_away(path, saved, "wording")
            elif (broken := saved["seen"]["broken"]) and broken["sign_in"] and not saved["seen"]["acted"]:
                self._put_away(path, saved, "sign-in")

    def _put_away(self, path: Path, saved: dict, why: str):
        kept = self.folder / "evidence" / saved["job"]
        if kept.exists():
            kept.rename(self.free("evidence", f"{saved['job']}~{why}", ""))
        self.attempt(saved | {"why": why})
        path.unlink()

    def attempt(self, saved: dict):
        _write(self.free("attempts", saved["job"], ".json"), saved)

    def free(self, folder: str, name: str, ending: str) -> Path:
        return next(path for n in range(1, 10_000) if not (path := self.folder / folder / f"{name}~{n}{ending}").exists())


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
    measurement may use together, however often it is continued: a run, and also each repeat of it,
    starts only if the most that it can use still fits.
    """

    def __init__(self, measurement: Measurement, make_model, *, side_by_side: int, limit: int, limits=Limits(), waits=WAITS, say=print):
        self.measurement, self.make_model = measurement, make_model
        self.side_by_side, self.limit, self.limits, self.waits, self.say = side_by_side, limit, limits, waits, say
        self.folder = measurement.folder
        self._dropped = False  # What is under way is not finished, so it is no result.
        self._writing = threading.Lock()

    def run(self) -> str:
        """Returns why it ended: "" if everything has been run."""
        self.measurement.check()
        shutil.rmtree(self.folder / "live", ignore_errors=True)
        self._take_up_what_was_left()
        self.measurement.set_aside()
        try:
            return self._work()
        finally:
            shutil.rmtree(self.folder / "live", ignore_errors=True)

    def _take_up_what_was_left(self):
        for path, left in self.measurement._of("started").items():
            most = (left or {}).get("most", self.limits.most)
            nothing = {"steps": [], "broken": None, "tokens": {"in": most, "cached": 0, "out": 0, "guessed": most}, "seconds": 0}
            self.measurement.attempt({"job": path.stem, "wording": (left or {}).get("wording", ""), "why": "stopped", "seen": nothing})
            path.unlink()

    def _work(self) -> str:
        waiting, running = self.measurement.open_jobs()[::-1], {}
        again: list[tuple[float, Job]] = []  # when, and which
        planned, spent = len(self.measurement.jobs), self.measurement.spent()
        self._repeats = Counter(each["job"] for each in self.measurement.attempts("outage"))
        self._allowed = max(5, planned // 20)
        reason, unserved, stopping = "", 0, False
        with ThreadPoolExecutor(self.side_by_side) as pool:
            while True:
                try:
                    while not reason and len(running) < self.side_by_side:
                        due = [each for each in again if each[0] <= time.monotonic()]
                        if not (due or waiting):
                            break
                        if spent + (len(running) + 1) * self.limits.most > self.limit:
                            if running:
                                break  # They will need less than the most, so another may fit when they are done.
                            reason = f"the limit of {self.limit:,} tokens: {spent:,} are used, and another run may need {self.limits.most:,}"
                            break
                        if due:
                            again.remove(due[0])
                        job = due[0][1] if due else waiting.pop()
                        running[pool.submit(self._one, job)] = job
                    if not running:
                        if reason or not again:
                            return reason
                        time.sleep(max(0.0, min(when for when, _ in again) - time.monotonic()))
                        continue
                    # What is due already waits for room, and not for time.
                    pause = min((when - time.monotonic() for when, _ in again if when > time.monotonic()), default=None)
                    done, _ = wait(running, timeout=pause and max(pause, 0.01), return_when=FIRST_COMPLETED)
                    for each in done:
                        job = running.pop(each)
                        seen, why = each.result()
                        spent += total(seen["tokens"])
                        if why:
                            if why == "quota":
                                reason = reason or f"the model can give no more answers for now: {seen['spent']}"
                            if why == "outage":
                                again.append((time.monotonic() + self.waits[min(self._repeats[job.id], len(self.waits)) - 1], job))
                            continue
                        left = planned - len(waiting) - len(running) - len(again)
                        self.say(f"{left:>5} of {planned}  {job.id}: {seen['broken']['text'][:150] if seen['broken'] else 'done'} ({seen['seconds']:.0f} s, {total(seen['tokens']):,} tokens)")
                        unserved = unserved + 1 if (seen["broken"] or {}).get("kind") == "failed" else 0
                        if unserved == IN_A_ROW and not reason:
                            reason = f"the model failed in {IN_A_ROW} runs in a row, the last time with: {seen['broken']['text'][:300]}"
                except KeyboardInterrupt:
                    if stopping:
                        self._drop()
                    else:
                        self.say("Stopping. The runs under way are finished first; press Ctrl-C again to drop them.")
                    reason, stopping = reason or STOPPED, True

    def _drop(self):
        self._dropped = True
        for host in list(hosts._open):
            if host.folder.is_relative_to((self.folder / "live").resolve()):
                try:
                    host.halt()
                except Exception:
                    pass  # Its own thread ends it.

    def _one(self, job: Job) -> tuple[dict, str]:
        """One attempt: what it brought back, and why it does not count, if it does not."""
        started = self.folder / "started" / f"{job.id}.json"
        _write(started, {"job": job.id, "wording": job.wording, "most": self.limits.most})
        model = self.make_model(job)
        model.where |= {"file": self.folder / attempts.FILE, "run": job.id, "case": job.case.id}
        live = self.folder / "live" / _digest(job.id)[:8]  # Short: the folder of a Host has a limited length.
        try:
            seen = play(job.pair, job.case, job.account, model, live, binary=self.measurement.host, limits=self.limits)
        finally:
            model.close()
        with self._writing:
            if model.spent:  # Whatever Kami had done until then, it did not get to finish.
                seen["spent"] = model.spent
            why = "stopped" if self._dropped else "quota" if model.spent else "outage" if self._may_try_again(job, seen) else ""
            saved = {"job": job.id, "wording": job.wording, "programs": played_by(), "at": f"{datetime.now():%Y-%m-%d %H:%M}", "seen": seen}
            kept = live.with_name(live.name + ".kept")
            if kept.exists():
                target = self.measurement.free("evidence", f"{job.id}~{why}", "") if why else self.folder / "evidence" / job.id
                target.parent.mkdir(exist_ok=True)
                if target.exists():  # Of a run whose result was never written.
                    target.rename(self.measurement.free("evidence", f"{job.id}~stopped", ""))
                kept.rename(target)
            if why:
                self.measurement.attempt(saved | {"why": why})
            else:
                _write(self.folder / "results" / f"{job.id}.json", saved)
            started.unlink()
        return seen, why

    def _may_try_again(self, job, seen) -> bool:
        """After an outage, if Kami had done nothing at all. Whatever it did could be what went wrong."""
        if not (seen["broken"] or {}).get("outage") or seen["acted"]:
            return False
        if self._repeats[job.id] >= REPEATS or self._repeats.total() >= self._allowed:
            return False
        self._repeats[job.id] += 1
        return True
