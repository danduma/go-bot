"""Lives through one written case on a real Host, and brings back what there was to see.

`play` never raises for something that Kami or its model did: a crash, a time limit or a refused
request is in what it returns (`broken`), so that a run cannot get lost on the way to the score.
It does not judge anything; that is score.py.

What Kami has been used for before the case is written into the Host first: its memory, chats and
mail. A topic is an ordinary chat of the same name in a build that has no topics.
"""

from __future__ import annotations

import gzip
import json
import os
import re
import shutil
import signal
import threading
import time
from dataclasses import dataclass
from datetime import datetime, timedelta
from pathlib import Path
from zoneinfo import ZoneInfo

from . import cases
from .checks import Spoiled
from .host import Custom, Host, HostError, Unsupported, written

# How long Kami has to tell the owner about a mail. The tightest case leaves a little more.
TELLING = timedelta(hours=2)
SOON = timedelta(minutes=1)  # between setting up and what is tested

# What a build must offer. `memory-baseline` and everything after it does.
ROUTES = ("chats", "clock", "context", "failures", "idle", "items")

# About four characters make one token. Only for what the provider's own count does not cover.
CHARACTERS = 4
FEWEST = 3  # For a limit, the count must not come out too low.
ANSWER = 500


@dataclass(frozen=True)
class Limits:
    patience: float = 600.0  # real seconds for a turn, or for the two hours after a mail
    tokens: int = 400_000  # of one run; one that needs more goes round in circles

    @property
    def most(self) -> int:
        """What a run can use before it is stopped: also the request under way and the last answers."""
        return self.tokens * 5 // 4


class _Watch(threading.Thread):
    """Kills a Host whose requests outgrow the limit, so that no run can use up everybody's tokens."""

    def __init__(self, host: Host, tokens: int):
        super().__init__(daemon=True)
        self.host, self.tokens = host, tokens
        self.over = False
        self._done = threading.Event()
        self.start()

    def run(self):
        record = self.host.state / "requests.jsonl"
        while not self._done.wait(0.3):
            if record.exists() and record.stat().st_size / FEWEST > self.tokens:
                self.over = True
                process = self.host.process
                if process and process.poll() is None:
                    os.killpg(process.pid, signal.SIGKILL)  # Not `halt`, which lets a turn go on for a while.
                return

    def stop(self):
        self._done.set()
        self.join()


def play(pair, case, account: str, model, folder: Path, *, binary=None, limits=Limits()) -> dict:
    """One run. `folder` is where the Host lives meanwhile; it is gone afterwards, because the key
    is in it. What is worth keeping goes to `folder` with .kept at its end."""
    kept = folder.with_name(folder.name + ".kept")
    for old in (folder, kept):
        shutil.rmtree(old, ignore_errors=True)
    seen = {"steps": [], "broken": None, "sealed": False, "tokens": {}, "seconds": 0.0}
    began, watch, died = time.monotonic(), None, False
    host = None
    try:
        life = _Life(pair, case, account)
        with Host.start(life.begins, model, main=life.lines_in("main"), zone=case.owner.timezone, folder=folder, binary=binary) as host:
            watch = _Watch(host, limits.tokens)
            try:
                life.settle(host)
                for name, step in case.named_steps:
                    seen["steps"].append(life.step(name, step, limits.patience))
            except Exception:
                died = host.process is not None and host.process.poll() is not None
                raise
    except Exception as error:
        seen["broken"] = _broken(error, died, watch is not None and watch.over)
    finally:
        if watch:
            watch.stop()
        if host and (host.state / "conditions.json").exists():
            seen["sealed"] = host.conditions()["sealed"]
            seen["tokens"] = tokens(host)
            _keep(host, kept, model.key)
        shutil.rmtree(folder, ignore_errors=True)
    if not seen["broken"] and not seen["sealed"]:
        seen["broken"] = {"kind": "unsealed", "text": "the run could reach more than its model", "outage": False}
    seen["seconds"] = round(time.monotonic() - began, 1)
    return seen


class _Life:
    """The case on its way through one Host."""

    def __init__(self, pair, case, account):
        self.pair, self.case, self.account = pair, case, account
        self.zone = ZoneInfo(case.owner.timezone)
        self.address = f"{cases.slug(case.owner.name)}@owner.example"
        first = case.now.at
        past = [line.at for chat in case.chats for line in chat.lines] + [m.at for m in case.mail if m.at < first]
        self.begins = self.moment(max([first - SOON, *past]))
        self.chats: dict[str, str] = {}  # place: chat

    def moment(self, at: datetime) -> datetime:
        return at.replace(tzinfo=self.zone)

    def lines_in(self, place: str):
        lines = [line for chat in self.case.chats if chat.place == place for line in chat.lines]
        return [(line.who, self.moment(line.at), line.text) for line in sorted(lines, key=lambda line: line.at)]

    def settle(self, host: Host):
        self.host = host
        if not host.can(*ROUTES):
            raise Unsupported(f"this build cannot be measured: of {', '.join(ROUTES)} it has only {', '.join(host.info()['routes'])}")
        remember(host, cases.old_files(cases.in_account(self.pair, self.case, self.account)))
        if self.case.mail:
            host.add_items(self.address)  # Connected before anything arrives, in every case.
            self._deliver(lambda m: self.moment(m.at) <= self.begins)
        self.chats["main"] = host.main
        for place in dict.fromkeys(chat.place for chat in self.case.chats):
            if place == "main":
                continue
            self.chats[place] = host.write_chat(self.lines_in(place), title="" if place == "side" else place)

    def _deliver(self, wanted):
        letters = [{"id": m.id, "at": self.moment(m.at), "from": m.sender, "to": m.to, "subject": m.subject, "text": m.text}
                   for m in self.case.mail if wanted(m)]
        if letters:
            self.host.add_items(self.address, mail=letters)

    def _chat(self, place: str) -> str:
        if place == "side" or place not in self.chats:
            chat = self.host.new_chat()
            if place != "side":
                self.host.call("PUT", f"/v1/sessions/{chat}/title", {"title": place})
            self.chats[place] = chat
        return self.chats[place]

    def step(self, name, step, patience) -> dict:
        host, at = self.host, self.moment(step.at)
        chat = host.main if step.mail else self._chat(step.place)
        if step.mail:
            if host.now < at - SOON:
                host.move(at - SOON, within=patience)
            host.background(True)  # It looks round once now, as it has before on any real day.
            host.idle(patience)
        elif host.now < at:
            host.move(at, within=patience)
        before, asked, lines, began = memory(host), len(host.requests()), len(host.journal(chat)), time.monotonic()
        if step.mail:
            self._arrive(name, step, at, patience)
        else:
            self._say(name, step, chat, patience)
        events = host.journal(chat)[lines:]
        after = memory(host)
        requests = [r for r in host.requests()[asked:] if r["purpose"] != "title"]
        told = [cases.plain(text) for r in requests for text in given(r["body"])]
        text = "\n".join(told)
        return {
            "name": name,
            "reply": "\n\n".join(filter(None, [_buttons("\n\n".join(written(events))), *_questions(events)])),
            "made": _made(events),
            "told_after_minutes": _minutes(events, at) if step.mail else None,
            "memory_before": before,
            "memory_after": after,
            # Which facts, and which entries of its memory, the model got in this step.
            "shown": [f.id for f in self.case.facts if any(cases.find(text, m) for m in f.markers)],
            "entries_shown": [e for e in dict.fromkeys(before + after) if cases.plain(e) in text],
            "seconds": round(time.monotonic() - began, 1),
            "requests": len(requests),
        }

    def _say(self, name, step, chat, patience):
        host = self.host
        if self.account == "handed":
            if text := cases.handed_text(self.case, step, cases.right_facts(self.pair, self.case, name)):
                host.hand(chat, text)
        host.send(chat, step.says)
        state = host.idle(patience)
        for _ in range(3):  # An owner who has to agree more often gives up.
            if not (step.approve and state.questions):
                break
            for question in state.questions:
                host.answer(question, {part["id"]: _agree(part) for part in question["questions"]})
            state = host.idle(patience)

    def _arrive(self, name, step, at, patience):
        host = self.host
        if host.now < at:
            host.move(at, within=patience)
        self._deliver(lambda m: self.moment(m.at) == at)
        if self.account == "handed":
            # A text for the next turn of a chat does not reach the background Agent, and nothing
            # wakes it for a mail. So the facts go into its memory, and it is asked to look.
            facts = [f for f in cases.right_facts(self.pair, self.case, name)]
            remember(host, _with(memory_files(host), facts))
            host.call("POST", "/v1/board/refresh")
            host.idle(patience)
        host.move(at + TELLING, within=patience)
        host.background(False)
        host.idle(patience)


def _with(files: dict[str, str], facts) -> dict[str, str]:
    for f in facts:
        name = cases.old_file(f.note) if f.note else "MEMORY.md"
        if f.text not in files[name]:
            files[name] = cases.SEPARATOR.join(filter(None, [files[name], f.text]))
    return files


def _agree(part) -> str | Custom:
    """The option of somebody who has asked for this. The first one, unless it refuses."""
    refusal = re.compile(r"^(no|don'?t|cancel|keep|stop|not|never|leave)\b", re.I)
    labels = [option["label"] for option in part.get("options") or []]
    return next((label for label in labels if not refusal.match(label)), Custom("Yes, do it."))


# ---- Kami's memory, in the format of the build

def _memory_folder(host: Host) -> Path:
    form = host.info()["formats"]["memory"]
    if form != "two files":
        raise Unsupported(f'this Host keeps its memory as "{form}", which play.py cannot fill or read yet')
    return host.data / ".dsh" / "memories"


def memory_files(host: Host) -> dict[str, str]:
    folder = _memory_folder(host)
    return {name: path.read_text() if (path := folder / name).exists() else "" for name in cases.OLD_LIMITS}


def remember(host: Host, files: dict[str, str]):
    folder = _memory_folder(host)
    folder.mkdir(mode=0o700, parents=True, exist_ok=True)
    for name, text in files.items():
        if len(text) > cases.OLD_LIMITS[name]:
            raise ValueError(f"{name} holds {cases.OLD_LIMITS[name]} characters, not {len(text)}")
        (folder / name).write_text(text)  # The Host reads it again for every request.


def memory(host: Host) -> list[str]:
    """Its entries."""
    return [entry for text in memory_files(host).values() for entry in text.strip().split(cases.SEPARATOR) if entry.strip()]


# ---- what the model got, and what came of it

def given(body: dict):
    """The texts of a request that differ from Host to Host: not the instructions and tools."""
    for item in (body.get("input") or []) + (body.get("messages") or []):
        if item.get("role") not in ("system", "developer"):
            yield from _texts({k: v for k, v in item.items() if k not in ("type", "role", "id", "call_id")})


def _texts(value):
    if isinstance(value, str):
        yield value
        if value[:1] in "{[":  # Arguments and results are JSON in a text, where é may be \\u00e9.
            try:
                yield from _texts(json.loads(value))
            except ValueError:
                pass
    elif isinstance(value, (dict, list)):
        for each in value.values() if isinstance(value, dict) else value:
            yield from _texts(each)


def _buttons(text: str) -> str:
    """The app shows these lines as buttons under the message."""
    return re.sub(r"```replies\n(.*?)```", lambda m: "[Buttons: " + " | ".join(m[1].strip().splitlines()) + "]", text, flags=re.S).strip()


def _tool_calls(events):
    for event in events:
        if event.get("type") == "tool/call":
            try:
                yield event["data"]["name"], json.loads(event["data"]["arguments"] or "{}")
            except ValueError:
                continue  # Kami could not read it either.


def _questions(events) -> list[str]:
    """What Kami asked on a card. The owner reads it like the rest of the answer."""
    found = []
    for name, arguments in _tool_calls(events):
        if name == "ask_user_question":
            for part in arguments.get("questions") or []:
                options = " | ".join(o.get("label", "") for o in part.get("options") or [])
                found.append(part.get("question", "") + (f" [Buttons: {options}]" if options else ""))
    return found


_MAKES = {"writefile": ("path", "content"), "editfile": ("path", "new_string"), "connected_api": ("url", "body"), "channels": ("operation", "message")}


def _made(events) -> list[dict]:
    """Texts that Kami put somewhere else than into the chat: files, and what it tried to send."""
    found = []
    for name, arguments in _tool_calls(events):
        if name in _MAKES:
            what, text = (arguments.get(key) for key in _MAKES[name])
            if text:
                found.append({"what": f"{name} {what or ''}".strip(), "text": text if isinstance(text, str) else json.dumps(text, ensure_ascii=False)})
    return found


def _minutes(events, at) -> float | None:
    times = [e["time"] / 1000 for e in events if written([e])]
    return round((min(times) - at.timestamp()) / 60, 1) if times else None


def tokens(host: Host) -> dict:
    """What the run used. The provider's own numbers, where Kami keeps them, and a guess for the rest."""
    used = {"in": 0, "cached": 0, "out": 0, "guessed": 0}
    counted = 0
    for path in (host.data / ".dsh" / "sessions").glob("*/*/session.v4.jsonl"):
        for line in path.read_text().splitlines():
            usage = (json.loads(line).get("data") or {}).get("usage") if '"usage"' in line else None
            if usage and usage.get("inputTokens", 0) + usage.get("cacheReadTokens", 0) + usage.get("cacheWriteTokens", 0):
                counted += 1
                used["in"] += usage.get("inputTokens", 0) + usage.get("cacheWriteTokens", 0)
                used["cached"] += usage.get("cacheReadTokens", 0)
                used["out"] += usage.get("outputTokens", 0)
    requests = host.requests() if (host.state / "requests.jsonl").exists() else []
    # Titles, summaries and failed attempts leave no count. Each is taken to be of average size.
    if missing := max(0, len(requests) - counted):
        size = sum(len(json.dumps(r["body"], ensure_ascii=False)) for r in requests) / CHARACTERS / len(requests)
        used["in"] += round(missing * size)
        used["out"] += missing * ANSWER
        used["guessed"] = round(missing * (size + ANSWER))
    return used


def _keep(host: Host, kept: Path, key: str):
    """The evidence, without the rest of the Host's folder and without the key, wherever it may be."""
    kept.mkdir(parents=True)
    sources = {"requests.jsonl": host.state / "requests.jsonl", "conditions.json": host.state / "conditions.json", "host.log": host.folder / "log"}
    for path in (host.data / ".dsh" / "sessions").glob("*/*/session.v4.jsonl"):
        sources[f"chat-{path.parent.name}.jsonl"] = path
    for name, path in sources.items():
        if path.exists():
            with open(path, "rb") as source, gzip.open(kept / f"{name}.gz", "wb", compresslevel=6) as target:
                target.writelines(line.replace(key.encode(), b"[key]") for line in source)


# ---- when it did not work

def _broken(error: BaseException, died: bool, over: bool) -> dict:
    """What went wrong, in a few words. Only the message of an error is kept, never its details:
    those of Spoiled can be private."""
    errors = list(_flat(error))
    text = "; ".join(dict.fromkeys(filter(None, [str(e) or type(e).__name__ for e in errors] + [n for e in errors for n in getattr(e, "__notes__", ())])))
    kind = "program"  # Something that nobody has thought of is a fault of these programs.
    if any(isinstance(e, Spoiled) for e in errors):
        kind, text = "spoiled", next(str(e) for e in errors if isinstance(e, Spoiled))
    elif over:
        kind = "too much"
    elif died:
        kind = "crash"
    elif any(isinstance(e, HostError) and e.status == 504 or isinstance(e, TimeoutError) for e in errors):
        kind = "timeout"
    elif any(isinstance(e, HostError) for e in errors):
        kind = "failed" if all(e.status == 502 for e in errors if isinstance(e, HostError)) else "refused"
    elif any(isinstance(e, (ConnectionError, RuntimeError)) for e in errors):
        kind = "crash"
    return {"kind": kind, "text": text[:2000], "outage": kind == "failed" and only_an_outage(text)}


def _flat(error):
    if isinstance(error, BaseExceptionGroup):
        for each in error.exceptions:
            yield from _flat(each)
    else:
        yield error


_ITEM = re.compile(r"(?:^|; )(?=\d{4}-\d\d-\d\dT[\d:]+Z: )|; (?=background work has stopped)")
_FOLLOWS = re.compile(r"background work (failed|has stopped): background_turn_failed\.?$")


def only_an_outage(text: str) -> bool:
    """Whether the provider was overloaded or away (502, 503), and nothing else went wrong.

    A Host has tried five times by then. Every failure it names must be this one, or the end of
    background work that comes from it. Anything else may be Kami's own, and is no reason for
    another try: also a refusal, a limit on use, and an answer that never came.
    """
    items = [item.strip() for item in _ITEM.split(re.sub(r"(^|; )(502: |The Host had failed before: )", r"\1", text)) if item and item.strip()]
    outages = [re.search(r" failed: AI_UPSTREAM_OVERLOADED\b", item) for item in items]
    return any(outages) and all(o or _FOLLOWS.search(item) for o, item in zip(outages, items))
