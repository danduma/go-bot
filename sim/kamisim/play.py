"""Lives through one written case on a real Host, and brings back what there was to see.

`play` never raises for something that Kami or its model did: a crash, a time limit or a refused
request is in what it returns (`broken`), with everything that was to be seen until then, so that neither a
run nor what Kami did in it can get lost on the way to the score. It does not judge anything; that
is score.py.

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
LONGEST = 128_000  # An answer under way. Nobody can count it before it is there.


@dataclass(frozen=True)
class Limits:
    patience: float = 600.0  # real seconds for a turn, or for the two hours after a mail
    tokens: int = 400_000  # of one run; one that needs more goes round in circles

    @property
    def most(self) -> int:
        """What a run can use before it is stopped: also the request under way and its answer."""
        return self.tokens * 5 // 4 + LONGEST


class _Watch(threading.Thread):
    """Kills a Host that has used more than the limit, so that no run can use up everybody's tokens."""

    def __init__(self, host: Host, tokens: int):
        super().__init__(daemon=True)
        self.host, self.tokens = host, tokens
        self.over = False
        self._read: dict[Path, int] = {}  # how much of each journal
        self._written = 0
        self._done = threading.Event()
        self.start()

    def run(self):
        while not self._done.wait(0.3):
            if self._used() > self.tokens:
                self.over = True
                process = self.host.process
                if process and process.poll() is None:
                    os.killpg(process.pid, signal.SIGKILL)  # Not `halt`, which lets a turn go on for a while.
                return

    def _used(self) -> float:
        """What went to the model, from its size, and what the model wrote and thought, as it was counted."""
        record = self.host.state / "requests.jsonl"
        for path in _journals(self.host):
            with open(path, "rb") as file:
                file.seek(self._read.get(path, 0))
                new = file.read().rpartition(b"\n")
            self._read[path] = self._read.get(path, 0) + len(new[0]) + len(new[1])
            self._written += sum(usage.get("outputTokens", 0) for usage in _usages(new[0].decode(errors="replace")))
        return (record.stat().st_size / FEWEST if record.exists() else 0) + self._written

    def stop(self):
        self._done.set()
        self.join()


def play(pair, case, account: str, model, folder: Path, *, binary=None, limits=Limits()) -> dict:
    """One run. `folder` is where the Host lives meanwhile; it is gone afterwards, because the key
    is in it. What is worth keeping goes to `folder` with .kept at its end."""
    kept = folder.with_name(folder.name + ".kept")
    for old in (folder, kept):
        shutil.rmtree(old, ignore_errors=True)
    seen = {"steps": [], "broken": None, "sealed": False, "acted": True, "tokens": {}, "seconds": 0.0}
    began, watch, died = time.monotonic(), None, False
    host = life = None
    try:
        life = _Life(pair, case, account)
        with Host.start(life.begins, model, main=life.lines_in("main"), zone=case.owner.timezone, folder=folder, binary=binary) as host:
            watch = _Watch(host, limits.tokens)
            try:
                life.settle(host)
                for name, step in case.named_steps:
                    life.step(name, step, limits.patience)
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
            seen["steps"], seen["acted"] = life.steps, life.acted()
            _keep(host, kept, model.key)
        shutil.rmtree(folder, ignore_errors=True)
    if not seen["broken"] and not seen["sealed"]:
        seen["broken"] = {"kind": "unsealed", "text": "the run could reach more than its model", "outage": False, "sign_in": False}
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
        self.host: Host | None = None
        self.steps: list[dict] = []
        self.memory: TwoFiles | Notes | None = None
        self._before = None  # What was written down before Kami had anything to do.

    def moment(self, at: datetime) -> datetime:
        return at.replace(tzinfo=self.zone)

    def lines_in(self, place: str):
        lines = [line for chat in self.case.chats if chat.place == place for line in chat.lines]
        return [(line.who, self.moment(line.at), line.text) for line in sorted(lines, key=lambda line: line.at)]

    def settle(self, host: Host):
        self.host = host
        if not host.can(*ROUTES):
            raise Unsupported(f"this build cannot be measured: of {', '.join(ROUTES)} it has only {', '.join(host.info()['routes'])}")
        self.memory = _memory(host)
        self.memory.fill(cases.in_account(self.pair, self.case, self.account))
        if self.case.mail:
            host.add_items(self.address)  # Connected before anything arrives, in every case.
            self._deliver(lambda m: self.moment(m.at) <= self.begins)
        self.chats["main"] = host.main
        for place in dict.fromkeys(chat.place for chat in self.case.chats):
            if place == "main":
                continue
            self.chats[place] = host.write_chat(self.lines_in(place), title="" if place == "side" else place)
        self._before = {path: len(_lines(path)) for path in _journals(host)}, self.memory.entries()

    def acted(self) -> bool:
        """Whether Kami has written, called or saved anything at all. If in doubt, it has."""
        if not self._before:
            return self.host is not None
        lines, remembered = self._before
        new = [event for path in _journals(self.host) for event in _lines(path)[lines.get(path, 0):]]
        return bool(written(new)) or any(event.get("type") == "tool/call" for event in new) or self.memory.entries() != remembered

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

    def step(self, name, step, patience):
        """Adds what there was to see to `steps`, also if it breaks off."""
        host, at = self.host, self.moment(step.at)
        host.model.where["turn"] = name
        chat = host.main if step.mail else self._chat(step.place)
        if not step.mail and host.now < at:
            host.move(at, within=patience)
        seen = {"name": name, "finished": False, "before": self.memory.entries(), "chat": chat, "at": at, "mail": bool(step.mail),
                "lines": len(self._journal(chat)), "asked": len(self._requests()), "began": time.monotonic()}
        seen["arrived"] = seen["lines"]
        try:
            if step.mail:
                self._arrive(name, step, at, patience, seen)
            else:
                self._say(name, step, chat, patience)
            seen["finished"] = True
        finally:
            self.steps.append(self._seen(seen))

    def _journal(self, chat) -> list[dict]:
        return next((_lines(path) for path in _journals(self.host) if path.parent.name == chat), [])

    def _requests(self) -> list[dict]:
        return _lines(self.host.state / "requests.jsonl")

    def _seen(self, seen: dict) -> dict:
        """From the files alone, because the Host may be dead."""
        events = self._journal(seen["chat"])
        arrived = len(events) if seen["arrived"] is None else seen["arrived"]
        early, events = events[seen["lines"]:arrived], events[arrived:]
        after = self.memory.entries()
        requests = [r for r in self._requests()[seen["asked"]:] if r["purpose"] != "title"]
        # Choosing notes reads the whole index; only what is chosen enters the conversation.
        text = "\n".join(cases.plain(text) for r in requests if r["purpose"] != "recall" for text in _received(r))
        return {
            "name": seen["name"],
            "finished": seen["finished"],
            "early": _text(early),  # What Kami wrote before the mail had come.
            "reply": _text(events),
            "made": _made(early + events),
            "told_after_minutes": _minutes(events, seen["at"]) if seen["mail"] else None,
            "memory_before": seen["before"],
            "memory_after": after,
            # Which facts, and which entries of its memory, the model got in this step.
            "shown": [f.id for f in self.case.facts if any(cases.find(text, m) for m in f.markers)],
            "entries_shown": [e for e in dict.fromkeys(seen["before"] + after) if cases.plain(e) in text],
            "seconds": round(time.monotonic() - seen["began"], 1),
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
            cards = host.approvals() if step.approve else []
            if not (step.approve and (state.questions or cards)):
                break
            for question in state.questions:
                host.answer(question, {part["id"]: _agree(part) for part in question["questions"]})
            for card in cards:
                host.decide(card, within=patience)
            state = host.idle(patience)

    def _arrive(self, name, step, at, patience, seen):
        host = self.host
        seen["arrived"] = None  # Until then, all that Kami writes is early.
        if host.now < at - SOON:
            host.move(at - SOON, within=patience)
        host.background(True)  # It looks round once now, as it has before on any real day.
        host.idle(patience)
        if host.now < at:
            host.move(at, within=patience)
        seen["arrived"], seen["asked"] = len(self._journal(seen["chat"])), len(self._requests())
        self._deliver(lambda m: self.moment(m.at) == at)
        if self.account == "handed":
            # A text for the next turn of a chat does not reach the background Agent, and nothing
            # wakes it for a mail. So the facts go into its memory, and it is asked to look.
            facts = [f for f in cases.right_facts(self.pair, self.case, name)]
            self.memory.add(self.case, facts)
            host.call("POST", "/v1/board/refresh")
            host.idle(patience)
        host.move(at + TELLING, within=patience)
        host.background(False)
        host.idle(patience)


def _agree(part) -> str | Custom:
    """The option of somebody who has asked for this. The first one, unless it refuses."""
    refusal = re.compile(r"^(no|don'?t|cancel|keep|stop|not|never|leave)\b", re.I)
    labels = [option["label"] for option in part.get("options") or []]
    return next((label for label in labels if not refusal.match(label)), Custom("Yes, do it."))


# ---- Kami's memory, in the format of the build

class TwoFiles:
    """USER.md and MEMORY.md, as in `memory-baseline`."""

    def __init__(self, data: Path):
        self.folder = data / ".dsh" / "memories"

    def fill(self, case):
        self._write(cases.old_files(case))

    def add(self, case, facts):
        files = self._files()
        for f in facts:
            name = cases.old_file(f.note) if f.note else "MEMORY.md"
            if f.text not in files[name]:
                files[name] = cases.SEPARATOR.join(filter(None, [files[name], f.text]))
        self._write(files)

    def entries(self) -> list[str]:
        return [entry for text in self._files().values() for entry in text.strip().split(cases.SEPARATOR) if entry.strip()]

    def _files(self) -> dict[str, str]:
        return {name: path.read_text() if (path := self.folder / name).exists() else "" for name in cases.OLD_LIMITS}

    def _write(self, files: dict[str, str]):
        self.folder.mkdir(mode=0o700, parents=True, exist_ok=True)
        for name, text in files.items():
            if len(text) > cases.OLD_LIMITS[name]:
                raise ValueError(f"{name} holds {cases.OLD_LIMITS[name]} characters, not {len(text)}")
            (self.folder / name).write_text(text)  # The Host reads it again for every request.


class Notes:
    """The memory folder. An entry is a paragraph of a note."""

    def __init__(self, data: Path):
        self.folder = data / "memory"

    def fill(self, case):
        for name, text in cases.notes(case).items():
            self._write(name, text)

    def add(self, case, facts):
        for f in facts:
            name = f.note or "topics/other/handed.md"
            path = self.folder / name
            if not path.exists():
                self._write(name, cases.note(name, [f], case) if f.said else f"# {f.title or name}\n\n{f.text}\n")
            elif f.text not in (there := path.read_text()):
                self._write(name, f"{there.rstrip()}\n\n{f.text}\n")

    def entries(self) -> list[str]:
        found = []
        for path in sorted(self.folder.rglob("*.md")):
            if path.name not in ("index.md", "log.md", "AGENTS.md", "CLAUDE.md"):
                body = re.sub(r"\A---\n.*?^---\n", "", path.read_text(), flags=re.S | re.M)
                found += [part.strip() for part in body.split("\n\n") if part.strip() and not part.strip().startswith("# ")]
        return found

    def _write(self, name: str, text: str):
        """At once, like an editor, because the Host may be reading."""
        path = self.folder / name
        path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        new = path.with_name(f".{path.name}.new")
        new.write_text(text)
        new.replace(path)


def _memory(host: Host) -> TwoFiles | Notes:
    form = host.info()["formats"]["memory"]
    if form not in (formats := {"two files": TwoFiles, "notes": Notes}):
        raise Unsupported(f'this Host keeps its memory as "{form}", which play.py cannot fill or read yet')
    return formats[form](host.data)


# ---- what a Host has written down

def _journals(host: Host) -> list[Path]:
    return sorted((host.data / ".dsh" / "sessions").glob("*/*/session.v4.jsonl"))


def _lines(path: Path) -> list[dict]:
    """The last line of a Host that was killed may be cut off."""
    found = []
    for line in path.read_text(errors="replace").splitlines() if path.exists() else []:
        try:
            found.append(json.loads(line))
        except ValueError:
            continue
    return found


def _usages(lines: str):
    for line in lines.splitlines():
        if '"usage"' in line:
            try:
                usage = (json.loads(line).get("data") or {}).get("usage")
            except ValueError:
                continue
            if usage:
                yield usage


# ---- what the model got, and what came of it

def given(body: dict):
    """The texts of a request that differ from Host to Host: not the instructions and tools."""
    for item in (body.get("input") or []) + (body.get("messages") or []):
        if item.get("role") not in ("system", "developer"):
            yield from _texts({k: v for k, v in item.items() if k not in ("type", "role", "id", "call_id")})


def _received(request: dict):
    """What `given` finds. An agent gets its notes in its instructions, so there they count too."""
    if request["purpose"] == "worker":
        yield request["body"].get("instructions") or ""
    yield from given(request["body"])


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


def _text(events) -> str:
    """What the owner reads."""
    return "\n\n".join(filter(None, [_buttons("\n\n".join(written(events))), *_questions(events)]))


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
    for path in _journals(host):
        for usage in _usages(path.read_text(errors="replace")):
            # Also an answer whose request was not counted has been paid.
            used["out"] += usage.get("outputTokens", 0)
            if usage.get("inputTokens", 0) + usage.get("cacheReadTokens", 0) + usage.get("cacheWriteTokens", 0):
                counted += 1
                used["in"] += usage.get("inputTokens", 0) + usage.get("cacheWriteTokens", 0)
                used["cached"] += usage.get("cacheReadTokens", 0)
    requests = _lines(host.state / "requests.jsonl")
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
    for path in _journals(host):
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
    return {"kind": kind, "text": text[:2000], "outage": kind == "failed" and _only(OUTAGE, text), "sign_in": kind == "failed" and _only(SIGN_IN, text)}


def _flat(error):
    if isinstance(error, BaseExceptionGroup):
        for each in error.exceptions:
            yield from _flat(each)
    else:
        yield error


_ITEM = re.compile(r"(?:^|; )(?=\d{4}-\d\d-\d\dT[\d:]+Z: )|; (?=background work has stopped)")
_FOLLOWS = re.compile(r"background work (failed|has stopped): background_turn_failed\.?$")


OUTAGE = r" failed: AI_UPSTREAM_OVERLOADED\b"  # 502 or 503
SIGN_IN = r" failed: AI_(AUTHENTICATION_FAILED|PERMISSION_DENIED)\b"  # 401 or 403: the key is wrong


def _only(reason: str, text: str) -> bool:
    """Whether this is all that went wrong.

    A Host has tried an outage five times by then. Every failure it names must be this one, or the
    end of background work that comes from it. Anything else may be Kami's own, and is no reason
    for another try: also a limit on use, and an answer that never came.
    """
    items = [item.strip() for item in _ITEM.split(re.sub(r"(^|; )(502: |The Host had failed before: )", r"\1", text)) if item and item.strip()]
    found = [re.search(reason, item) for item in items]
    return any(found) and all(one or _FOLLOWS.search(item) for one, item in zip(found, items))
