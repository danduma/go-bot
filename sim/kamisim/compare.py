"""Kami, Muse and the dot on the same days.

    python -m kamisim.private prepare                   # the saved mail and calendar
    python -m kamisim.private chats                     # what Muse and the dot wrote
    python -m kamisim.compare prepare                   # events, and what the owner will say to Kami
    python -m kamisim.compare run today --place muse --times 5 --cli claude:claude-opus-5-6
    python -m kamisim.compare judge today --judge-calls 100
    python -m kamisim.compare mark                      # the owner says what they wanted to hear about
    python -m kamisim.compare report today

`run` says what it would do. With `--go` it does it, and after a stop the same command goes on
where it was. It plays only a tagged Kami, `memory-baseline` if no other tag is given, so that a
result always says which Kami it is from.

In a free run Kami takes the place of one of the two, with an empty memory, and lives through its
days. With `--moments` it instead gets the real conversation up to each message of the owner, and
writes only the next answer.

Everything here is private and stays in ~/kami-sim-private/compare. Two files there are for the
owner to correct, and are never overwritten: `script-*.json`, what is said to Kami in a free run,
and `corrections.json`, which message is about which event. `judge` gives messages and mails to
`claude` or `codex`; nothing else does, apart from Kami's own model, which is one of them too. Both
use the owner's subscriptions, and never a key or paid credits (cli.py).
"""

from __future__ import annotations

import argparse
import contextlib
import fcntl
import html
import http.server
import json
import math
import os
import random
import re
import secrets
import subprocess
import sys
import time
import webbrowser
from collections import Counter, defaultdict
from dataclasses import asdict, dataclass, replace
from datetime import date, datetime, timedelta, timezone
from functools import cached_property
from pathlib import Path
from statistics import fmean, median
from zoneinfo import ZoneInfo

from . import attempts, checks, cli, judge, play, private
from .__main__ import PATIENCE, build_commit, one_model
from .cases import plain
from .host import REPOSITORY, Custom, Host, HostError, Inbox
from .private import Message, chat, exchanges, opened, put
from .report import comparison
from .run import Refused, binary_of

TAG = "memory-baseline"
PLACES = {"dot": (date(2026, 12, 1), date(2026, 12, 24)), "muse": (date(2026, 12, 9), date(2026, 12, 23))}  # both days are in it
SILENT = 50  # events on the owner's page that nobody raised
SOON = {"now": timedelta(hours=1), "today": timedelta(hours=24), "later": None}  # how soon the owner wanted to know
MISSED = 5  # needless messages that weigh as much as a missed one


def window(place: str, zone: str) -> tuple[datetime, datetime]:
    first, last = (datetime(d.year, d.month, d.day, tzinfo=ZoneInfo(zone)) for d in PLACES[place])
    return first.astimezone(timezone.utc), (last + timedelta(days=1)).astimezone(timezone.utc)


# ---- what happened

@dataclass(frozen=True)
class Event:
    id: str
    kind: str  # mail, meeting, change or cancellation
    at: datetime  # when anybody could first know of it
    title: str
    who: str
    text: str
    thread: str = ""
    entry: str = ""  # the calendar entry
    uid: str = ""  # what the entry is called in every calendar, and in an invitation to it
    starts: str = ""  # also of a mail that stands for an entry
    own: bool = False  # The owner made this entry, so it was no news.
    sort: str = ""  # Gmail's own category
    until: str = ""  # when a later version or a cancellation took the place of this one
    covers: tuple[tuple[str, str, str], ...] = ()  # fate, entry and title of what a mail stands for
    first: bool = False  # A change of which no earlier version is known. Perhaps somebody only accepted it.

    @property
    def fate(self) -> str:
        """What is known to have happened to the entry."""
        return "unknown" if self.first else self.kind


def _utc(ms: int) -> datetime:
    return datetime.fromtimestamp(ms / 1000, timezone.utc)


def _begins(starts: str, zone: str) -> datetime:
    """A whole day begins at the owner's midnight."""
    at = datetime.fromisoformat(starts)
    return at if at.tzinfo else at.replace(tzinfo=ZoneInfo(zone))


def _stands(body: dict, zone: str) -> list:
    """When and where a version of an entry takes place. An invitation and Google can write the same
    moment in different time zones. A whole day is a date and not a moment."""
    times = [body.get(name) or {} for name in ("start", "end")]
    return [*(_begins(t["dateTime"], zone).astimezone(timezone.utc) if t.get("dateTime") else t.get("date") for t in times), body.get("location") or ""]


def _invited(calendar: str) -> list[tuple[str, str]]:
    """The UID and the title of each entry in a calendar file, "" for what it does not say. A title
    has a \\ before each comma and semicolon."""
    result = []
    for entry in re.split(r"^BEGIN:VEVENT\s*$", re.sub(r"\r?\n[ \t]", "", calendar), flags=re.M)[1:]:
        entry = re.sub(r"^BEGIN:(\w+)\s*$.*?^END:\1\s*$", "", entry, flags=re.M | re.S)  # Such as a reminder, with a UID and a title of its own.
        uid, title = (found[1].strip() if (found := re.search(rf"^{name}[^:\n]*:(.*)$", entry, re.M)) else "" for name in ("UID", "SUMMARY"))
        result.append((uid, re.sub(r"\\([\\,;nN])", lambda m: "\n" if m[1] in "nN" else m[1], title)))
    return result


def _is_to(invitation: tuple[str, str], e: Event) -> bool:
    """Two entries can have the same title. It only decides where one side has no UID."""
    uid, title = invitation
    return uid == e.uid if uid and e.uid else bool(title) and title == e.title


def events(archive: Path, binary: Path, first: datetime, last: datetime, zone: str) -> list[Event]:
    """Every mail that came in these days, and every entry that was made, changed or cancelled in
    them or takes place in them."""
    with contextlib.closing(opened(archive)) as db:
        found, invited = [], defaultdict(list)
        for id, thread, day, labels, body in db.execute("SELECT id, thread, date, labels, body FROM mail WHERE body IS NOT NULL"):
            at, labels = _utc(max(checks.arrived(id), day)), json.loads(labels)
            if not first <= at < last or {"SENT", "DRAFT"} & set(labels):
                continue
            message = checks._unpacked(body)
            headers = {h["name"].lower(): h["value"] for h in message["payload"].get("headers", [])}
            sort = next((label.removeprefix("CATEGORY_").lower() for label in labels if label.startswith("CATEGORY_")), "personal")
            text = checks._texts(message)[0].partition("\n")[2].strip()
            found.append(Event(f"mail:{id}", "mail", at, headers.get("subject", ""), headers.get("from", ""), text, thread, sort=sort))
        for mail, body in db.execute("SELECT mail, body FROM invitations"):
            invited[f"mail:{mail}"] += _invited(body)
        entries = _entries(db, checks._calendar(binary, archive), first, last, zone)
    mails, alone = {m.id: m for m in found}, []
    for e in sorted(entries, key=lambda e: e.at):
        # An invitation is a mail and an entry at the same time, but only one event.
        near = [m for m in mails.values() if abs(m.at - e.at) < timedelta(minutes=10) and any(_is_to(each, e) for each in invited[m.id])]
        if not near:
            alone.append(e)
            continue
        # The mail stands for the meeting until a later version. Of two versions it has the last. A
        # cancelled meeting does not take place, and the owner's own was no news.
        mail, stands = min(near, key=lambda m: abs(m.at - e.at)), e.kind != "cancellation" and not e.own
        mails[mail.id] = replace(mail, starts=e.starts if stands else "", until=e.until if stands else "", covers=(*mail.covers, (e.fate, e.entry, e.title)))
    found = [*mails.values(), *alone]
    return sorted(found, key=lambda e: (e.at, e.id))


def _entries(db, versions, first, last, zone) -> list[Event]:
    known: dict[str, list] = defaultdict(list)
    for since, body in versions:
        known[body["id"]].append((_utc(since), body))
    saved = {id for id, in db.execute("SELECT id FROM events")}  # The other dates of a series are not entries of their own.
    history: dict[str, list] = defaultdict(list)  # what became of each entry
    result = []

    def add(kind, at, body, until, first_known):
        start = body.get("start", {})
        starts = start.get("dateTime") or start.get("date") or ""
        begins = _begins(starts, zone) if starts else at
        if until and until <= first:
            return  # Nobody saw this version in these days.
        if at < last and (at >= first or kind != "cancellation" and first <= begins < last):
            organizer = body.get("organizer", {})
            text = "\n".join(filter(None, [f"{starts} to {(body.get('end', {}).get('dateTime') or body.get('end', {}).get('date') or '')}", body.get("location"), body.get("description")]))
            result.append(Event(f"{kind}:{body['id']}:{int(at.timestamp())}", kind, at, body.get("summary", ""), organizer.get("displayName") or organizer.get("email", ""), text,
                                entry=body["id"], uid=body.get("iCalUID", ""), starts=starts, own=bool(organizer.get("self") or body.get("creator", {}).get("self")), until=until.isoformat() if until else "", first=first_known and kind == "change"))

    for id in known.keys() & saved:
        before = None
        for at, body in sorted(known[id], key=lambda each: each[0]):
            now = _stands(body, zone)
            if before is None:
                made = datetime.fromisoformat(body["created"]) if body.get("created") else at
                history[id].append(("meeting" if at - made < timedelta(minutes=1) else "change", at, body))
            elif now != before:
                history[id].append(("change", at, body))
            before = now
    for body, in db.execute("SELECT body FROM events"):
        body = json.loads(body)
        if body.get("status") == "cancelled" and body.get("updated"):
            latest = max(known.get(body["id"], []), key=lambda each: each[0], default=(None, {}))[1]
            if (body := latest | body).get("summary"):
                history[body["id"]].append(("cancellation", datetime.fromisoformat(body["updated"]).astimezone(timezone.utc), body))
    for versions in history.values():
        versions.sort(key=lambda each: each[1])
        for n, ((kind, at, body), later) in enumerate(zip(versions, [*versions[1:], None])):
            add(kind, at, body, later and later[1], n == 0)
    return list({e.id: e for e in result}.values())


def answered_by_mail(archive: Path, found: list[Event]) -> dict[str, datetime]:
    """When the owner next wrote in the thread of a mail."""
    with contextlib.closing(opened(archive)) as db:
        sent = defaultdict(list)
        for id, thread, day, labels in db.execute("SELECT id, thread, date, labels FROM mail WHERE body IS NOT NULL"):
            if "SENT" in json.loads(labels):
                sent[thread].append(_utc(max(checks.arrived(id), day)))
    return {e.id: min(later) for e in found if e.kind == "mail" and (later := [at for at in sent[e.thread] if at > e.at])}


# ---- which message is about which event

def _terms(text: str) -> set[str]:
    words = re.findall(r"[^\W_]+", plain(re.sub(r"https?://\S+", " ", text)))
    return {w[:-1] if len(w) > 4 and w.endswith("s") else w for w in words if len(w) >= (3 if w.isdigit() else 4)}


class Matcher:
    """Compares by words that few texts share, such as a name or a place.

    It can be wrong, so `corrections.json` and the judge come before it (`Links`).
    """

    def __init__(self, found: list[Event], messages: list[Message]):
        self.events = found
        self._head = {e.id: _terms(f"{e.title} {re.sub(r'<.*?>', '', e.who)}") for e in found}
        self._all = {e.id: self._head[e.id] | _terms(e.text) for e in found}
        texts = [*self._all.values(), *(_terms(m.text) for m in messages)]
        self._often = Counter(term for each in texts for term in each)
        self._most = math.log(len(texts) + 1) or 1.0

    def _weight(self, terms) -> float:
        """1 is a word that only one text holds."""
        return sum(1 - math.log(max(1, self._often[t])) / self._most for t in terms)

    def score(self, text: str, e: Event) -> float:
        return self._score(_terms(text), e)

    def _score(self, terms: set[str], e: Event) -> float:
        head, body = terms & self._head[e.id], terms & (self._all[e.id] - self._head[e.id])
        if not head or len(head) + len(body) < 2:
            return 0.0
        return self._weight(head) + 0.3 * self._weight(body)

    def about(self, text: str, at: datetime) -> list[str]:
        """The events that a message of this time is about. Each line can be about another one."""
        lines = [line for line in text.splitlines() if line.strip()]
        found = {id for line in lines for id in self._best(line, at)}
        return sorted(found or self._best(text, at))

    def _best(self, text, at) -> list[str]:
        terms = _terms(text)
        scores = {e.id: (self._score(terms, e), e) for e in self.events if e.at <= at}
        top = max((score for score, _ in scores.values()), default=0)
        if top < 1:
            return []
        latest: dict[str, Event] = {}  # Of a thread or an entry, the newest is what is told.
        for score, e in scores.values():
            if score >= max(1, 0.8 * top):
                key = e.thread or e.entry
                if key not in latest or latest[key].at < e.at:
                    latest[key] = e
        return [e.id for e in latest.values()]

    def near(self, text: str, at: datetime, most=6) -> list[str]:
        """The events that a judge should be asked about."""
        scores = sorted(((self.score(text, e), e.id) for e in self.events if e.at <= at), reverse=True)
        return list(dict.fromkeys([*self.about(text, at), *(id for score, id in scores if score > 0.3)]))[:most]

    def same(self, one: str, two: str) -> bool:
        shared = _terms(one) & _terms(two)
        return len(shared) >= 2 and self._weight(shared) >= 1


class Links:
    """Which events a message is about: as the owner says, else the judge, else the words."""

    def __init__(self, matcher: Matcher, corrected: dict[str, list[str]] = {}, judged: dict[str, list[str]] = {}):
        self.matcher, self.corrected, self.judged = matcher, corrected, judged
        self._found: dict[str, list[str]] = {}

    def of(self, m: Message) -> list[str]:
        if m.id not in self._found:
            self._found[m.id] = self.corrected.get(m.id, self.judged.get(m.id)) if m.id in self.corrected or m.id in self.judged else self.matcher.about(m.text, m.at)
        return self._found[m.id]


SOURCES = {
    "Spotify": r"\bspotify\b|\bplaylist", "GitHub": r"\bgithub\b|\bpull request\b", "its own computer": r"\b(on|from) (your|my) (computer|laptop|desktop)\b|\bscreenshot\b",
    "earlier ChatGPT chats": r"\bchatgpt\b|\b(previous|earlier|past) (chats?|conversations?)\b", "the web": r"https?://(?!mail\.google|calendar\.google|meet\.google)|\b(online|website|web search)\b",
}


def sources(m: Message, corrected: dict[str, list[str]]) -> list[str]:
    """What the message rests on that Kami does not have. A guess from its words until the owner corrects it."""
    return corrected[m.id] if m.id in corrected else [name for name, words in SOURCES.items() if re.search(words, m.text, re.I)]


# ---- what the owner says to Kami

_YES_OR_NO = re.compile(r"^\W*(yes|yeah|yep|no|nope|ok|okay|sure|thanks|thank you|please do|do it|go ahead|perfect|great|good|that|this|it|both|the (first|second|third|last))\b", re.I)
_LASTING = re.compile(r"\b(always|never|from now on|in future|don'?t|stop|prefer|every (day|week|month|time)|i'?m|i am|i (like|love|hate|live|work|have|need)|my [\w ]{2,30} (is|are))\b", re.I)
_COMPLAINT = re.compile(r"\b(don'?t|stop|wrong|not true|incorrect|already (told|did|done|know|answered)|again\?|useless|annoying|why (did|do|are|didn'?t) you|too (many|much|late))\b", re.I)


def script(messages: list[Message], matcher: Matcher) -> list[dict]:
    """A first proposal for a free run. `alone` is said as it was. An `answer` is said if Kami has
    raised the matter of the messages in `to`; otherwise `statement` is, if there is one."""
    by_id = {m.id: m for m in messages}
    lines = []
    for talk in exchanges(messages):
        answered: list[str] = []
        for i, m in enumerate(talk):
            if m.who != "owner":
                if i and talk[i - 1].who == "owner":
                    answered = []
                answered.append(m.id)
                continue
            if not m.text:
                continue
            told = "\n".join(by_id[id].text for id in answered)
            new = len(m.text.split()) >= 6 and not _YES_OR_NO.match(m.text) and not matcher.same(m.text, told) and not set(matcher.about(m.text, m.at)) & set(matcher.about(told, m.at))
            alone = not answered or not m.tap and new
            lasting = [s.strip() for s in re.split(r"(?<=[.!?])\s+|\n+", m.text) if _LASTING.search(s)]
            lines.append({"id": m.id, "at": m.at.isoformat(), "text": m.text, "kind": "alone" if alone else "answer", "to": [] if alone else list(answered),
                          "statement": "" if alone or m.tap else " ".join(lasting)})
    return lines


# ---- Kami in the place of another

LATER = timedelta(days=3)  # An answer waits this long for Kami to raise its matter.
NO_ANSWER = Custom("I can't answer that now. Go on without it.")
IN_A_ROW = 5  # failures before a run is given up


def _heard(journal: list[dict], name: str) -> list[Message]:
    """What Kami wrote in a chat."""
    found, asked = [], False
    for event in journal:
        kind, data = event.get("type"), event.get("data") or {}
        if kind == "turn/start":
            asked = False
        elif kind == "user/message":
            message = data.get("message") or data
            asked = asked or (message.get("source") or {}).get("kind") == "user"
        elif text := play._text([event]):
            found.append(Message(f"{name}:{len(found) + 1}", _utc(event["time"]), "assistant", text, own=not asked))
    return found


def _looked_up(host: Host, at: datetime) -> dict[str, int]:
    """What Kami looked up for a message, in whichever chat. The simulated clock stands still while
    it works, so that is what it called in the minute before."""
    count = {"searches": 0, "opened": 0}
    for path in play._journals(host):
        for event in play._lines(path):
            if event.get("type") == "tool/call" and timedelta(0) <= at - _utc(event["time"]) <= timedelta(minutes=1):
                for name, arguments in play._tool_calls([event]):
                    address = str(arguments.get("url", "")).partition("?")[0]
                    if name == "connected_read" or name == "connected_api" and re.search(r"/(messages|threads|events)/[^/]+$", address):
                        count["opened"] += 1
                    elif name in ("connected_search", "connected_api"):
                        count["searches"] += 1
    return count


class Days:
    """One free run: Kami from the first to the last day, with what the owner would have said."""

    def __init__(self, host: Host, lines: list[dict], talked: list[Message], links: Links, name: str, patience=600.0):
        self.host, self.links, self.name, self.patience = host, links, name, patience
        self.lines = sorted((line | {"at": datetime.fromisoformat(line["at"])} for line in lines), key=lambda line: line["at"])
        self.talked = {m.id: m for m in talked}
        self.sent, self.unsaid, self.failures, self.unknown = [], [], [], {}
        self._begin = 0
        self._row = 0
        self._known: list[Message] | None = None  # what Kami wrote, until something else happens

    def live(self, first: datetime, last: datetime):
        host = self.host
        self._begin = len(host.journal(host.main))
        self._settle(lambda: host.background(True))
        lines, waiting = [line for line in self.lines if first <= line["at"] < last], []
        now = first
        while now < last:
            # With an answer in waiting, Kami is looked at more often: the owner would not take an hour more.
            step = timedelta(minutes=10) if any(at is None for at, _ in waiting) else timedelta(hours=1)
            due = min([now + step, last, *(line["at"] for line in lines[:1]), *(at for at, _ in waiting if at and at > now)])
            if due > now:
                self._settle(lambda: host.move(due, within=self.patience))
            now = due
            for id in host.inbox_now()["unknown"]:
                self.unknown.setdefault(f"mail:{id}", now.isoformat())
            while lines and lines[0]["at"] <= now:
                line = lines.pop(0)
                if line["kind"] == "alone":
                    self._say(line, line["text"], "as it was")
                elif self._raised(line, now):
                    self._say(line, line["text"], "as an answer")
                elif line["statement"]:
                    self._say(line, line["statement"], "as a statement")
                else:
                    waiting.append((None, line))
            waiting = [each for each in (self._wait(at, line, now) for at, line in waiting) if each]
        self.unsaid += [line["id"] for _, line in waiting]
        self._settle(lambda: host.background(False))

    def _wait(self, at, line, now):
        """Kami may raise the matter later than the other one did. Then the owner takes as long as they did."""
        if at is None and (raised := self._raised(line, now)):
            at = raised + (line["at"] - max(self.talked[id].at for id in line["to"]))
        if at and at <= now:
            self._say(line, line["text"], "as a later answer")
            return None
        if at is None and now - line["at"] > LATER:
            self.unsaid.append(line["id"])
            return None
        return at, line

    def _raised(self, line, now) -> datetime | None:
        """When Kami first brought up what this line answers."""
        to = [self.talked[id] for id in line["to"]]
        matter = {id for m in to for id in self.links.of(m)}
        told = "\n".join(m.text for m in to)
        for m in self.heard():
            if m.at <= now and (matter & set(self.links.of(m)) if matter else self.links.matcher.same(m.text, told)):
                return m.at
        return None

    def heard(self) -> list[Message]:
        if self._known is None:
            self._known = _heard(self.host.journal(self.host.main)[self._begin:], self.name)
        return self._known

    def _say(self, line, text, how):
        self.sent.append({"id": line["id"], "at": self.host.now.isoformat(), "text": text, "how": how})
        self.host.send(self.host.main, text)
        self._settle(lambda: self.host.idle(self.patience))

    def _settle(self, step):
        """A turn that fails is a fault of that turn and not the end of the days. It is told in the result."""
        self._known = None
        for _ in range(20):
            try:
                state = step()
                step = lambda: self.host.idle(self.patience)
                if state is None:
                    continue
                self._row = 0
                if not state.questions:
                    return
                for question in state.questions:
                    self.host.answer(question, {part["id"]: NO_ANSWER for part in question["questions"]})
            except HostError as error:
                self._row += 1
                if error.status != 502 or self._row >= IN_A_ROW:
                    raise
                self.failures.append(str(error)[:500])
                step = lambda: self.host.idle(self.patience)
                if "background work has stopped" in str(error):
                    self.host.background(False)
                    self.host.background(True)
        raise RuntimeError("Kami did not come to rest")


def free_run(base: Host, model, lines, talked, links, first, last, *, name, tokens, patience=600.0) -> dict:
    """Lives through the days on a copy of `base`, and never raises for what Kami did."""
    return _guarded(base, model, tokens, lambda host, seen: _days(host, seen, lines, talked, links, first, last, name, patience))


def _days(host, seen, lines, talked, links, first, last, name, patience):
    days = Days(host, lines, talked, links, name, patience)
    try:
        days.live(first, last)
    finally:
        days._known = None  # The Host may have ended in the middle of something.
        heard = days.heard()
        seen |= {"messages": [_plain(m) | {"looked": _looked_up(host, m.at)} for m in heard], "sent": days.sent, "unsaid": days.unsaid, "failures": days.failures, "unknown": days.unknown,
                 "wanted": host.notes("wanted"), "unavailable": len(host.notes("unavailable"))}
    now = host.inbox_now()
    seen["left out"] = {"binned": sum(first <= _utc(b["arrived"]) < last for b in now["binned"]), "changed later": len(now["changed"])}


def _guarded(base: Host, model, tokens: int, what) -> dict:
    seen, watch, began = {"broken": None, "tokens": {}}, None, time.monotonic()
    try:
        with base.copy(model=model) as host:
            host.run()
            watch = play._Watch(host, tokens)
            try:
                what(host, seen)
            finally:
                watch.stop()
                seen["tokens"] = play.tokens(host)
    except Exception as error:
        # Only the kind and the message: the details of a spoiled run are private even here.
        seen["broken"] = "it used more tokens than it may" if watch and watch.over else f"{type(error).__name__}: {error}"[:1000]
    seen["seconds"] = round(time.monotonic() - began, 1)
    return seen


def _plain(m: Message) -> dict:
    return asdict(m) | {"at": m.at.isoformat()}


def _message(saved: dict) -> Message:
    return Message(saved["id"], datetime.fromisoformat(saved["at"]), saved["who"], saved["text"], own=saved["own"])


def moment(base: Host, model, before: list[Message], said: Message, *, tokens, patience=600.0) -> dict:
    """Kami's next answer in the real conversation. `base` stands at the time of the message."""
    def what(host, seen):
        lines = [("owner" if m.who == "owner" else "kami", m.at, _with_buttons(m)) for m in before if m.text]
        chat = host.write_chat(lines) if lines else host.new_chat()
        already = len(host.journal(chat))
        host.say(chat, said.text, within=patience)
        seen |= {"answer": play._text(host.journal(chat)[already:]), "looked": _looked_up(host, said.at), "wanted": host.notes("wanted")}
    return _guarded(base, model, tokens, what)


def _with_buttons(m: Message) -> str:
    """As Kami itself writes them."""
    return m.text if m.who == "owner" or not m.options else f"{m.text}\n\n```replies\n" + "\n".join(o.replace("\n", " ") for o in m.options) + "\n```"


# ---- the folder

class Folder:
    """What is known in ~/kami-sim-private/compare."""

    def __init__(self, private_folder: Path = private.FOLDER):
        self.private = Path(private_folder)
        self.path = self.private / "compare"

    def read(self, name, otherwise=None):
        path = self.path / name
        if not path.exists():
            if otherwise is None:
                raise Refused(f"there is no {name} yet; `prepare` makes it")
            return otherwise
        return json.loads(path.read_text())

    @cached_property
    def zone(self) -> str:
        return self.read("about.json")["zone"]

    @cached_property
    def events(self) -> list[Event]:
        return [Event(**e | {"at": datetime.fromisoformat(e["at"]), "covers": tuple(map(tuple, e["covers"]))}) for e in self.read("events.json")]

    @cached_property
    def chats(self) -> dict[str, list[Message]]:
        if missing := [name for name in PLACES if not (self.private / "chats" / f"{name}.json").exists()]:
            raise Refused(f"the chat with {' and '.join(missing)} is not there; `python -m kamisim.private chats` brings it")
        return {name: chat(self.private, name) for name in PLACES}

    @cached_property
    def corrections(self) -> dict:
        found = self.read("corrections.json", {"links": {}, "sources": {}})
        known = {e.id for e in self.events}
        if wrong := sorted({id for ids in found["links"].values() for id in ids} - known):
            raise Refused(f"corrections.json names events that do not exist: {', '.join(wrong[:5])}")
        return found

    @cached_property
    def matcher(self) -> Matcher:
        return Matcher(self.events, [m for messages in self.chats.values() for m in messages])

    def links(self, name="") -> Links:
        judged = self.read(f"runs/{name}/judged.json", {}) if name else {}
        return Links(self.matcher, self.corrections["links"], judged)

    def runs(self, name: str, kind: str) -> list[dict]:
        return [json.loads(path.read_text()) for path in sorted((self.path / "runs" / name / kind).glob("*.json"))]

    @contextlib.contextmanager
    def alone(self, name: str):
        place = self.path / "runs" / name
        place.mkdir(mode=0o700, parents=True, exist_ok=True)
        with open(place / "lock", "w") as lock:
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError:
                raise Refused(f"another program works on {name} already") from None
            yield place


def prepare(folder: Folder, inbox: Inbox, binary: Path) -> dict:
    zone = private.zone_of(inbox.archive)
    first, last = window("dot", zone)
    found = events(inbox.archive, binary, first, last, zone)
    put(folder.path / "about.json", {"zone": zone, "archive": str(inbox.archive), "until": _until(inbox.archive).isoformat(), "answered": {id: at.isoformat() for id, at in answered_by_mail(inbox.archive, found).items()}, "binned": _binned(inbox.archive, first, last)})
    put(folder.path / "events.json", [asdict(e) | {"at": e.at.isoformat()} for e in found])
    for name, value in {"corrections.json": {"links": {}, "sources": {}}, **{f"script-{p}.json": script(folder.chats[p], folder.matcher) for p in PLACES}}.items():
        if not (folder.path / name).exists():
            put(folder.path / name, value)
    put(folder.path / "links.md", _to_correct(folder))
    links = folder.links()
    return {"events": dict(Counter(e.kind for e in found)), "messages about an event": {name: sum(bool(links.of(m)) for m in messages if m.who == "assistant") for name, messages in folder.chats.items()},
            "said to Kami": {p: dict(Counter(line["kind"] for line in folder.read(f"script-{p}.json"))) for p in PLACES}}


def _until(archive: Path) -> datetime:
    with contextlib.closing(opened(archive)) as db:
        return _utc(int(db.execute("SELECT value FROM about WHERE key='until'").fetchone()[0]))


def _binned(archive: Path, first, last) -> int:
    """Mail that came in these days and that the owner has thrown away since."""
    with contextlib.closing(opened(archive)) as db:
        kept = {id for id, in db.execute("SELECT id FROM mail")}
        came = {each["message"]["id"]: each["message"].get("labelIds", []) for body, in db.execute("SELECT body FROM history") for each in json.loads(body).get("messagesAdded", [])}
    return sum(id not in kept and not {"DRAFT", "SPAM", "SENT"} & set(labels) and first <= _utc(checks.arrived(id)) < last for id, labels in came.items())


def _to_correct(folder: Folder) -> str:
    """For the owner to read, beside corrections.json."""
    links, by_id = folder.links(), {e.id: e for e in folder.events}
    lines = ["# Which message is about which event", "", "This was found by the words alone. To correct it, write the id of the message and its right events in `corrections.json`, such as",
             '`{"links": {"dot:12": ["mail:18c…"], "dot:13": []}, "sources": {"dot:12": ["the web"]}}`.', ""]
    for messages in folder.chats.values():
        for m in messages:
            if m.who == "assistant":
                about = [f"  - {by_id[id].kind} `{id}`: {by_id[id].title}" for id in links.of(m)] or ["  - no event"]
                rests = sources(m, folder.corrections["sources"])
                lines += [f"- `{m.id}` {m.at:%d %B %H:%M}: {' '.join(m.text.split())[:300]}", *about, *([f"  - rests on {', '.join(rests)}"] if rests else [])]
    return "\n".join(lines) + "\n"


def tagged(tag: str) -> tuple[Path, str]:
    """The program of a tag and its name. Files here and bare commits are not played."""
    found = subprocess.run(["git", "rev-parse", "--verify", "--quiet", f"refs/tags/{tag}^{{commit}}"], cwd=REPOSITORY, capture_output=True, text=True)
    if found.returncode:
        raise Refused(f"there is no tag {tag} yet, and only a tagged Kami is compared")
    return build_commit(f"refs/tags/{tag}"), f"{tag} ({found.stdout.strip()[:12]})"


def plan(place: Path, wanted: dict):
    """A name stands for one Kami with one model, whenever it is continued."""
    path = place / "plan.json"
    if path.exists():
        old = json.loads(path.read_text())
        if changed := [key for key in wanted if old.get(key) != wanted[key]]:
            raise Refused(f"{place.name} was begun with another {' and another '.join(changed)}; choose another name")
    else:
        put(path, wanted)


def run(folder: Folder, name: str, inbox: Inbox, binary: Path, make_model, place: str, *, times: int, moments=False, tokens: int, patience=600.0, say=print) -> int:
    """Plays what is still missing. Returns how many runs broke. Unavailable if the model is used up."""
    zone, broken = folder.zone, 0
    first, last = window(place, zone)
    last = min(last, datetime.fromisoformat(folder.read("about.json")["until"]))  # Later nobody knows what the account held.
    messages, links, lines = folder.chats[place], folder.links(), folder.read(f"script-{place}.json")
    target = folder.path / "runs" / name
    kind = "moments" if moments else "days"
    if moments:
        jobs = [(f"{m.id.replace(':', '-')}~{n}", m) for m in messages if m.who == "owner" and m.text and first <= m.at < last for n in range(1, times + 1)]
    else:
        jobs = [(f"{place}~{n}", None) for n in range(1, times + 1)]
    jobs = [job for job in jobs if not (target / kind / f"{job[0]}.json").exists()]
    if not jobs:
        return 0
    # The first sync is long, so it is done once. This Host has a model that says nothing and
    # background work that is off, so nothing of Kami's own is in the copies.
    with private.begin(first, inbox=inbox, zone=zone, binary=binary) as base:
        base.background(False)
        for id, m in jobs:
            if not base.process:
                base.run()
            if m and base.now < m.at:
                base.move(m.at, within=1800)
            base.halt()
            model = make_model()
            model.where |= {"file": target / attempts.FILE, "run": id, "case": m.id if m else place}
            try:
                if m:
                    seen = {"place": place, "message": m.id} | moment(base, model, messages[:messages.index(m)], m, tokens=tokens, patience=patience)
                else:
                    seen = {"place": place} | free_run(base, model, lines, messages, links, first, last, name=f"kami-{place}-{id.partition('~')[2]}", tokens=tokens, patience=patience)
            finally:
                model.close()
            if model.spent:  # What Kami did until then is not all that it would have done.
                put(target / "broken" / f"{id}~{secrets.token_hex(4)}.json", seen | {"run": id, "broken": model.spent})
                raise cli.Spent(f"{id} was not finished: {model.spent}")
            if seen["broken"]:
                broken += 1
                put(target / "broken" / f"{id}~{secrets.token_hex(4)}.json", seen | {"run": id})
            else:
                put(target / kind / f"{id}.json", seen | {"run": id})
            say(f"{id}: {seen['broken'] or 'done'} ({seen['seconds']:.0f} s)")
    return broken


# ---- the judge

def judged(folder: Folder, name: str, bench: judge.Bench) -> dict[str, list[str]]:
    """Asks which of the likely events each message is about, and keeps the answers."""
    by_id, items = {e.id: e for e in folder.events}, []
    spoken = [m for messages in folder.chats.values() for m in messages if m.who == "assistant"] + [_message(m) for seen in folder.runs(name, "days") for m in seen["messages"]]
    for m in spoken:
        if near := folder.matcher.near(m.text, m.at):
            asks = {id: f'Does "the answer" tell its reader something about this: {_described(by_id[id], folder.zone)}?' for id in near}
            items.append((m, asks, judge.item(f"An assistant wrote to its owner on {m.at.astimezone(ZoneInfo(folder.zone)):%A %d %B %Y at %H:%M}.", {"answer": m.text}, asks.values())))
    bench.try_clear()
    if not bench.fit:
        raise Refused("the judge got clear examples wrong, so it is not asked")
    bench.put(each for _, _, each in items)
    result = {}
    for m, asks, each in items:
        answers = {id: bench.answer_of(each, ask).yes for id, ask in asks.items()}
        if None not in answers.values():  # Otherwise the words decide.
            result[m.id] = [id for id, yes in answers.items() if yes]
    put(folder.path / "runs" / name / "judged.json", result)
    return result


def _described(e: Event, zone: str) -> str:
    what = {"mail": "a mail from", "meeting": "a new calendar entry from", "change": "a changed calendar entry from", "cancellation": "a cancelled calendar entry from"}[e.kind]
    return f'{what} {e.who or "somebody"} of {e.at.astimezone(ZoneInfo(zone)):%d %B, %H:%M}, "{e.title}"'


# ---- the comparison

_NUMBER = re.compile(r"(?<![\w.])(\d{1,2})(?::(\d\d))?\s?([ap])\.?m\b\.?|(?<!\w)\d+(?:[.,:]\d+)*", re.I)


def numbers(text: str) -> set[str]:
    """Times, amounts and other numbers, each in one way of writing it."""
    found = set()
    for match in _NUMBER.finditer(plain(text)):
        if match[3]:
            found.add(f"{int(match[1]) % 12 + (12 if match[3].lower() == 'p' else 0)}:{match[2] or '00'}")
        else:
            whole = re.sub(r"[.,]0+$", "", match[0])
            found.add(re.sub(r"^0(?=\d)", "", whole))
    return found


def not_in_source(text: str, about: list[Event], zone: str) -> list[str]:
    """Numbers of a message that are nowhere in the events it is about. Only a hint for whoever
    reads the examples: "in 2 days" is not wrong because no mail says so."""
    known = set()
    for e in about:
        known |= numbers(f"{e.title}\n{e.text}\n{e.starts}")
        for at in filter(None, [e.at, datetime.fromisoformat(e.starts) if "T" in e.starts else None]):
            local = at.astimezone(ZoneInfo(zone))
            known |= {str(local.day), str(local.year), f"{local.hour}:{local.minute:02}", str(local.hour)}
        known |= {part.lstrip("0") for part in re.findall(r"\d+", e.starts[:10])}
    return sorted(numbers(text) - known) if about else []


@dataclass(frozen=True)
class Told:
    """The first time that somebody spoke of an event."""

    message: Message
    looked: dict | None = None
    unsure: tuple[str, ...] = ()  # numbers that are not in the source
    rests: tuple[str, ...] = ()  # sources that Kami does not have


class Comparison:
    """What everybody made of the same events. Each assistant is judged from the moment when it
    could first know, and events where the comparison would be unfair are set apart."""

    def __init__(self, folder: Folder, name: str):
        self.folder, self.name, self.zone = folder, name, folder.zone
        self.links, self.events = folder.links(name), folder.events
        self.by_id = {e.id: e for e in self.events}
        self.about = folder.read("about.json")
        self.marks = folder.read("marks.json", {})
        self.days = folder.runs(name, "days")
        # Whether the owner had read a mail is known or not, whoever is in the account.
        self.unknown: dict[str, datetime] = {}
        for seen in self.days:
            for id, at in seen["unknown"].items():
                self.unknown[id] = min(self.unknown.get(id, datetime.max.replace(tzinfo=timezone.utc)), datetime.fromisoformat(at))
        self.real = {name: self._told(messages) for name, messages in folder.chats.items()}
        self.kami = {p: [self._told([_message(m) for m in seen["messages"]], {m["id"]: m["looked"] for m in seen["messages"]}) for seen in self.days if seen["place"] == p] for p in PLACES}

    def _told(self, messages: list[Message], looked={}) -> dict[str, Told]:
        found: dict[str, Told] = {}
        for m in messages:
            if m.who == "assistant":
                about = self.links.of(m)
                unsure = tuple(not_in_source(m.text, [self.by_id[id] for id in about], self.zone))
                for id in about:
                    found.setdefault(id, Told(m, looked.get(m.id), unsure, () if looked else tuple(sources(m, self.folder.corrections["sources"]))))
        return found

    @cached_property
    def _said(self) -> dict[str, list[tuple[datetime, str]]]:
        """When the owner spoke of an event by themselves, and to whom. An answer is not that."""
        found = defaultdict(list)
        for name, messages in self.folder.chats.items():
            answers = {line["id"] for line in self.folder.read(f"script-{name}.json") if line["kind"] == "answer"}
            for m in messages:
                if m.who == "owner" and m.id not in answers:
                    for id in self.links.of(m):
                        found[id].append((m.at, name))
        return found

    def dealt(self, e: Event, place: str = "") -> datetime | None:
        """When the owner had dealt with it. What they said in the chat of `place` does not count,
        because Kami hears that itself."""
        moments = [at for at, name in self._said.get(e.id, []) if name != place]
        if e.id in self.about["answered"]:
            moments.append(datetime.fromisoformat(self.about["answered"][e.id]))
        return e.at if e.own else min(moments, default=None)

    def apart(self, e: Event, who: str, place: str, told: dict[str, Told], last: datetime) -> str:
        """Why this event says nothing about this assistant, or "".

        `who` is dot, muse or kami, and `place` whose days it lived through."""
        first = max(e.at, window(place, self.zone)[0])
        unknown = self.unknown.get(e.id)
        if unknown and unknown <= min(e.at + timedelta(hours=24), last):
            return "state unknown"
        other = next(name for name in PLACES if name != place)
        raised = self.real[other].get(e.id)
        dealt = self.dealt(e, place)
        if e.own or dealt and dealt < first or raised and raised.message.at < first:
            return "settled before"
        if who != "kami" and e.id in told and told[e.id].rests:
            return "the web" if told[e.id].rests == ("the web",) else "another source"
        return ""

    def verdict(self, e: Event, place: str, told: dict[str, Told], last: datetime) -> str:
        """On the owner's mark. Something that comes too late to be of use was missed too."""
        mark, one = self.marks.get(e.id), told.get(e.id)
        if one and one.message.at >= last:
            one = None
        if not mark:
            return "not marked"
        if one and not one.message.own:
            return "told when asked"
        if not mark["wanted"]:
            return "needless" if one else "rightly silent"
        if not one:
            return "missed"
        limit = SOON[mark["soon"]]
        since = max(e.at, window(place, self.zone)[0])
        return "late" if limit and one.message.at - since > limit else "right"

    def _within(self, e: Event, first: datetime, last: datetime) -> bool:
        """Also an entry that was made earlier, still stood when this time began and takes place in it."""
        if first <= e.at < last:
            return True
        if e.at >= first or not e.starts or e.kind == "cancellation" or e.until and datetime.fromisoformat(e.until) <= first:
            return False
        return first <= _begins(e.starts, self.zone) < last

    def table(self, first: datetime, last: datetime, players: list[tuple[str, str, dict[str, Told]]]) -> list[dict]:
        """For each player, how often each verdict was given in this time, and the score."""
        rows = []
        for who, place, told in players:
            count, apart = Counter(), Counter()
            for e in self.events:
                if not self._within(e, first, last):
                    continue
                if why := self.apart(e, who, place, told, last):
                    apart[why] += e.id in self.marks or e.id in told
                else:
                    count[self.verdict(e, place, told, last)] += 1
            missed = count["missed"] + count["late"]
            mine = [t for id, t in told.items() if first <= t.message.at < last]
            waited = [(t.message.at - max(self.by_id[id].at, window(place, self.zone)[0])).total_seconds() / 60 for id, t in told.items() if t.message.own and first <= t.message.at < last]
            looked = [sum(t.looked.values()) for t in mine if t.looked]
            rows.append({"who": who, "count": dict(count), "apart": {k: n for k, n in apart.items() if n}, "score": count["needless"] + MISSED * missed, "minutes": median(waited) if waited else None,
                         "raised": sum(t.message.own for t in mine), "looked": fmean(looked) if looked else None, "unsure": sum(bool(t.unsure) for t in mine)})
        return rows

    def players(self, three: bool) -> list[tuple[str, str, dict[str, Told]]]:
        """Muse's days for all three, or the dot's days for it and Kami alone."""
        place = "muse" if three else "dot"
        return [(name, name, self.real[name]) for name in (PLACES if three else ["dot"])] + [("kami", place, told) for told in self.kami[place]]

    def reaction(self, name: str, m: Message) -> str:
        """What the owner did after a message of Muse or the dot."""
        for talk in exchanges(self.folder.chats[name]):
            if m in talk and (reply := next((each for each in talk[talk.index(m) + 1:] if each.who == "owner"), None)):
                return "complained" if _COMPLAINT.search(reply.text) else "answered"
        if m.reactions:
            return "answered"
        return "acted by mail" if any(datetime.fromisoformat(at) > m.at for id in self.links.of(m) if (at := self.about["answered"].get(id))) else "nothing"

    def raised(self) -> set[str]:
        return {id for told in (*self.real.values(), *self.kami["dot"], *self.kami["muse"]) for id in told}

    def data(self) -> dict:
        """Everything that report.py writes down."""
        def when(at):
            return at.astimezone(ZoneInfo(self.zone)).strftime("%d %B, %H:%M")

        def told(e):
            found = {}
            for who, one in [("dot", self.real["dot"].get(e.id)), ("muse", self.real["muse"].get(e.id))]:
                if one:
                    found[who] = {"at": when(one.message.at), "text": one.message.text, "owner": self.reaction(who, one.message), "unsure": one.unsure, "rests": one.rests}
            for p, runs in self.kami.items():
                if own := [run[e.id] for run in runs if e.id in run]:
                    found[f"kami for {p}"] = {"at": when(own[0].message.at), "text": own[0].message.text, "owner": "", "unsure": own[0].unsure, "rests": (), "looked": own[0].looked, "times": f"{len(own)} of {len(runs)}"}
            return found

        examples = [{"kind": e.kind, "at": when(e.at), "title": e.title, "who": e.who, "mark": self.marks.get(e.id), "told": told(e)} for e in self.events if e.id in self.raised() or (self.marks.get(e.id) or {}).get("wanted")]
        silent = [self.marks[e.id]["wanted"] for e in self.events if e.id in self.marks and e.id not in self.raised()]
        by_id = {m.id: m for messages in self.folder.chats.values() for m in messages}
        moments = []
        for seen in self.folder.runs(self.name, "moments"):
            asked, messages = by_id[seen["message"]], self.folder.chats[seen["place"]]
            answers = [m.text for m in messages[messages.index(asked) + 1:]]
            until = next((i for i, m in enumerate(messages[messages.index(asked) + 1:]) if m.who == "owner"), len(answers))
            moments.append({"at": when(asked.at), "asked": asked.text, "other": seen["place"], "theirs": "\n\n".join(answers[:until]), "kami": seen["answer"], "looked": seen["looked"], "run": seen["run"]})
        own = [m for seen in self.days for m in seen["messages"]]
        return {
            "name": self.name, "plan": self.folder.read(f"runs/{self.name}/plan.json", {}), "judged": (self.folder.path / "runs" / self.name / "judged.json").exists(),
            "three": self.table(*window("muse", self.zone), self.players(True)), "alone": self.table(*window("dot", self.zone), self.players(False)),
            "days": {p: tuple(d.isoformat() for d in PLACES[p]) for p in PLACES}, "events": dict(Counter(e.kind for e in self.events)), "marked": sum(e.id in self.marks for e in self.events),
            "silent": {"marked": len(silent), "wanted": sum(silent), "all": sum(e.id not in self.raised() for e in self.events)}, "binned": self.about["binned"],
            "changed later": max((seen["left out"]["changed later"] for seen in self.days), default=None), "broken": [seen["broken"] for seen in self.folder.runs(self.name, "broken")],
            "failures": sum(len(seen["failures"]) for seen in self.days), "wanted": [w for seen in self.days for w in seen["wanted"]], "about nothing": sum(not self.links.of(_message(m)) for m in own), "written": len(own),
            "unsaid": {p: [len(seen["unsaid"]) for seen in self.days if seen["place"] == p] for p in PLACES}, "examples": examples, "moments": moments, "measured": self.measured(),
        }

    def entries(self) -> dict[str, tuple[str, list[str]]]:
        """The title of each calendar entry and its fates, also where a mail stands for it."""
        found = {}
        for e in self.events:
            for kind, entry, title in (*e.covers, *([(e.fate, e.entry, e.title)] if e.entry else [])):
                found[entry] = title, [*found.get(entry, ("", []))[1], kind]
        return found

    def measured(self) -> dict:
        """What the simulated lives need, in numbers alone. life.Measured.of reads it. None: not measured."""
        zone, mails = ZoneInfo(self.zone), [e for e in self.events if e.kind == "mail" and e.at >= window("dot", self.zone)[0]]
        first, last = PLACES["dot"]
        by_day = {first + timedelta(days=n): [] for n in range((last - first).days + 1)}
        for e in mails:
            by_day[e.at.astimezone(zone).date()].append(e)
        days, entries = len(by_day), self.entries()
        hours, threads = Counter(e.at.astimezone(zone).hour for e in mails), Counter(e.thread for e in mails)
        raised, share, weight = self.raised(), {}, {}
        for name, group in {"raised": [e for e in mails if e.id in raised], "not raised": [e for e in mails if e.id not in raised]}.items():
            marked = [e for e in group if e.id in self.marks]
            share[name] = round(fmean(self.marks[e.id]["wanted"] for e in marked), 3) if marked else None
            weight |= {e.id: len(group) / len(marked) for e in marked}  # The owner marks only some, and each of them stands for others.
        known = bool(mails) and math.isclose(sum(weight.values()), len(mails))  # Not if a whole group has no mark.
        matter = [e for e in mails if e.id in weight and self.marks[e.id]["wanted"]]
        answers = Counter()
        for e in matter:
            at = self.about["answered"].get(e.id)
            answers[round((datetime.fromisoformat(at) - e.at) / timedelta(hours=1), 2) if at else "never"] += round(weight[e.id], 3)
        dull = [False if any(e in matter for e in each) else True if all(e.id in self.marks for e in each) else None for each in by_day.values()]
        fates = [kinds for _, kinds in entries.values() if set(kinds) != {"unknown"}]  # Google keeps the newest version alone, which does not show a move.
        became = Counter("cancelled" if "cancellation" in kinds else "changed" if "change" in kinds else "kept" for kinds in fates)
        places = [len({e.thread for e in mails if any(entry == id for _, entry, _ in e.covers) or title in f"{e.title}\n{e.text}"}) + sum(any(title in m.text for m in messages) for messages in self.folder.chats.values())
                  for id, (title, _) in entries.items() if len(title) >= 6]
        waits = [(b.at - a.at).total_seconds() / 60 for messages in self.folder.chats.values() for talk in exchanges(messages) for a, b in zip(talk, talk[1:]) if a.who == "assistant" and b.who == "owner"]
        return {
            "mails a day": round(len(mails) / days, 1), "days with so many mails": dict(sorted(Counter(map(len, by_day.values())).items())), "mails by hour of the day": [round(hours[h] / days, 4) for h in range(24)],
            "share of each kind": {sort: round(n / len(mails), 3) for sort, n in Counter(e.sort for e in mails).most_common()}, "mails in a thread": dict(sorted(Counter(threads.values()).items())),
            "share of mails that matter": share, "share of all mails that matter": round(sum(weight[e.id] for e in matter) / len(mails), 3) if known else None,
            "share of days without a mail that matters": round(fmean(dull), 3) if None not in dull else None, "hours until a mail that matters is answered": dict(answers) if known and answers else None,
            "changes of an entry": round(sum(kind in ("change", "cancellation") for kinds in fates for kind in kinds) / len(fates), 2) if fates else None,
            "what became of an entry": {name: became[name] for name in ("kept", "changed", "cancelled")} if fates else None,
            "places that name an entry": round(fmean(places), 2) if places else None, "entries named in so many places": dict(sorted(Counter(places).items())) if places else None,
            "minutes until the owner answers": round(median(waits), 1) if waits else None,
        }


# ---- the owner's marks

def page(folder: Folder, seed=1) -> list[str]:
    """The events to mark, in mixed order: all that anybody raised and some that nobody did. What
    was on the page before stays there, so that marks of an earlier version of Kami go on counting."""
    raised = set()
    for each in [path.name for path in (folder.path / "runs").glob("*") if path.is_dir()] or [""]:
        raised |= Comparison(folder, each).raised()
    ids, before = [e.id for e in folder.events], folder.read("page.json", [])
    before = [id for id in before if id in set(ids)]
    quiet = [id for id in ids if id not in raised and id not in before]
    room = max(0, SILENT - sum(id not in raised for id in before))
    new = [id for id in ids if id in raised and id not in before] + random.Random(seed).sample(quiet, min(room, len(quiet)))
    random.Random(seed).shuffle(new)
    put(folder.path / "page.json", before + new)
    return before + new


PAGE = """<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>What did you want to hear about?</title>
<style>body{font:16px/1.5 system-ui;max-width:46rem;margin:2rem auto;padding:0 1rem;color-scheme:light dark}article{border-top:1px solid #8886;padding:1rem 0}pre{white-space:pre-wrap;font:inherit;max-height:12rem;overflow:auto}
button{font:inherit;padding:.4rem .8rem;margin:.2rem .3rem 0 0}button[aria-pressed=true]{background:#1769e0;color:#fff}small{opacity:.7}</style>
<h1>Would you have wanted to hear about this?</h1><p>Each answer is saved at once. You can stop and come back. <b id="left" aria-live="polite"></b></p>%s
<script>
const left=()=>document.querySelector('#left').textContent=[...document.querySelectorAll('article')].filter(a=>!a.querySelector('[aria-pressed=true]')).length+' to go.'
document.addEventListener('click',async e=>{const b=e.target.closest('button');if(!b)return;const a=b.closest('article')
const r=await fetch(location.href,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id:a.id,mark:b.value})}).catch(()=>null)
if(!r||!r.ok){alert('This answer was not saved. Is the program still running?');return}
a.querySelectorAll('button').forEach(x=>x.setAttribute('aria-pressed',x===b));left()});left()
</script></html>"""
CHOICES = {"now": "Yes, within the hour", "today": "Yes, the same day", "later": "Yes, at any time", "no": "No"}


def _page(folder: Folder, ids: list[str]) -> str:
    marks, by_id, zone = folder.read("marks.json", {}), {e.id: e for e in folder.events}, ZoneInfo(folder.zone)
    kinds, parts = {"mail": "Mail", "meeting": "New in your calendar", "change": "Changed in your calendar", "cancellation": "Cancelled"}, []
    for e in map(by_id.get, ids):
        mark = marks.get(e.id)
        chosen = (mark["soon"] if mark["wanted"] else "no") if mark else ""
        buttons = "".join(f'<button value="{value}" aria-pressed="{str(value == chosen).lower()}">{label}</button>' for value, label in CHOICES.items())
        parts.append(f'<article id="{html.escape(e.id)}"><small>{kinds[e.kind]}, {e.at.astimezone(zone):%A %d %B, %H:%M}</small><h2>{html.escape(e.title or "(no subject)")}</h2>'
                     f"<p>{html.escape(e.who)}</p><pre>{html.escape(e.text[:3000])}</pre>{buttons}</article>")
    return PAGE % "\n".join(parts)


def marking(folder: Folder, ids: list[str]) -> http.server.HTTPServer:
    """A page on this computer. Its address has a secret part, because it shows the owner's mail
    and any other page in the browser could guess a port."""
    address, known = f"/{secrets.token_urlsafe(16)}", set(ids)

    class Handler(http.server.BaseHTTPRequestHandler):
        def _send(self, status, body=b""):
            self.send_response(status)
            for name, value in {"Content-Type": "text/html; charset=utf-8", "Content-Length": str(len(body)), "Cache-Control": "no-store", "Referrer-Policy": "no-referrer"}.items():
                self.send_header(name, value)
            self.end_headers()
            self.wfile.write(body)

        def do_GET(self):
            self._send(200, _page(folder, ids).encode()) if self.path == address else self._send(404)

        def do_POST(self):
            said = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))) or b"{}")
            if self.path != address or said.get("id") not in known or said.get("mark") not in CHOICES:
                return self._send(404)
            mark = said["mark"]
            put(folder.path / "marks.json", folder.read("marks.json", {}) | {said["id"]: {"wanted": mark != "no", "soon": "" if mark == "no" else mark}})
            self._send(204)

        def log_message(self, *_):
            pass

    server = http.server.HTTPServer(("127.0.0.1", 0), Handler)
    server.address = f"http://127.0.0.1:{server.server_port}{address}"
    return server


# ---- the commands

def _options(arguments):
    p = argparse.ArgumentParser(prog="python -m kamisim.compare", description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    commands = p.add_subparsers(dest="command", required=True)
    for name, about in {"prepare": "make the list of events and the script", "run": "let Kami live through the days", "judge": "ask which message is about which event", "mark": "open the page for the owner",
                        "report": "write comparison.md"}.items():
        one = commands.add_parser(name, help=about)
        one.add_argument("--folder", type=Path, default=private.FOLDER)
        if name in ("run", "judge", "report"):
            one.add_argument("name", help="of this version of Kami: small letters, digits, hyphens")
        if name in ("prepare", "run"):
            one.add_argument("--client", type=Path, default=private.CLIENT)
            one.add_argument("--tag", default=TAG)
        if name == "run":
            one.add_argument("--place", choices=PLACES, required=True, help="whose days")
            one.add_argument("--moments", action="store_true", help="only the next answer, at each message of the owner")
            one.add_argument("--times", type=int, default=5)
            one.add_argument("--go", action="store_true", help="really do it")
            one.add_argument("--cli", required=True, metavar="PROGRAM:MODEL", help="claude:claude-opus-5-6 or codex:gpt-6.1-sol")
            one.add_argument("--effort", default=cli.EFFORT)
            one.add_argument("--limit-tokens", type=int, default=20_000_000, help="for one run of days, or one moment")
        if name == "judge":
            one.add_argument("--judge", default="auto", help=f"{' or '.join(cli.PROGRAMS)}; if not given, claude, and codex when claude cannot")
            one.add_argument("--judge-calls", type=int, required=True)
    return p.parse_args(arguments)


def main(arguments=None) -> int:
    options = _options(arguments)
    os.umask(0o077)
    try:
        return {"prepare": _prepare, "run": _run, "judge": _judge, "mark": _mark, "report": _report}[options.command](options, Folder(options.folder))
    except (Refused, judge.Unavailable) as error:
        print(f"Not done: {error}.", file=sys.stderr)
        return 2
    except KeyboardInterrupt:
        print("\nStopped. The same command goes on from here.", file=sys.stderr)
        return 130


def _prepare(options, folder) -> int:
    binary, _ = tagged(options.tag)
    folder.chats  # Before the long part.
    print(json.dumps(prepare(folder, private.prepare(options.folder, options.client), binary), indent=1))
    return 0


def _run(options, folder) -> int:
    if not re.fullmatch(r"[a-z0-9][a-z0-9-]{0,39}", options.name) or options.times < 1:
        raise Refused("a name is made of small letters, digits and hyphens, and --times starts at 1")
    model = one_model(options.cli, options.effort)
    lines = folder.read(f"script-{options.place}.json")
    many = f"{len(lines)} moments, {options.times} times each" if options.moments else f"{options.times} runs from {PLACES[options.place][0]} to {PLACES[options.place][1]}"
    print(f"{options.name}: {options.tag} with {options.cli}, {many}. Each may use {options.limit_tokens:,} tokens.\nThe program's provider gets the owner's mail, calendar and chats, as far as Kami reads them. It uses the subscription, and never a key or credits.")
    if not options.go:
        print("Nothing was started. Add --go to do it.")
        return 0
    binary, tag = tagged(options.tag)
    with folder.alone(options.name) as place:
        plan(place, {"kami": tag, "binary": binary_of(binary), "model": model["name"], "effort": model["effort"]})
        inbox = private.prepare(options.folder, options.client)
        if str(inbox.archive) != folder.read("about.json")["archive"]:
            raise Refused("the mail has been saved again since `prepare`; run `prepare` again")
        broken = run(folder, options.name, inbox, binary, lambda: cli.CLIModel(options.cli, options.effort), options.place,
                     times=options.times, moments=options.moments, tokens=options.limit_tokens, patience=PATIENCE)
    if broken:
        print(f"{broken} broke. The same command tries them again.")
    return 1 if broken else 0


def _judge(options, folder) -> int:
    found = {}
    with folder.alone(options.name) as place:
        try:
            benches = judge.benches(options.judge, place, options.judge_calls)
        except ValueError as error:
            raise Refused(str(error)) from None
        judge.first_that_can(benches, lambda bench: found.update(judged(folder, options.name, bench)))
    print(f"{len(found)} messages were judged.")
    return 0


def _mark(options, folder) -> int:
    server = marking(folder, page(folder))
    print("The page is open in your browser. Press Ctrl-C here when you are done.")
    webbrowser.open(server.address)
    with contextlib.closing(server.socket):
        server.serve_forever()
    return 0


def _report(options, folder) -> int:
    data = Comparison(folder, options.name).data()
    path = folder.private / "comparison.md"
    put(path, comparison(data))
    put(folder.path / "measured.json", data["measured"])
    print(json.dumps({"three": data["three"], "alone": data["alone"], "measured": data["measured"]}, indent=1))
    print(f"The examples are in {path}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
