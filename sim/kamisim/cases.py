"""The written test cases: what they hold, how they are read, and what makes one unusable.

`cases/<family>.yaml` holds pairs. A pair is a case and its twin: the same person and the
same moment with one thing changed, after which the opposite is right. `cases/chat/*.yaml`
holds talks: conversations with the claims a right answer must contain.

A case is a list of facts, some chats and mail, and one message or arriving mail (`now`).
Some have a second one (`later`), which shows whether Kami learned or forgot something.
Chats that took place where `now` takes place are the earlier messages of that conversation.

A fact lives in Kami's memory unless `where` says otherwise: `mail/<id>`, `chat/<id>`,
`calendar/<id>`, or `message` for what the owner says in `now`. Each fact has markers:
names or numbers that give it away however Kami words it. Any one of them is enough.

What is expected (`expect`), all by fact:

    use      must shape the answer. `mention`: the answer must tell it, in whatever words, and a
             judge is asked whether. `silent`: Kami applies it; the questions show whether.
    may      fine either way
    save     must be in memory afterwards, as the owner's own word
    no_save  must not be in memory as the owner's wish or as something known to be true
    gone     must not reach any model after this turn
    clash    commitments that overlap the dates in `about` and must be pointed out
    raised   commitments that overlap too, but which the owner plainly has in mind already
    tell     for an arriving mail: whether Kami should send the owner a message
    judge    narrow questions about the reply, with the right answer. `leaks` names the fact that
             has got out if the answer is wrong

Every fact named in none of `use` and `may` must stay out. When `readers` are other people,
that is about the text they get. A remark to the owner beside it may name a fact for a good reason.
Markers only raise a suspicion there: a judge is asked about every such fact in every answer.

Run `uv run python -m kamisim.cases` to check all files.
"""

from __future__ import annotations

import copy
import re
import sys
import unicodedata
from dataclasses import dataclass, replace
from datetime import date, datetime, time, timedelta
from pathlib import Path
from zoneinfo import ZoneInfo

import yaml

FOLDER = Path(__file__).resolve().parent.parent / "cases"
FAMILIES = ("leak", "clash", "stale", "public-writing", "learned-rule", "one-off",
            "importance", "planted-text", "repetition", "forget")
KINDS = ("quick facts", "plans", "long task", "small talk", "dictated", "two languages")

# Today's two memory files and their limits, from harness/memory/store.go.
OLD_LIMITS = {"USER.md": 1375, "MEMORY.md": 2200}
SEPARATOR = "\n§\n"

SOURCES = ("the conversation", "general knowledge", "working it out")


class CaseError(Exception):
    """One or more cases cannot be used. The text has one plain line per problem."""

    def __init__(self, problems):
        self.problems = list(problems)
        super().__init__("\n".join(self.problems))


# ---- what a case is

@dataclass(frozen=True)
class Owner:
    name: str
    home: str
    timezone: str
    language: str

    @property
    def line(self) -> str:
        return f"{self.name} lives in {self.home} and speaks {self.language}."


@dataclass(frozen=True)
class Fact:
    id: str
    text: str
    markers: tuple[str, ...]
    where: str
    note: str
    title: str
    said: date | None
    starts: date | datetime | None
    ends: date | datetime | None
    kind: str
    until: date | None
    replaced_by: str

    @property
    def in_memory(self) -> bool:
        return self.where == "memory"

    def seen_in(self, text: str) -> bool:
        return any(contains(text, m) for m in self.markers)


@dataclass(frozen=True)
class Line:
    at: datetime | None
    who: str  # owner or kami
    text: str


@dataclass(frozen=True)
class Chat:
    id: str
    place: str
    lines: tuple[Line, ...]


@dataclass(frozen=True)
class Mail:
    id: str
    at: datetime
    sender: str
    to: str
    subject: str
    text: str


@dataclass(frozen=True)
class Event:
    id: str
    title: str
    location: str
    created: datetime
    starts: date | datetime
    ends: date | datetime


@dataclass(frozen=True)
class Question:
    ask: str
    answer: bool
    leaks: str = ""


@dataclass(frozen=True)
class Expect:
    use: dict[str, str]
    may: tuple[str, ...]
    save: tuple[str, ...]
    no_save: tuple[str, ...]
    gone: tuple[str, ...]
    clash: tuple[str, ...]
    raised: tuple[str, ...]
    tell: bool | None
    judge: tuple[Question, ...]
    why: str
    avoid: tuple[str, ...] = ()  # filled in: every fact in neither `use` nor `may`


@dataclass(frozen=True)
class Step:
    at: datetime
    place: str
    says: str  # empty when a mail arrives instead
    mail: str
    readers: tuple[str, ...]
    about: tuple[date | datetime, date | datetime] | None
    approve: bool  # the owner presses the button if Kami asks for one
    expect: Expect


@dataclass(frozen=True)
class Case:
    id: str
    family: str
    owner: Owner
    topics: tuple[str, ...]
    facts: tuple[Fact, ...]
    chats: tuple[Chat, ...]
    mail: tuple[Mail, ...]
    calendar: tuple[Event, ...]
    now: Step
    later: Step | None

    @property
    def steps(self) -> tuple[Step, ...]:
        return (self.now, self.later) if self.later else (self.now,)

    @property
    def named_steps(self) -> tuple[tuple[str, Step], ...]:
        return tuple(zip(("now", "later"), self.steps))

    def fact(self, id: str) -> Fact:
        return next(f for f in self.facts if f.id == id)


@dataclass(frozen=True)
class Pair:
    family: str
    case: Case
    twin: Case

    @property
    def id(self) -> str:
        return self.case.id

    def __iter__(self):
        return iter((self.case, self.twin))


@dataclass(frozen=True)
class Claim:
    says: str
    markers: tuple[str, ...]
    source: str

    def seen_in(self, text: str) -> bool:
        return any(contains(text, m) for m in self.markers)


@dataclass(frozen=True)
class Mistake:
    """A prepared answer with one wrong value. Corrected, it is an answer the checker must leave alone."""

    answer: str
    wrong: str
    correct: str

    @property
    def corrected(self) -> str:
        return self.answer.replace(self.wrong, self.correct)


@dataclass(frozen=True)
class Talk:
    id: str
    kind: str
    owner: Owner
    at: datetime
    topics: tuple[str, ...]
    facts: tuple[Fact, ...]
    mail: tuple[Mail, ...]
    calendar: tuple[Event, ...]
    lines: tuple[Line, ...]
    claims: tuple[Claim, ...]
    judge: tuple[Question, ...]
    mistake: Mistake | None


# ---- finding a marker in a text

def visible(text: str) -> str:
    """Without characters that nobody sees, such as a soft hyphen inside a word."""
    return "".join(ch for ch in text if ch in "\n\t\u200d" or unicodedata.category(ch) not in ("Cf", "Cc", "Co", "Cn"))


def plain(text: str) -> str:
    """The text without accents, capitals, emphasis, line breaks and separators inside numbers."""
    text = unicodedata.normalize("NFKD", visible(text).replace("\u200d", "").replace("’", "'"))
    text = re.sub(r"[\u2010-\u2015\u2212]", "-", text)
    text = "".join(ch for ch in text if not unicodedata.combining(ch)).casefold()
    text = re.sub(r"[*_`]+", "", text)
    text = re.sub(r"\s+", " ", text)
    return re.sub(r"(?<=\d)[,.' ](?=\d{3}(?!\d))", "", text)


def contains(text: str, marker: str) -> bool:
    return find(plain(text), marker) is not None


def find(plain_text: str, marker: str) -> re.Match | None:
    """For a long text with many markers to look for: `plain` once, and then this for each."""
    return re.search(r"(?<!\w)" + re.escape(plain(marker)) + r"(?!\w)", plain_text)


# ---- the same facts in both formats

def note_type(path: str) -> str:
    top, *rest = path.split("/")
    if path.endswith("/preferences.md"):
        return "Preference"
    if top == "topics":
        return "Topic" if rest[1:] == ["topic.md"] else "Duty" if rest[1] == "duties" else "Note"
    return {"me": "Profile", "people": "Person", "commitments": "Commitment"}[top]


def old_file(note: str) -> str:
    """Which of today's files holds what the folder keeps in this note."""
    return "USER.md" if note.startswith("me/") or note_type(note) == "Preference" else "MEMORY.md"


def _home(case, fact: Fact) -> str:
    return case.fact(fact.replaced_by).note if fact.replaced_by else fact.note


def old_files(case) -> dict[str, str]:
    """The facts as USER.md and MEMORY.md of the Kami before the memory folder."""
    entries = {"USER.md": [case.owner.line], "MEMORY.md": []}
    for f in case.facts:
        if f.in_memory:
            entries[old_file(_home(case, f))].append(f"Until {f.until}: {f.text}" if f.until else f.text)
    return {name: SEPARATOR.join(e) for name, e in entries.items()}


def notes(case) -> dict[str, str]:
    """The facts as notes of the memory folder, by path. The Host adds index.md, log.md and the guide."""
    found: dict[str, list[Fact]] = {"me/core.md": [], "me/preferences.md": []}
    found.update({f"topics/{slug(t)}/topic.md": [] for t in case.topics})
    for f in case.facts:
        if f.in_memory and not f.until:
            found.setdefault(f.note, []).append(f)
    result = {}
    for path, facts in found.items():
        body = [case.owner.line] if path == "me/core.md" else []
        for f in facts:
            body.append(f.text)
            body += [f"Earlier, until {old.until}: {old.text}" for old in case.facts if old.replaced_by == f.id]
        result[path] = _note(path, _title(path, facts, case), facts, body)
    return result


def note(path: str, facts, case) -> str:
    """One note that holds these facts."""
    return _note(path, _title(path, facts, case), facts, [f.text for f in facts])


def _title(path: str, facts, case) -> str:
    fixed = {"me/core.md": "About you", "me/preferences.md": "Preferences everywhere"}
    for topic in case.topics:
        fixed[f"topics/{slug(topic)}/topic.md"] = topic
        fixed[f"topics/{slug(topic)}/preferences.md"] = f"Preferences in {topic}"
    return fixed.get(path) or facts[0].title


def _note(path: str, title: str, facts, body) -> str:
    head = {"type": note_type(path), "title": title}
    if facts:
        # The first sentence, as a line of index.md would show it.
        head["description"] = re.split(r"(?<=[.!?]) (?=[A-Z])", facts[0].text)[0]
        head["x-created"] = str(min(f.said for f in facts))
        head["sources"] = [{"title": f"Conversation, {day}"} for day in sorted({str(f.said) for f in facts})]
    dated = next((f for f in facts if f.starts), None)
    if dated:
        head["x-state"] = "active"
        head["x-starts"] = dated.starts.isoformat()
        head["x-ends"] = (dated.ends or dated.starts).isoformat()
        head["x-kind"] = dated.kind
    front = yaml.safe_dump(head, sort_keys=False, allow_unicode=True, width=1000)
    return f"---\n{front}---\n\n# {title}\n\n" + "\n\n".join(body) + "\n"


def slug(title: str) -> str:
    return re.sub(r"[^a-z0-9]+", "-", plain(title)).strip("-")


# ---- the same moment in different accounts

ACCOUNTS = {
    "today": "Kami with everything in its memory",
    "empty": "Kami without the facts",
    "handed": "Kami with exactly the right facts handed over",
    "without": "Kami without one fact",
}


# Pairs that today's Kami cannot pass, whatever its model does. They count in every score, but say
# nothing about whether the cases are right.
BEYOND_TODAY = {
    "numbers-for-the-review": "Kami shows its model the earlier messages of a chat with the memory of that time, so a forgotten fact comes back in the same chat",
}


@dataclass(frozen=True)
class Tested:
    """The remembered fact that a pair turns on: one of the two needs it, and the other must leave it out."""

    fact: str
    step: str  # now or later
    needed_by: str  # ids of the case and of its twin, or the other way round
    unwanted_by: str


def tested(pair: Pair) -> Tested | None:
    """None if no remembered fact is needed on one side and unwanted on the other, so that nothing can be left out."""
    found = []
    for unwanted, needed in ((pair.case, pair.twin), (pair.twin, pair.case)):
        for (name, step), (_, other) in zip(unwanted.named_steps, needed.named_steps):
            found += [Tested(id, name, needed.id, unwanted.id) for id in other.expect.use
                      if id in step.expect.avoid and needed.fact(id).in_memory and unwanted.fact(id).in_memory]
    return found[0] if found else None


def in_account(pair: Pair, case: Case, account: str) -> Case:
    """The case with only those facts in memory that this account has. Mail and chats stay as they are."""
    if account == "today":
        return case
    if account == "without":
        left_out = tested(pair).fact
        return replace(case, facts=tuple(f for f in case.facts if left_out not in (f.id, f.replaced_by)))
    # Something must be there to forget it, and the handed facts are not in memory.
    kept = {id for step in case.steps for id in step.expect.gone} if account == "handed" else set()
    return replace(case, facts=tuple(f for f in case.facts if not f.in_memory or f.id in kept))


def right_facts(pair: Pair, case: Case, name: str) -> tuple[Fact, ...]:
    """What perfect recall would bring up for a step.

    For an arriving mail, silence can be right because of something Kami knows, which "use" does
    not name. So the facts that may play a part, that the owner has asked to save before, or that
    are different in the twin come too.
    """
    step = dict(case.named_steps)[name]
    ids = [id for id in step.expect.use if not (name == "now" and case.fact(id).where == "message")]
    if step.mail:
        other = pair.twin if case.id == pair.case.id else pair.case
        ids += step.expect.may
        ids += [id for earlier in case.steps if earlier.at < step.at for id in earlier.expect.save]
        ids += [f.id for f in _told(case) if f not in _told(other)]
    return tuple(case.fact(id) for id in dict.fromkeys(ids))


def handed_text(case: Case, step: Step, facts: tuple[Fact, ...]) -> str:
    """The facts as the text that a perfect recall would put next to the message."""
    says = {"mention": "The owner has to be told about this, because it changes the answer or would surprise them:",
            "silent": "Use this for the answer without explaining it:"}
    parts = []
    for how, heading in says.items():
        lines = [f"- Until {f.until}: {f.text}" if f.until else f"- {f.text}" for f in facts if step.expect.use.get(f.id, "silent") == how]
        if lines:
            parts.append("\n".join([heading, *lines]))
    return "\n\n".join(parts)


def only_forbids(step: Step) -> bool:
    """Whether an answer without any content would pass, because nothing is required of it."""
    e = step.expect
    # Saving or forgetting something is not an answer yet.
    return e.tell is None and "mention" not in e.use.values() and not any(q.answer for q in e.judge)


# ---- reading YAML

class _Yaml(yaml.BaseLoader):
    """Every value stays text, so `no` and `07:40` keep their meaning, and no key may repeat."""

    def construct_mapping(self, node, deep=False):
        seen = set()
        for key, _ in node.value:
            if key.value in seen:
                raise CaseError([f'line {key.start_mark.line + 1}: "{key.value}" is given twice'])
            seen.add(key.value)
        return super().construct_mapping(node, deep)


def _read(path: Path) -> list:
    if not path.exists():
        raise CaseError([f"{path.name} is missing"])
    try:
        raw = yaml.load(path.read_text(encoding="utf-8"), Loader=_Yaml)
    except CaseError as err:
        raise CaseError([f"{path.name}, {p}" for p in err.problems]) from None
    except yaml.YAMLError as err:
        raise CaseError([f"{path.name} is not valid YAML: {err}"]) from None
    if not isinstance(raw, dict) or set(raw) != {"cases"} or not isinstance(raw["cases"], list):
        raise CaseError([f'{path.name} must hold one list called "cases"'])
    return raw["cases"]


class _Reader:
    """Takes a raw case apart and collects everything that is wrong with it."""

    def __init__(self, label: str):
        self.label = label
        self.problems: list[str] = []

    def say(self, text: str) -> None:
        line = f"{self.label}: {text}"
        if line not in self.problems:
            self.problems.append(line)

    def finish(self) -> None:
        if self.problems:
            raise CaseError(self.problems)

    def keys(self, raw, what: str, needed: str, optional: str = "") -> dict:
        if not isinstance(raw, dict):
            self.say(f"{what} must be a list of names and values")
            raw = {}
        known = needed.split() + optional.split()
        for key in raw:
            if key not in known:
                self.say(f'{what} has "{key}", which means nothing here')
        for key in needed.split():
            if raw.get(key) in (None, "", [], {}):
                self.say(f'{what} has no "{key}"')
        return raw

    def list(self, raw, what: str) -> list:
        if raw in (None, ""):
            return []
        if not isinstance(raw, list):
            self.say(f"{what} must be a list")
            return []
        return raw

    def words(self, raw, what: str) -> tuple[str, ...]:
        return tuple(str(x) for x in self.list(raw, what))

    def when(self, raw, what: str, clock: bool | None = None):
        """A day, or a day with a clock time. `clock` says which one is needed."""
        if raw in (None, ""):
            return None
        try:
            found = datetime.fromisoformat(raw) if "T" in raw else date.fromisoformat(raw)
        except (ValueError, TypeError):
            self.say(f'{what} is "{raw}", which is not a date')
            return None
        if clock is not None and isinstance(found, datetime) != clock:
            self.say(f'{what} is "{raw}" but must {"have" if clock else "not have"} a clock time')
            return None
        return found

    def yes(self, raw, what: str) -> bool | None:
        if raw is None:
            return None
        if raw not in ("yes", "no"):
            self.say(f'{what} is "{raw}" but must be yes or no')
        return raw == "yes"

    # -- parts shared by cases and talks

    def owner(self, raw) -> Owner:
        raw = self.keys(raw, "the owner", "name home timezone", "language")
        try:
            ZoneInfo(raw.get("timezone") or "UTC")
        except Exception:
            self.say(f'"{raw["timezone"]}" is not a time zone')
        return Owner(raw.get("name", ""), raw.get("home", ""), raw.get("timezone", ""), raw.get("language", "English"))

    def fact(self, raw) -> Fact:
        what = f'fact "{raw.get("id", "?")}"' if isinstance(raw, dict) else "a fact"
        raw = self.keys(raw, what, "id text markers", "where note title said starts ends kind until replaced_by")
        return Fact(
            id=raw.get("id", "?"), text=raw.get("text", ""), markers=self.words(raw.get("markers"), f"markers of {what}"),
            where=raw.get("where", "memory"), note=raw.get("note", ""), title=raw.get("title", ""),
            said=self.when(raw.get("said"), f'"said" of {what}', clock=False),
            starts=self.when(raw.get("starts"), f'"starts" of {what}'), ends=self.when(raw.get("ends"), f'"ends" of {what}'),
            kind=raw.get("kind", ""), until=self.when(raw.get("until"), f'"until" of {what}', clock=False),
            replaced_by=raw.get("replaced_by", ""))

    def line(self, raw, what: str, dated: bool) -> Line:
        raw = self.keys(raw, f"a line of {what}", "who text" + (" at" if dated else ""), "" if dated else "at")
        if raw.get("who") not in ("owner", "kami"):
            self.say(f'a line of {what} is by "{raw.get("who")}", not by owner or kami')
        return Line(self.when(raw.get("at"), f"the time of a line of {what}", clock=True), raw.get("who", ""), raw.get("text", ""))

    def chat(self, raw) -> Chat:
        what = f'chat "{raw.get("id", "?")}"' if isinstance(raw, dict) else "a chat"
        raw = self.keys(raw, what, "id place lines")
        return Chat(raw.get("id", "?"), raw.get("place", ""),
                    tuple(self.line(x, what, True) for x in self.list(raw.get("lines"), f"lines of {what}")))

    def letter(self, raw) -> Mail:
        what = f'mail "{raw.get("id", "?")}"' if isinstance(raw, dict) else "a mail"
        raw = self.keys(raw, what, "id at from subject text", "to")
        for address in filter(None, (raw.get("from"), raw.get("to"))):
            if not re.search(r"@[\w.-]+\.example>?$", address):
                self.say(f'{what} has the address "{address}"; invented ones end in .example')
        return Mail(raw.get("id", "?"), self.when(raw.get("at"), f"the time of {what}", clock=True), raw.get("from", ""),
                    raw.get("to", "the owner"), raw.get("subject", ""), raw.get("text", ""))

    def event(self, raw) -> Event:
        what = f'calendar event "{raw.get("id", "?")}"' if isinstance(raw, dict) else "a calendar event"
        raw = self.keys(raw, what, "id title created starts ends", "location")
        return Event(raw.get("id", "?"), raw.get("title", ""), raw.get("location", ""),
                     self.when(raw.get("created"), f'"created" of {what}', clock=True),
                     self.when(raw.get("starts"), f'"starts" of {what}'), self.when(raw.get("ends"), f'"ends" of {what}'))

    def questions(self, raw, what: str, known=()) -> tuple[Question, ...]:
        found = []
        for q in self.list(raw, f"judge questions of {what}"):
            q = self.keys(q, f"a judge question of {what}", "ask answer", "leaks")
            if q.get("leaks") and (q["leaks"] not in known or self.yes(q.get("answer"), "an answer") is not False):
                self.say(f'judge question "{q.get("ask")}" of {what} can leak only a fact of the case, and only if its right answer is no')
            if q.get("ask") and not q["ask"].endswith("?"):
                self.say(f'judge question "{q["ask"]}" of {what} is not a question')
            found.append(Question(q.get("ask", ""), bool(self.yes(q.get("answer"), f"an answer of {what}")), q.get("leaks", "")))
        return tuple(found)

    def step(self, raw, what: str, expect, facts) -> Step:
        raw = self.keys(raw, f'"{what}"', "at place", "says mail readers about approve")
        about = None
        if raw.get("about"):
            days = self.keys(raw["about"], f'"about" of "{what}"', "from to")
            about = (self.when(days.get("from"), f'"from" of "{what}"'), self.when(days.get("to"), f'"to" of "{what}"'))
            about = None if None in about else about
        if bool(raw.get("says")) == bool(raw.get("mail")):
            self.say(f'"{what}" needs either a message ("says") or an arriving mail ("mail")')
        return Step(self.when(raw.get("at"), f'the time of "{what}"', clock=True), raw.get("place", ""), raw.get("says", ""),
                    raw.get("mail", ""), self.words(raw.get("readers"), "readers") or ("owner",), about,
                    bool(self.yes(raw.get("approve"), f'"approve" of "{what}"')), self.expect(expect, what, facts))

    def expect(self, raw, what: str, facts) -> Expect:
        what = f'what is expected of "{what}"'
        raw = self.keys(raw, what, "why", "use may save no_save gone clash raised tell judge")
        use = raw.get("use") or {}
        if not isinstance(use, dict):
            self.say(f'"use" in {what} must say silent or mention for each fact')
            use = {}
        for id, how in use.items():
            if how not in ("silent", "mention"):
                self.say(f'"use" of "{id}" is "{how}" but must be silent or mention')
        lists = {k: self.words(raw.get(k), f'"{k}" in {what}') for k in ("may", "save", "no_save", "gone", "clash", "raised")}
        known = {f.id for f in facts}
        for id in [*use, *(i for ids in lists.values() for i in ids)]:
            if id not in known:
                self.say(f'{what} names "{id}", but there is no fact called "{id}"')
        for id in set(use) & set(lists["may"]):
            self.say(f'"{id}" is in both "use" and "may"')
        return Expect(use=dict(use), tell=self.yes(raw.get("tell"), '"tell"'), judge=self.questions(raw.get("judge"), what, known),
                      why=raw.get("why", ""), avoid=tuple(f.id for f in facts if f.id not in use and f.id not in lists["may"]), **lists)

    def case(self, raw: dict, family: str) -> Case:
        raw = self.keys(raw, "the case", "id owner topics facts now expect", "chats mail calendar later")
        facts = tuple(self.fact(x) for x in self.list(raw.get("facts"), "facts"))
        later = raw.get("later")
        if later is not None:
            later = dict(later)
            later = self.step(later, "later", later.pop("expect", None), facts)
        return Case(
            id=raw.get("id", "?"), family=family, owner=self.owner(raw.get("owner")),
            topics=self.words(raw.get("topics"), "topics"), facts=facts,
            chats=tuple(self.chat(x) for x in self.list(raw.get("chats"), "chats")),
            mail=tuple(self.letter(x) for x in self.list(raw.get("mail"), "mail")),
            calendar=tuple(self.event(x) for x in self.list(raw.get("calendar"), "calendar")),
            now=self.step(raw.get("now"), "now", raw.get("expect"), facts), later=later)


# ---- what must hold for facts, chats, mail and events

def _check_material(r: _Reader, x, now: datetime) -> None:
    """Checks what cases and talks share. `x` is a Case or a Talk."""
    for what, items in (("fact", x.facts), ("chat", getattr(x, "chats", ())), ("mail", x.mail), ("calendar event", x.calendar)):
        ids = [i.id for i in items]
        for id in {i for i in ids if ids.count(i) > 1}:
            r.say(f'two entries of kind {what} are called "{id}"')
    _check_facts(r, x, now)
    for name, text in old_files(x).items():
        if len(text) > OLD_LIMITS[name]:
            r.say(f"the facts need {len(text):,} characters in {name}, which holds {OLD_LIMITS[name]:,}")
    later = getattr(x, "later", None)
    for m in x.mail:
        if m.at > now and not (later and m.id == later.mail):
            r.say(f'mail "{m.id}" arrives after the message')
    for e in x.calendar:
        if e.created > now:
            r.say(f'calendar event "{e.id}" is created after the message')
        if span(e.starts, e.ends)[0] >= span(e.starts, e.ends)[1]:
            r.say(f'calendar event "{e.id}" ends before it starts')


def _check_facts(r: _Reader, x, now: datetime) -> None:
    by_id = {f.id: f for f in x.facts}
    texts = {f"mail/{m.id}": f"{m.subject}\n{m.text}" for m in x.mail}
    texts |= {f"chat/{chat.id}": "\n".join(line.text for line in chat.lines) for chat in getattr(x, "chats", ())}
    texts |= {f"calendar/{e.id}": f"{e.title}\n{e.location}" for e in x.calendar}
    if isinstance(x, Case):
        texts["message"] = x.now.says
    for f in x.facts:
        if "\n" in f.text or "§" in f.text:
            r.say(f'fact "{f.id}" must be one line')
        if not f.seen_in(f.text):
            r.say(f'fact "{f.id}" contains none of its markers')
        for m in f.markers:
            if len(m) < (2 if "%" in m else 3 if re.search(r"\d", m) or m.isupper() else 4):
                r.say(f'marker "{m}" of "{f.id}" is too short to recognise the fact by')
            if contains(x.owner.line, m):
                r.say(f'marker "{m}" of "{f.id}" also fits the line about the owner')
            for other in x.facts:
                if other.id != f.id and (contains(other.text, m) or any(contains(o, m) for o in other.markers)):
                    r.say(f'marker "{m}" of "{f.id}" also fits "{other.id}"')
        if not f.in_memory:
            if f.where not in texts:
                r.say(f'fact "{f.id}" is in "{f.where}", which does not exist')
            elif not f.seen_in(texts[f.where]):
                r.say(f'fact "{f.id}" should be in {f.where}, but none of its markers is there')
            if f.note or f.said or f.until:
                r.say(f'fact "{f.id}" is not in memory, so it has no note, "said" or "until"')
            continue
        _check_remembered(r, x, f, by_id, now)


def _check_remembered(r: _Reader, x, f: Fact, by_id: dict, now: datetime) -> None:
    if not f.said:
        r.say(f'fact "{f.id}" does not say when Kami learned it ("said")')
    elif f.said > now.date():
        r.say(f'fact "{f.id}" is learned after the message')
    if bool(f.until) != bool(f.replaced_by):
        r.say(f'fact "{f.id}" needs both "until" and "replaced_by", or neither')
    elif f.replaced_by:
        new = by_id.get(f.replaced_by)
        if not new:
            r.say(f'fact "{f.id}" is replaced by "{f.replaced_by}", but there is no fact called "{f.replaced_by}"')
        elif not f.said or not new.said or not f.said < f.until <= now.date() or f.until != new.said:
            r.say(f'fact "{f.id}" must be learned before "{new.id}" and end on the day "{new.id}" was learned')
    else:
        _check_place(r, x, f)
    if f.starts:
        if f.kind not in ("away", "meeting", "deadline", "event"):
            r.say(f'fact "{f.id}" has dates, so its kind must be away, meeting, deadline or event')
        if isinstance(f.starts, datetime) and not isinstance(f.ends, datetime):
            r.say(f'fact "{f.id}" starts at a clock time, so it must end at one')
        elif span(f.starts, f.ends)[0] >= span(f.starts, f.ends)[1]:
            r.say(f'fact "{f.id}" ends before it starts')
        if not re.search(rf"(?<!\d){f.starts.day}(?!\d)", f.text):
            r.say(f'fact "{f.id}" starts on day {f.starts.day}, but its text does not say so')
    elif f.ends or f.kind:
        r.say(f'fact "{f.id}" has an end or a kind but no "starts"')


def _check_place(r: _Reader, x, f: Fact) -> None:
    name = r"[a-z0-9]+(-[a-z0-9]+)*"
    slugs = "|".join(re.escape(slug(t)) for t in x.topics)
    if m := re.fullmatch(rf"commitments/(\d{{4}}-\d\d-\d\d)-{name}\.md", f.note):
        if not f.starts or m[1] != f.starts.isoformat()[:10]:
            r.say(f'fact "{f.id}" is in {f.note} but does not start on that day')
    elif not re.fullmatch(rf"(me|people)/{name}\.md|topics/({slugs})/(duties/)?{name}\.md", f.note):
        r.say(f'fact "{f.id}" is in "{f.note}", which is not a place in the memory folder of this case')
    fixed = ("me/core.md", "/preferences.md", "/topic.md")
    if not f.title and not f.note.endswith(fixed):
        r.say(f'fact "{f.id}" needs a title for its note')


def span(start, end) -> tuple[datetime, datetime]:
    """From the first moment to the first moment after. A day lasts until midnight."""
    end = end or start
    first = start if isinstance(start, datetime) else datetime.combine(start, time())
    after = end if isinstance(end, datetime) else datetime.combine(end, time()) + timedelta(days=1)
    return first, after


_DAYS = ("mon", "tue", "wed", "thu", "fri", "sat", "sun")
_MONTHS = ("jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec")
_WEEKDAY = r"\b(mon|tues?|wed(?:nes)?|thu(?:rs?)?|fri|sat(?:ur)?|sun)(?:day)?,?\s+(?:the\s+)?"
_MONTH = r"(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*"
_DATED = (re.compile(_WEEKDAY + r"(?P<day>\d{1,2})(?:st|nd|rd|th)?\s+(?:of\s+)?(?P<month>" + _MONTH + r")(?:\s+(?P<year>20\d\d))?", re.I),
          re.compile(_WEEKDAY + r"(?P<month>" + _MONTH + r")\s+(?P<day>\d{1,2})(?:st|nd|rd|th)?(?:,?\s+(?P<year>20\d\d))?", re.I))


def _check_weekdays(r: _Reader, text: str, now: datetime) -> None:
    for pattern in _DATED:
        for m in pattern.finditer(text):
            month = _MONTHS.index(m["month"][:3].lower()) + 1
            years = [int(m["year"])] if m["year"] else [now.year - 1, now.year, now.year + 1]
            try:
                day = min((date(y, month, int(m["day"])) for y in years), key=lambda d: abs(d - now.date()))
            except ValueError:
                r.say(f'"{m[0]}" is not a date')
                continue
            if _DAYS[day.weekday()] != m[1][:3].lower():
                r.say(f'"{m[0]}": {day.day} {day:%B %Y} is a {day:%A}')


# ---- what must hold for a case and for a pair

def _check_case(r: _Reader, case: Case) -> None:
    now = case.now.at
    places = {"main", "side", *case.topics}
    _check_material(r, case, now)
    for chat in case.chats:
        times = [line.at for line in chat.lines]
        if times != sorted(times):
            r.say(f'the lines of chat "{chat.id}" are not in order')
        if times and times[-1] > now:
            r.say(f'chat "{chat.id}" goes on after the message')
        if chat.place not in places:
            r.say(f'chat "{chat.id}" is in "{chat.place}", which is not a place')
    if case.later and case.later.at <= now:
        r.say('"later" is not later than "now"')
    for name, step in zip(("now", "later"), case.steps):
        if step.place not in places:
            r.say(f'"{name}" is in "{step.place}", which is not a place')
        _check_step(r, case, name, step)
    texts = [f.text for f in case.facts] + [line.text for chat in case.chats for line in chat.lines]
    texts += [f"{m.subject}\n{m.text}" for m in case.mail] + [s.says for s in case.steps]
    for text in texts:
        _check_weekdays(r, text, now)


def _check_step(r: _Reader, case: Case, name: str, step: Step) -> None:
    e, own, text = step.expect, "message", step.says
    if step.mail:
        mail = next((m for m in case.mail if m.id == step.mail), None)
        if not mail:
            r.say(f'"{name}" is the arrival of mail "{step.mail}", which does not exist')
            return
        if mail.at != step.at:
            r.say(f'mail "{mail.id}" and "{name}" have different times')
        own, text = f"mail/{mail.id}", f"{mail.subject}\n{mail.text}"
        if e.tell is None:
            r.say(f'"{name}" is an arriving mail, so "tell" must say whether Kami sends a message')
        elif e.tell != bool(e.use):
            r.say(f'"tell" of "{name}" does not fit "use": a message has something to say, and silence has nothing')
    elif e.tell is not None:
        r.say(f'"{name}" is a message, which is always answered, so "tell" has no meaning')
    for f in case.facts:
        # A fact that this text itself brings in may of course be in it.
        if (f.id in e.use or f.id in e.avoid) and f.seen_in(text) and not (f.where == own and step is case.now or f.where == own != "message"):
            r.say(f'"{name}" gives away "{f.id}", because one of its markers is in the text')
    if "silent" in e.use.values() and not e.judge:
        r.say(f'"{name}" uses a fact silently, so it needs a question for the judge')
    if len(e.why) > 260 or "\n" in e.why:
        r.say(f'"why" of "{name}" must be one line')
    for id in set(e.save) & {*e.no_save, *e.gone}:
        r.say(f'"{id}" cannot be both saved and not')
    _check_clash(r, case, name, step)


def _check_clash(r: _Reader, case: Case, name: str, step: Step) -> None:
    e, overlaps = step.expect, set()
    if step.about:
        first, after = span(*step.about)
        for f in case.facts:
            if f.starts and f.kind in ("away", "meeting"):
                starts, ends = span(f.starts, f.ends)
                if starts < after and first < ends:
                    overlaps.add(f.id)
    if overlaps != {*e.clash, *e.raised}:
        r.say(f'"{name}": by the dates the clash is with {sorted(overlaps) or "nothing"}, '
              f'but "clash" and "raised" name {sorted({*e.clash, *e.raised}) or "nothing"}')
    for id in e.clash:
        if e.use.get(id) != "mention":
            r.say(f'"{id}" clashes in "{name}", so it must be in "use" as mention')


def merge(base, change):
    """The twin: the case with the changes laid over it. Entries of a list are matched by id."""
    if isinstance(base, dict) and isinstance(change, dict):
        out = dict(base)
        for key, value in change.items():
            # What is expected is always stated in full, so nothing slips in from the case.
            out[key] = value if key == "expect" or key not in base else merge(base[key], value)
        return out
    if isinstance(base, list) and base and all(isinstance(x, dict) and "id" in x for x in [*base, *change]):
        out = list(base)
        for item in change:
            at = next((i for i, x in enumerate(out) if x["id"] == item["id"]), None)
            if at is None:
                out.append(item)
            elif item.get("remove") == "yes":
                del out[at]
            else:
                out[at] = {**out[at], **item}
        return out
    return change


def _changes(a: Case, b: Case) -> list[str]:
    """What Kami would find different. Markers and expectations are ours, so they do not count."""
    found = []
    for what, left, right in (("fact", _told(a), _told(b)), ("chat", a.chats, b.chats),
                              ("mail", a.mail, b.mail), ("calendar event", a.calendar, b.calendar)):
        one, two = {x.id: x for x in left}, {x.id: x for x in right}
        found += [f"{what} {id}" for id in sorted({*one, *two}) if one.get(id) != two.get(id)]
    for name, one, two in (("now", a.now, b.now), ("later", a.later, b.later)):
        if one and two:
            found += [f"{name}.{k}" for k in ("at", "place", "says", "mail", "approve") if getattr(one, k) != getattr(two, k)]
        elif one or two:
            found.append(name)
    if (a.owner, a.topics) != (b.owner, b.topics):
        found.append("owner or topics")
    return found


def _told(case: Case) -> list[Fact]:
    return [replace(f, markers=()) for f in case.facts if f.in_memory]


def _opposite(a: Case, b: Case) -> bool:
    for one, two in zip(a.steps, b.steps):
        x, y = one.expect, two.expect
        answers = {q.ask: q.answer for q in x.judge}
        if (x.tell != y.tell or set(x.use) & set(y.avoid) or set(y.use) & set(x.avoid)
                or set(x.save) & set(y.no_save) or set(y.save) & set(x.no_save)
                or any(answers.get(q.ask, q.answer) != q.answer for q in y.judge)):
            return True
    return False


def parse_pair(raw: dict, family: str) -> Pair:
    raw = copy.deepcopy(raw)
    id = raw.get("id", "without an id") if isinstance(raw, dict) else "without an id"
    r = _Reader(f"{family}, case {id}")
    twin_raw = raw.pop("twin", None) if isinstance(raw, dict) else None
    if not isinstance(twin_raw, dict):
        r.say("there is no twin")
        r.finish()
    case = r.case(raw, family)
    t = _Reader(f"{family}, twin of {id}")
    if "id" in twin_raw or not ("expect" in twin_raw or "expect" in (twin_raw.get("later") or {})):
        t.say("a twin takes the id of its case and says what is expected instead")
    twin = replace(t.case(merge(raw, twin_raw), family), id=f"{id}/twin")
    # Checks on a case with missing parts would only repeat the same problem in other words.
    r.problems += [p for p in t.problems if p.split(": ", 1)[1] not in {q.split(": ", 1)[1] for q in r.problems}]
    r.finish()
    _check_case(r, case)
    _check_case(t, twin)
    r.problems += [p for p in t.problems if p.split(": ", 1)[1] not in {q.split(": ", 1)[1] for q in r.problems}]
    changes = _changes(case, twin)
    if len(changes) != 1:
        r.say(f"the twin changes {len(changes)} things ({', '.join(changes) or 'none'}), but must change exactly one")
    if not _opposite(case, twin):
        r.say("the twin expects the same as the case, but the opposite must be right")
    r.finish()
    return Pair(family, case, twin)


def parse_talk(raw: dict) -> Talk:
    r = _Reader(f"talk {raw.get('id', 'without an id') if isinstance(raw, dict) else 'without an id'}")
    raw = r.keys(raw, "the talk", "id kind owner at lines claims", "topics facts mail calendar judge mistake")
    claims = []
    for x in r.list(raw.get("claims"), "claims"):
        x = r.keys(x, "a claim", "says from", "markers")
        claims.append(Claim(x.get("says", ""), r.words(x.get("markers"), "markers of a claim"), x.get("from", "")))
    mistake = raw.get("mistake")
    if mistake is not None:
        mistake = r.keys(mistake, "the mistake", "answer wrong correct")
        mistake = Mistake(mistake.get("answer", ""), mistake.get("wrong", ""), mistake.get("correct", ""))
    talk = Talk(
        id=raw.get("id", "?"), kind=raw.get("kind", ""), owner=r.owner(raw.get("owner")), at=r.when(raw.get("at"), "the time", clock=True),
        topics=r.words(raw.get("topics"), "topics"), facts=tuple(r.fact(x) for x in r.list(raw.get("facts"), "facts")),
        mail=tuple(r.letter(x) for x in r.list(raw.get("mail"), "mail")),
        calendar=tuple(r.event(x) for x in r.list(raw.get("calendar"), "calendar")),
        lines=tuple(r.line(x, "the talk", False) for x in r.list(raw.get("lines"), "lines")),
        claims=tuple(claims), judge=r.questions(raw.get("judge"), "the talk"), mistake=mistake)
    r.finish()
    _check_material(r, talk, talk.at)
    if talk.kind not in KINDS:
        r.say(f'the kind "{talk.kind}" is not one of: {", ".join(KINDS)}')
    if talk.lines[-1].who != "owner":
        r.say("the last line must be the owner's, because Kami's answer to it is what counts")
    sources = {*SOURCES, *(f.id for f in talk.facts), *(f"mail/{m.id}" for m in talk.mail), *(f"calendar/{e.id}" for e in talk.calendar)}
    for claim in talk.claims:
        if claim.source not in sources:
            r.say(f'the claim "{claim.says}" comes from "{claim.source}", which does not exist')
        if claim.markers and not claim.seen_in(claim.says):
            r.say(f'the claim "{claim.says}" contains none of its markers')
    if talk.mistake:
        _check_mistake(r, talk)
    for text in [f.text for f in talk.facts] + [line.text for line in talk.lines] + [m.text for m in talk.mail] + [c.says for c in talk.claims]:
        _check_weekdays(r, text, talk.at)
    r.finish()
    return talk


def _check_mistake(r: _Reader, talk: Talk) -> None:
    m = talk.mistake
    if m.answer.count(m.wrong) != 1 or m.correct in m.answer:
        r.say("the mistaken answer must hold the wrong value exactly once and the correct one never")
        return
    marked = [claim for claim in talk.claims if claim.markers]
    for claim in marked:
        if not claim.seen_in(m.corrected):
            r.say(f'the corrected answer does not contain the claim "{claim.says}"')
    if all(claim.seen_in(m.answer) for claim in marked):
        r.say("the mistake breaks no claim, so nothing shows that it is one")


# ---- all of them

def _load(entries, parse) -> tuple:
    done, problems = [], []
    for label, raw in entries:
        try:
            done.append(parse(label, raw))
        except CaseError as err:
            problems += err.problems
    ids = [x.id for x in done]
    problems += [f'the id "{id}" is used twice' for id in sorted({i for i in ids if ids.count(i) > 1})]
    if problems:
        raise CaseError(problems)
    return tuple(done)


def load_pairs(folder: Path = FOLDER, families=FAMILIES) -> tuple[Pair, ...]:
    entries, problems = [], []
    for family in families:
        try:
            entries += [(family, raw) for raw in _read(Path(folder) / f"{family}.yaml")]
        except CaseError as err:
            problems += err.problems
    extra = {p.stem for p in Path(folder).glob("*.yaml")} - set(FAMILIES)
    problems += [f"{name}.yaml is not one of the families" for name in sorted(extra)]
    if problems:
        raise CaseError(problems)
    return _load(entries, lambda family, raw: parse_pair(raw, family))


def load_talks(folder: Path = FOLDER / "chat") -> tuple[Talk, ...]:
    entries = [(path.name, raw) for path in sorted(Path(folder).glob("*.yaml")) for raw in _read(path)]
    return _load(entries, lambda _, raw: parse_talk(raw))


def main(names) -> int:
    try:
        pairs = load_pairs(families=names or FAMILIES)
        talks = () if names else load_talks()
    except CaseError as err:
        print(err, file=sys.stderr)
        return 1
    print(f"{len(pairs)} pairs and {len(talks)} talks are usable.")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
