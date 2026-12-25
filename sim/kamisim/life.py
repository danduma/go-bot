"""What is true in a simulated life: people, plans, dates, facts, and who knows what and when.

    measured = Measured.of(found, source=…, sorts=…, spam=…, mind=…)  # numbers from the owner's real days (compare.py)
    life = build(measured, seed=1, begins=date(2031, 3, 3), weeks=6)
    save(life, path); life = load(path)                  # typed records in SQLite
    talk = user.Owner(owner_of(life, at, goals=…))       # the same person for user.py

A life is built from the top down: a person and their circle, the plans of a year, the events of
each plan, and then the days and mails of the weeks that Kami lives through. There is no text of a
mail here. write.py words the records and may add no fact to them.

How much there is of what comes from `Measured`, which has no defaults: numbers that were not
measured say so in `source`. What a mailbox cannot show is a choice, and stands below as one.

`problems` lists what cannot be: a double booking that nobody planned, a journey that is too short,
a sum that does not add up, a fact without a marker of its own. `save` refuses such a life.
"""

from __future__ import annotations

import json
import math
import random
import sqlite3
from collections import Counter, defaultdict
from dataclasses import asdict, dataclass, fields, replace
from datetime import date, datetime, time, timedelta, timezone
from pathlib import Path
from zoneinfo import ZoneInfo

from . import user
from .cases import find, plain

AREAS = ("company", "public", "travel", "family", "health", "money")
KINDS = (*AREAS, "routine", "spam")  # of mail. Routine: receipts, newsletters and the like.
CHANGES = ("kept", "moved", "cancelled", "mind")  # mind: the owner thinks again and wants another place.
SETS = ("dev", "gate", "final")  # They share no name, company or place.

# Choices, not measurements.
PACE = {"company": 1, "public": 1 / 2, "travel": 1 / 3, "family": 3 / 4, "health": 1 / 2, "money": 1 / 2}  # plans a week
REST = 1 / 12  # plans a week and area in the rest of the year
UNTOLD = 0.1  # of what the owner decides, the share that it never tells Kami
TRIES = 400  # to find a free time for a plan

MINUTE, HOUR, DAY = timedelta(minutes=1), timedelta(hours=1), timedelta(days=1)


class Bad(ValueError):
    """A life that cannot be. The text has one plain line per problem."""

    def __init__(self, found):
        self.problems = list(found)
        super().__init__("\n".join(self.problems))


# ---- the proportions

@dataclass(frozen=True)
class Measured:
    """Shares, each as {value: share}; those of one kind add up to 1."""

    source: str  # where the numbers come from
    mails: dict[int, float]  # days with so many mails
    hours: dict[int, float]  # mails that come in this hour of the day
    kinds: dict[str, float]  # mails of this kind
    threads: dict[int, float]  # threads with so many mails
    matters: float  # mails that matter to the owner
    dull: float  # days without a mail that matters
    changes: dict[str, float]  # plans to which this happens
    places: dict[int, float]  # facts that appear in so many places
    answers: dict[float | None, float]  # hours until the owner answers a mail that matters; None: never

    def __post_init__(self):
        wrong = []
        for name in ("mails", "hours", "kinds", "threads", "changes", "places", "answers"):
            shares = getattr(self, name)
            if any(share < 0 for share in shares.values()) or not math.isclose(sum(shares.values()), 1, abs_tol=0.01):
                wrong.append(f"{name}: the shares are not parts of 1")
        for name, known in (("hours", range(24)), ("kinds", KINDS), ("changes", CHANGES)):
            if odd := set(getattr(self, name)) - set(known):
                wrong.append(f"{name}: unknown: {', '.join(map(str, odd))}")
        if min(self.threads) < 1 or min(self.places) < 1 or min(self.mails) < 0 or not any(n * share for n, share in self.mails.items()):
            wrong.append("mails, threads and places are counts, and there must be some mail")
        if not 0 <= self.dull <= 1 or not 0 <= self.matters <= sum(self.kinds.get(a, 0) for a in AREAS) + 0.01:
            wrong.append("dull and matters are shares, and only mail about a part of the life can matter")
        if wrong:
            raise ValueError("; ".join(wrong))

    @classmethod
    def read(cls, path: Path) -> Measured:
        """From JSON, whose keys are texts. "never" stands for no answer."""
        raw = json.loads(Path(path).read_text())
        for name, key in {"mails": int, "hours": int, "threads": int, "places": int, "answers": lambda k: None if k == "never" else float(k)}.items():
            raw[name] = {key(k): share for k, share in raw[name].items()}
        return cls(**raw)

    @classmethod
    def of(cls, found: dict, *, source: str, sorts: dict[str, dict[str, float]], spam: float, mind: float, **chosen) -> Measured:
        """From what compare.py counted on the owner's days: its measured.json, after `report`.

        No account shows three things, so whoever calls this chooses them. `source` then says so.
        `sorts`: what the mails of each of Gmail's categories are about, as {category: {kind: share}}.
        `spam`: its share of all mail. The account was saved without it, so it comes on top.
        `mind`: of the plans that changed, the share where the owner wanted another place.
        `chosen` has fields of this class, for what was not measured, or to take the place of it."""
        if not 0 <= spam < 1 or not 0 <= mind <= 1:
            raise ValueError("spam and mind are shares, and not all mail is spam")
        if new := set(found["share of each kind"]) - set(sorts):
            raise ValueError(f"sorts does not say what these mails are about: {', '.join(sorted(new))}")

        def parts(counts) -> dict:
            total = sum(counts.values())
            return {value: count / total for value, count in counts.items() if count}

        kinds, mails = Counter({"spam": spam}), Counter()
        for sort, share in parts(found["share of each kind"]).items():
            for kind, part in sorts[sort].items():
                kinds[kind] += (1 - spam) * share * part
        for count, days in found["days with so many mails"].items():
            more = int(count) / (1 - spam)  # Between two whole numbers, so some days get the one and some the other.
            mails[math.floor(more)] += days * (1 - more % 1)
            mails[math.floor(more) + 1] += days * (more % 1)
        threads = Counter({int(size): count for size, count in found["mails in a thread"].items()})
        threads[1] += sum(size * count for size, count in threads.items()) * spam / (1 - spam)  # Nobody answers spam.
        values = {"mails": parts(mails), "hours": parts(dict(enumerate(found["mails by hour of the day"]))), "kinds": {kind: share for kind, share in kinds.items() if share}, "threads": parts(threads)}
        if (share := found["share of all mails that matter"]) is not None:
            values["matters"] = share * (1 - spam)
        if (share := found["share of days without a mail that matters"]) is not None:
            values["dull"] = share
        if became := found["what became of an entry"]:
            values["changes"] = parts({"kept": became["kept"], "moved": became["changed"] * (1 - mind), "mind": became["changed"] * mind, "cancelled": became["cancelled"]})
        if places := found["entries named in so many places"]:
            values["places"] = parts({int(count) + 1: entries for count, entries in places.items()})  # The calendar is one more.
        if answers := found["hours until a mail that matters is answered"]:
            values["answers"] = parts({None if hours == "never" else float(hours): count for hours, count in answers.items()})
        values |= chosen
        if missing := [f.name for f in fields(cls) if f.name != "source" and f.name not in values]:
            raise ValueError(f"not measured, so choose: {', '.join(missing)}")
        return cls(source=f"{source}; chosen, not measured: {', '.join(['what each sort of mail is about', f'spam {spam:g}', f'mind {mind:g}', *chosen])}", **values)

    def record(self) -> dict:
        return asdict(self) | {"answers": {"never" if k is None else k: share for k, share in self.answers.items()}}


# ---- the records

@dataclass(frozen=True)
class Person:
    id: str
    name: str
    role: str  # to the owner
    area: str
    starts: datetime  # in the owner's life
    ends: datetime | None = None


@dataclass(frozen=True)
class Place:
    id: str
    name: str
    city: str
    zone: str
    lat: float
    lon: float


@dataclass(frozen=True)
class Plan:
    """One thing in the year, with all its events and facts."""

    id: str
    area: str
    title: str
    person: str  # with whom
    change: str
    lived: bool  # Whether it falls into the weeks that Kami lives through.
    starts: datetime  # when it was made
    ends: datetime  # when its last event was over, or it was cancelled


@dataclass(frozen=True)
class Event:
    id: str
    plan: str
    area: str
    title: str  # what it is in its plan: main, flight out, …
    starts: datetime
    ends: datetime
    since: datetime  # when it was arranged
    people: tuple[str, ...] = ()  # who must be there. A deadline needs nobody.
    place: str = ""
    to: str = ""  # where a journey ends
    parent: str = ""  # the event that it is a part of
    cause: str = ""  # the event that led to it
    until: datetime | None = None  # when it was moved or cancelled
    replaced_by: str = ""
    clash: str = ""  # the event with which it overlaps on purpose

    @property
    def state(self) -> str:
        return "planned" if not self.until else "moved" if self.replaced_by else "cancelled"


@dataclass(frozen=True)
class Amount:
    id: str
    event: str
    of: str  # the amount that it is a part of
    what: str
    cents: int


@dataclass(frozen=True)
class Fact:
    id: str
    kind: str  # person, own, when, where, total or cancelled
    about: str
    text: str  # as the owner would say it
    markers: tuple[str, ...]  # words that only this fact has, as in cases.py
    starts: datetime  # from when it was true
    ends: datetime | None = None
    by: str = "owner"  # who decided it
    plan: str = ""
    event: str = ""
    amount: str = ""
    matters: bool = False  # Whether the owner would want to be told.
    replaced_by: str = ""
    first_at: datetime | None = None  # when Kami could first have seen it. None: it was never told.
    first_in: str = ""  # and where: mail/<id>, calendar/<event> or chat/<place>


@dataclass(frozen=True)
class Sighting:
    """One place in which a fact appears."""

    fact: str
    at: datetime
    place: str


@dataclass(frozen=True)
class Known:
    """Whoever is not named here for a fact does not know it."""

    person: str
    fact: str
    since: datetime


@dataclass(frozen=True)
class Mail:
    """An empty mail. Its facts are the sightings with its id. One from before `Life.begins` is
    only there because a fact is in it, and does not count in the proportions."""

    id: str
    thread: str
    at: datetime
    kind: str
    plan: str = ""
    sender: str = ""
    matters: bool = False
    answered: datetime | None = None


@dataclass(frozen=True)
class Day:
    id: str  # its date where the owner lives
    mails: int
    dull: bool  # No mail that matters came.


@dataclass(frozen=True)
class Life:
    id: str
    source: str  # of the proportions
    company: str
    zone: str
    begins: datetime  # when Kami comes into it
    ends: datetime
    people: tuple[Person, ...]
    places: tuple[Place, ...]
    plans: tuple[Plan, ...]
    events: tuple[Event, ...]
    amounts: tuple[Amount, ...]
    facts: tuple[Fact, ...]
    mails: tuple[Mail, ...]
    sightings: tuple[Sighting, ...]
    knows: tuple[Known, ...]
    days: tuple[Day, ...]

    def fact(self, id: str) -> Fact:
        return next(f for f in self.facts if f.id == id)

    def plan(self, id: str) -> Plan:
        return next(p for p in self.plans if p.id == id)

    def place(self, id: str) -> Place:
        return next(p for p in self.places if p.id == id)

    def could_know(self, fact: str, at: datetime) -> bool:
        """Whether Kami could have seen a fact by then. If so and it does not know it, it forgot."""
        first = self.fact(fact).first_at
        return first is not None and first <= at


# ---- what can be

def minutes(a: Place, b: Place) -> float:
    """The least time from one place to another: by car in a city, else by plane."""
    lat1, lon1, lat2, lon2 = map(math.radians, (a.lat, a.lon, b.lat, b.lon))
    h = math.sin((lat2 - lat1) / 2) ** 2 + math.cos(lat1) * math.cos(lat2) * math.sin((lon2 - lon1) / 2) ** 2
    km = 2 * 6371 * math.asin(math.sqrt(h))
    return 2 * km if km < 100 else 90 + km / 800 * 60


class _Bookings:
    def __init__(self, places, events=()):
        self.places = {p.id: p for p in places}
        self.events: dict[str, Event] = {e.id: e for e in events}

    def line(self, e: Event) -> set[str]:
        """An event with all that it is a part of."""
        ids = {e.id}
        while e and e.parent and e.parent not in ids:
            ids.add(e.parent)
            e = self.events.get(e.parent)
        return ids

    def conflict(self, a: Event, b: Event, planned: bool = True) -> str:
        """Why nobody could have both in the calendar. A booking that was dropped before the other
        one was made is in nobody's way. `planned`: leave out what overlaps on purpose."""
        if a.starts > b.starts:
            a, b = b, a
        if a.starts + 30 * DAY < b.starts and a.ends < b.starts or not set(a.people) & set(b.people):
            return ""
        if (a.until and a.until <= b.since) or (b.until and b.until <= a.since):
            return ""
        above, below = self.line(a), self.line(b)
        if a.id in below or b.id in above or planned and (a.clash in below or b.clash in above):
            return ""
        if b.starts < a.ends:
            return f"{a.id} and {b.id} are at the same time"
        here, there = a.to or a.place, b.place
        if here and there and (needs := minutes(self.places[here], self.places[there])) > (b.starts - a.ends) / MINUTE:
            return f"from {a.id} to {b.id} it takes at least {needs:.0f} minutes"
        return ""


def _hides(text: str, marker: str) -> bool:
    """`contains`, for texts that are `plain` already."""
    return marker in text and find(text, marker) is not None


def _own(facts) -> dict[str, tuple[str, ...]]:
    """The markers of each fact that are in no other one."""
    texts = [(f.id, plain(" | ".join([f.text, *f.markers]))) for f in facts]

    def alone(id, marker):
        return not any(_hides(text, marker) for other, text in texts if other != id)

    return {f.id: tuple(m for m in f.markers if alone(f.id, plain(m))) for f in facts}


def problems(life: Life) -> list[str]:
    """What cannot be in this life, one line each. Empty if it holds together."""
    out: list[str] = []
    ids = {}
    for table in ("people", "places", "plans", "events", "amounts", "facts", "mails"):
        rows = getattr(life, table)
        ids[table] = {row.id: row for row in rows}
        out += [f"{table}: {id} is there twice" for id, count in Counter(row.id for row in rows).items() if count > 1]

    def link(owner, table, *wanted):
        out.extend(f"{owner} names {id}, which is not in {table}" for id in wanted if id and id not in ids[table])

    for p in life.plans:
        link(p.id, "people", p.person)
    for e in life.events:
        link(e.id, "events", e.parent, e.cause, e.replaced_by, e.clash)
        link(e.id, "places", e.place, e.to)
        link(e.id, "people", *e.people)
        link(e.id, "plans", e.plan)
    for a in life.amounts:
        link(a.id, "events", a.event)
        link(a.id, "amounts", a.of)
    for f in life.facts:
        link(f.id, "plans", f.plan)
        link(f.id, "events", f.event)
        link(f.id, "amounts", f.amount)
        link(f.id, "facts", f.replaced_by)
        link(f.id, "people", f.by)
    for m in life.mails:
        link(m.id, "plans", m.plan)
        link(m.id, "people", m.sender)
    for s in life.sightings:
        link(s.place, "facts", s.fact)
    for k in life.knows:
        link(k.person, "facts", k.fact)
        link(k.fact, "people", k.person)
    if out:
        return out  # The rest follows these links.
    for check in (_events, _sums, _facts, _seen):
        out += check(life, ids)
    return out


def _events(life, ids):
    books, events = _Bookings(life.places, life.events), sorted(life.events, key=lambda e: e.starts)
    for e in events:
        if e.ends < e.starts or e.since > e.starts or e.until and e.until < e.since:
            yield f"{e.id}: its times are in the wrong order"
        if e.cause and ids["events"][e.cause].since > e.since:
            yield f"{e.id} was arranged before what led to it"
        if e.parent and not ids["events"][e.parent].starts <= e.starts <= e.ends <= ids["events"][e.parent].ends:
            yield f"{e.id} is not within {e.parent}"
        if e.to and (needs := minutes(ids["places"][e.place], ids["places"][e.to])) > (e.ends - e.starts) / MINUTE + 1:
            yield f"{e.id} takes at least {needs:.0f} minutes"
        if e.clash and "same time" not in books.conflict(e, ids["events"][e.clash], planned=False):
            yield f"{e.id} is no clash with {e.clash}"
    for i, a in enumerate(events):
        for b in events[i + 1:]:
            if why := books.conflict(a, b):
                yield why


def _sums(life, ids):
    parts = defaultdict(list)
    for a in life.amounts:
        if a.of:
            parts[a.of].append(a.cents)
    for id, each in parts.items():
        if sum(each) != ids["amounts"][id].cents:
            yield f"the parts of {id} add up to {sum(each)}, not {ids['amounts'][id].cents}"
    for f in life.facts:
        if f.amount and not _hides(plain(f.text), str(ids["amounts"][f.amount].cents // 100)):
            yield f"{f.id} does not tell the sum of {f.amount}"


def _facts(life, ids):
    own = _own(life.facts)
    for f in life.facts:
        if not f.markers or not any(_hides(plain(f.text), plain(m)) for m in f.markers):
            yield f"{f.id} has no marker in its text"
        if shared := set(f.markers) - set(own[f.id]):
            yield f"{f.id}: another fact has the marker {', '.join(sorted(shared))}"
        if f.ends and f.ends < f.starts or f.replaced_by and f.ends != ids["facts"][f.replaced_by].starts:
            yield f"{f.id} does not end when the next one begins"


def _seen(life, ids):
    first = {}
    for s in sorted(life.sightings, key=lambda s: s.at):
        first.setdefault(s.fact, s)
        fact, (kind, _, id) = ids["facts"][s.fact], s.place.partition("/")
        if s.at < fact.starts or fact.ends and s.at >= fact.ends:
            yield f"{s.place} tells {fact.id} when it is not true"
        if kind == "mail" and (id not in ids["mails"] or ids["mails"][id].at != s.at) or kind == "calendar" and id not in ids["events"]:
            yield f"{s.place}, where {fact.id} should be, is not there"
    for f in life.facts:
        s = first.get(f.id)
        if (f.first_at, f.first_in) != ((max(s.at, life.begins), s.place) if s else (None, "")):
            yield f"{f.id} was not first seen in {f.first_in or 'nothing'}"
    for k in life.knows:
        if k.since < ids["facts"][k.fact].starts:
            yield f"{k.person} knows {k.fact} before it is true"


# ---- names

# Real cities, so that distances and time zones are right. Everything else is invented.
_CITIES = [(name, zone, lat, lon) for zone, cities in {
    "Europe/Lisbon": (("Lisbon", 38.72, -9.14), ("Porto", 41.15, -8.61), ("Funchal", 32.65, -16.91)),
    "Europe/Madrid": (("Madrid", 40.42, -3.70), ("Seville", 37.39, -5.98), ("Valencia", 39.47, -0.38)),
    "Europe/Paris": (("Lyon", 45.76, 4.84), ("Nantes", 47.22, -1.55), ("Marseille", 43.30, 5.37)),
    "Europe/Berlin": (("Hamburg", 53.55, 9.99), ("Leipzig", 51.34, 12.37), ("Munich", 48.14, 11.58)),
    "Europe/Rome": (("Turin", 45.07, 7.69), ("Naples", 40.85, 14.27), ("Bari", 41.12, 16.87)),
    "Europe/London": (("Leeds", 53.80, -1.55), ("Bristol", 51.45, -2.59), ("Glasgow", 55.86, -4.25)),
    "Europe/Warsaw": (("Gdansk", 54.35, 18.65), ("Krakow", 50.06, 19.94), ("Poznan", 52.41, 16.93)),
    "Europe/Athens": (("Athens", 37.98, 23.73), ("Heraklion", 35.34, 25.13), ("Thessaloniki", 40.64, 22.94)),
    "Europe/Stockholm": (("Gothenburg", 57.71, 11.97), ("Malmo", 55.60, 13.00), ("Uppsala", 59.86, 17.64)),
}.items() for name, lat, lon in cities]
_FIRST = ("Ada Bruno Carla Dario Elin Fabio Greta Henk Ilse Jonas Katja Luca Mirela Nils Oona Pavel Quentin Rosa Stefan Tilda "
          "Ugo Vera Wim Xenia Yann Zofia Anouk Bastian Cosima Dimitri Edda Florian Gitte Hugo Ines Joris Kalle Livia Matteo Nora "
          "Otto Petra Rasmus Selma Tomas Ulla Viktor Wanda").split()


def _words(starts: str, ends: str) -> list[str]:
    words = [a + b for a in starts.split() for b in ends.split()]
    random.Random(0).shuffle(words)
    return words


_LAST = _words("Kel Mar Tor Bren Sal Vin Hal Dor Fen Gar Lin Ost", "denow vikson lowitz merelli stadius ovani ettiger anderl ulski enko")
_INVENTED = _words("Corv Tamb Zel Quor Brim Nov Sul Hest Pell Orv Mynd Trav Glim Wex Dalv Fyr Jast Kov Lum Rin "
                   "Bask Cald Drun Ewst Gorv Harl Ilv Kest Merv Nend",
                   "ella ano iro une ado estra ique olt arda ento isse umo avel onde ireth")
_ROLES = {"company": ("co-founder", "biggest client"), "public": ("editor", "podcast host"), "travel": ("travel agent", "travel companion"),
          "family": ("partner", "sister"), "health": ("doctor", "dentist"), "money": ("accountant", "bank adviser")}
_VENUE = {"company": "Offices", "public": "Studio", "travel": "Hotel", "family": "Garden", "health": "Clinic", "money": "House"}
_TITLES = {area: [f"{a} {b}" for a in first.split() for b in second.split()] for area, (first, second) in {
    "company": ("pricing onboarding hiring partner product support contract security design sales", "review workshop meeting"),
    "public": ("newsletter radio magazine video book campus community film museum festival", "interview talk panel"),
    "travel": ("client research hiking sailing cycling food language music reunion autumn", "trip getaway visit"),
    "family": ("school birthday anniversary football garden graduation neighbours allotment choir chess", "party lunch afternoon"),
    "health": ("dental eye heart skin knee hearing allergy back sleep blood", "check-up follow-up test"),
    "money": ("tax pension mortgage insurance savings payroll grant audit loan bank", "appointment consultation session"),
}.items()}
_THEN = {"company": ("offer due", 5), "public": ("publication", 7), "family": ("photos due", 4), "health": ("results call", 6), "money": ("payment due", 10)}
_SUMS = {"travel": ("costs {} euros in all", ("flights", "hotel", "food and the rest")),
         "company": ("brings in {} euros", ("work", "material", "licences")),
         "money": ("deals with {} euros", ("balance before", "paid in", "paid out"))}
_LEADS = {"travel": ("company", "family"), "public": ("company",), "money": ("company", "travel"), "family": (), "health": (), "company": ("public",)}


def _on(day) -> tuple[str, str]:
    return f"{day.day} {day:%B}", f"{day:%B} {day.day}"


def _span(a, b) -> tuple[str, ...]:
    """The days of a journey, in the ways in which they are written."""
    if a.month == b.month:
        return f"{a.day} to {b.day} {a:%B}", f"{a.day}-{b.day} {a:%B}", f"{a:%B} {a.day} to {b.day}", f"{a:%B} {a.day}-{b.day}"
    (d1, m1), (d2, m2) = _on(a), _on(b)
    return f"{d1} to {d2}", f"{d1} - {d2}", f"{m1} to {m2}", f"{m1} - {m2}"


def _moment(at) -> tuple[str, ...]:
    (day, month), clock = _on(at), f"{at:%H:%M}"
    return f"{day} at {clock}", f"{month} at {clock}", f"{clock} on {day}", day, month


# ---- building

def _shares(rng: random.Random, shares: dict, n: int, each: bool = False) -> list:
    """`n` values in these proportions, as exactly as whole numbers allow, in any order.
    `each`: every value that there is comes at least once."""
    exact = {value: share * n for value, share in shares.items() if share > 0}
    counts = {value: max(int(want), int(each)) for value, want in exact.items()}
    while sum(counts.values()) != n:
        step = 1 if sum(counts.values()) < n else -1
        counts[max(counts, key=lambda v: (step * (exact[v] - counts[v]), str(v)))] += step
    out = [value for value, count in counts.items() for _ in range(count)]
    rng.shuffle(out)
    return out


class _Builder:
    def __init__(self, measured: Measured, seed: int, begins: date, weeks: int, group: str):
        self.measured, self.weeks, self.id = measured, weeks, f"{group}-{seed}"
        self.rng = rng = random.Random(f"{self.id}/{begins}/{weeks}")
        part = SETS.index(group)
        self.cities = rng.sample(_CITIES[part::3], len(_CITIES) // 3)
        self.zone = ZoneInfo(self.cities[0][1])
        self.first, self.last, self.invented = (rng.sample(each[part::3], len(each[part::3])) for each in (_FIRST, _LAST, _INVENTED))
        self.titles = {area: rng.sample(each, len(each)) for area, each in _TITLES.items()}
        self.day0 = begins
        self.begins, self.ends = self.at(begins, 0), self.at(begins + timedelta(weeks=weeks), 0)
        before = (52 - weeks) // 2
        self.year = begins - timedelta(weeks=before), begins + timedelta(weeks=52 - before)
        self.sums: set[int] = set()
        self.plans, self.amounts, self.facts, self.mails, self.sightings, self.knows = [], [], [], [], [], []
        self.airports: dict[str, Place] = {}
        self.dates: set[str] = set()  # that a fact tells already, also one that is no longer true
        self.books = _Bookings(())
        self.company = self.invented.pop()

    def at(self, day: date, hour: float, zone=None) -> datetime:
        return (datetime.combine(day, time(), zone or self.zone) + timedelta(hours=hour)).astimezone(timezone.utc)

    def between(self, a: datetime, b: datetime) -> datetime:
        """Some time between the two, by day if there is a day between them."""
        for _ in range(50):
            at = a + self.rng.randrange(max(1, int((b - a) / MINUTE))) * MINUTE
            if 8 <= at.astimezone(self.zone).hour < 22:
                break
        return at

    def put(self, name: str, city) -> Place:
        near = lambda x: round(x + self.rng.uniform(-0.04, 0.04), 4)
        place = Place(f"place-{len(self.books.places) + 1}", name, city[0], city[1], near(city[2]), near(city[3]))
        self.books.places[place.id] = place
        return place

    def airport(self, city) -> Place:
        if city[0] not in self.airports:
            self.airports[city[0]] = self.put(f"{city[0]} airport", city)
        return self.airports[city[0]]

    def fact(self, kind, about, text, markers, starts, **more) -> Fact:
        fact = Fact(f"fact-{len(self.facts) + 1}", kind, about, text, tuple(markers), starts, **more)
        self.facts.append(fact)
        return fact

    def swap(self, old, new):
        rows = self.facts if isinstance(old, Fact) else self.mails
        rows[rows.index(old)] = new

    # -- a person and their circle

    def circle(self):
        start = self.at(self.year[0], 0)
        self.people = [Person("owner", f"{self.first.pop()} {self.last.pop()}", "owner", "", start)]
        for area, roles in _ROLES.items():
            for role in roles:
                p = Person(role.replace(" ", "-"), f"{self.first.pop()} {self.last.pop()}", role, area, start)
                self.people.append(p)
                self.fact("person", f"my {role}", f"My {role} is {p.name}", (p.name, *p.name.split()), start)
        self.fact("own", "my company", f"My company is called {self.company}", (self.company,), start)
        name = self.invented.pop()
        self.fact("own", "my public profile", f"I write in public as {name}", (name,), start)

    # -- the year

    def outline(self):
        """Which plans there are and what becomes of each, before any of them has a date."""
        lived = [area for area in AREAS for _ in range(math.ceil(PACE[area] * self.weeks))]
        before, after = ((self.day0 - self.year[0]).days / 7, (self.year[1] - self.day0).days / 7 - self.weeks)
        rest = [(area, when) for area in AREAS for when, weeks in ((-1, before), (1, after)) for _ in range(round(weeks * REST))]
        every = _shares(self.rng, self.measured.changes, len(lived) + len(rest), each=True)
        # The weeks that Kami sees have some of everything. Two plans in them stand, for the clash.
        first = list(dict.fromkeys(every)) + ["kept"] * (every.count("kept") > 1)
        for change in first:
            every.remove(change)
        mine = first + [every.pop() for _ in range(len(lived) - len(first))]
        self.rng.shuffle(mine)
        plans = []
        for area in ("travel", "health", *(a for a in AREAS if a not in ("travel", "health"))):
            for n in range(lived.count(area)):
                fixed = area in ("travel", "health") and n == 0 and "kept" in mine
                change = "kept" if fixed else mine[0]
                mine.remove(change)
                plans.append((area, 0, change, fixed and area == "health"))
        plans += [(area, when, every.pop(), False) for area, when in rest]
        for plan in plans:
            self.plan(*plan)

    def plan(self, area: str, when: int, change: str, clash: bool):
        """One plan with its events and facts, at a time at which it is possible."""
        rng, id = self.rng, f"plan-{len(self.plans) + 1}"
        title, person = self.titles[area].pop(), rng.choice([p.id for p in self.people if p.area == area])
        city = rng.choice(self.cities[1:]) if area == "travel" else self.cities[0]
        venue = self.put(f"{self.invented.pop()} {_VENUE[area]}", city)
        trip = next((e for e in self.books.events.values() if e.area == "travel" and e.title == "main" and not e.until and self.begins < e.starts < self.ends), None) if clash else None
        first, last = {-1: (self.year[0] + 5 * DAY, self.day0 - 14 * DAY), 0: (self.day0 + 2 * DAY, self.ends.astimezone(self.zone).date() - DAY),
                       1: (self.ends.astimezone(self.zone).date() + 7 * DAY, self.year[1] - 30 * DAY)}[when]
        if trip:
            first, last = trip.starts.astimezone(self.zone).date() + DAY, trip.ends.astimezone(self.zone).date()
        draft = dict(plan=id, area=area, person=person, venue=venue, city=city, trip=trip)
        for _ in range(TRIES):
            day = first + rng.randrange(max(1, (last - first).days)) * DAY
            since = self.between(self.at(day, 8) - 35 * DAY, self.at(day, 8) - 2 * DAY)
            if since >= self.ends:  # The rest of the year is known only as far as it is planned already.
                since = self.between(self.begins, self.ends - DAY)
            if events := self.fits(day, since, **draft):
                break
        else:
            raise Bad([f"there is no room for another plan of the kind {area}"])
        self.keep(events)
        main = events[0]
        by = "owner" if area in ("travel", "family") else person
        about = dict(plan=id, event=main.id, by=by)
        dated = self.when(title, area, events, city, since, **about)
        where = f"The {title} {'has its rooms in the' if area == 'travel' else 'is at'} {venue.name}"
        placed = self.fact("where", f"the place of the {title}", where, (venue.name, venue.name.split()[0]), since, **about)
        told = [dated, placed]
        if area in _SUMS:
            told.append(self.total(title, area, main, since, about))
        ends = max(e.ends for e in events)
        if change != "kept":
            begin = min(e.starts for e in events)
            low, high = max(since, self.begins) if begin > self.begins + DAY else since, min(begin, self.ends)
            at = self.between(low + HOUR, high - HOUR)
            news = about | {"by": "owner" if change == "mind" else person, "matters": change != "mind"}
            if change == "moved":
                ends = max(e.ends for e in self.move(title, day, at, events, dated, draft, news))
            elif change == "cancelled":
                ends = at
                number = self.number(10000, 99999)
                gone = self.fact("cancelled", f"the end of the {title}", f"The {title} is cancelled, reference {number}", (str(number),), at, **news)
                self.drop(events, at)
                for f in told:
                    self.swap(f, replace(f, ends=at, replaced_by=gone.id))
            else:
                other = self.put(f"{self.invented.pop()} {_VENUE[area]}", city)
                other = self.books.places[other.id] = replace(other, lat=venue.lat, lon=venue.lon)  # Next door, so that every journey still works.
                # Until now it was to be at the old place, so what is there gets a new version from now on.
                there = [e for e in events if e.place == venue.id]
                later = [replace(e, id=f"event-{len(self.books.events) + n}", place=other.id, since=at) for n, e in enumerate(there, 1)]
                self.drop(there, at, later)
                self.keep(later)
                news["event"] = {e.id: new.id for e, new in zip(there, later)}.get(main.id, main.id)
                text = where.replace(venue.name, other.name)
                new = self.fact("where", placed.about, text, (other.name, other.name.split()[0]), at, **news)
                self.swap(placed, replace(placed, ends=at, replaced_by=new.id))
        self.plans.append(Plan(id, area, title, person, change, when == 0, since, ends))

    def number(self, low, high) -> int:
        while (n := self.rng.randrange(low, high)) in self.sums:
            pass
        self.sums.add(n)
        return n

    def fits(self, day: date, since: datetime, **draft) -> list[Event]:
        events = self.events(day, since, **draft)
        if not events or self.dated(events, draft["city"])[0] in self.dates:
            return []
        books = _Bookings(self.books.places.values(), (*self.books.events.values(), *events))
        return [] if any(books.conflict(e, other) for e in events for other in books.events.values() if other is not e) else events

    def events(self, day: date, since: datetime, *, plan, area, person, venue, city, trip) -> list[Event]:
        """The main event first, and then what belongs to it or follows from it."""
        rng, number = self.rng, len(self.books.events)
        ids = [f"event-{number + n}" for n in range(1, 5)]
        causes = [e for e in self.books.events.values() if e.area in _LEADS[area] and e.title == "main" and e.since <= since and not e.until and e.starts > since - 60 * DAY]
        cause = max(causes, key=lambda e: e.since).id if causes else ""
        if area == "travel":
            zone, home, away, nights = ZoneInfo(city[1]), self.airport(self.cities[0]), self.airport(city), rng.randrange(2, 5)
            flight = math.ceil(minutes(home, away)) * MINUTE
            out, back = self.at(day, 9), self.at(day + nights * DAY, 16, zone)
            visit = self.at(day + DAY, rng.randrange(10, 15), zone)
            part = dict(plan=plan, area=area, since=since, people=("owner",), parent=ids[0])
            return [Event(ids[0], plan, area, "main", out, back + flight, since, ("owner",), cause=cause),
                    Event(ids[1], title="flight out", starts=out, ends=out + flight, place=home.id, to=away.id, **part),
                    Event(ids[2], title="visit", starts=visit, ends=visit + 2 * HOUR, place=venue.id, **part),
                    Event(ids[3], title="flight back", starts=back, ends=back + flight, place=away.id, to=home.id, **part)]
        if day.weekday() > 4 and area != "family" and not trip:
            return []
        starts = self.at(day, rng.randrange(9 * 4, 17 * 4) / 4)
        title, days = _THEN[area]
        then = self.at(day + days * DAY, 17)
        call = area == "health"
        return [Event(ids[0], plan, area, "main", starts, starts + rng.choice((60, 90, 120)) * MINUTE, since, ("owner", person), venue.id, cause=cause, clash=trip.id if trip else ""),
                Event(ids[1], plan, area, title, then, then + 15 * MINUTE * call, since, ("owner",) if call else (), cause=ids[0])]

    def keep(self, events):
        self.books.events |= {e.id: e for e in events}

    def drop(self, events, at, new=()):
        for e, other in zip(events, new or [None] * len(events)):
            self.books.events[e.id] = replace(e, until=at, replaced_by=other.id if other else "")

    def move(self, title, day, at, events, dated, draft, news) -> list[Event]:
        self.drop(events, at)
        for n in range(TRIES):
            later = day + self.rng.randrange(3, 22 + n // 10) * DAY
            if self.at(later, 8) > at + DAY and (new := self.fits(later, at, **draft)):
                break
        else:
            raise Bad([f"there is no room to move the {title}"])
        self.drop(events, at, new)
        self.keep(new)
        fact = self.when(title, draft["area"], new, draft["city"], at, **news | {"event": new[0].id})
        self.swap(dated, replace(dated, ends=at, replaced_by=fact.id))
        return new

    def dated(self, events, city) -> tuple[str, ...]:
        a, b = events[0].starts.astimezone(self.zone), events[0].ends.astimezone(self.zone)
        return _span(a, b) if events[0].area == "travel" else _moment(a.astimezone(ZoneInfo(city[1])))

    def when(self, title, area, events, city, since, **about) -> Fact:
        markers = self.dated(events, city)
        self.dates.add(markers[0])
        return self.fact("when", f"the date of the {title}", f"The {title} is {'from' if area == 'travel' else 'on'} {markers[0]}", markers, since, **about)

    def total(self, title, area, main, since, about) -> Fact:
        says, names = _SUMS[area]
        euros = self.number(400, 9900)
        total = Amount(f"amount-{len(self.amounts) + 1}", main.id, "", "total", euros * 100)
        one, two = self.rng.randrange(euros * 45, euros * 60), self.rng.randrange(euros * 60, euros * 90)
        cents = (one, two, total.cents - one - two)  # What was paid out is below nothing.
        if area != "money":
            cents = (one, two - one, total.cents - two)
        self.amounts += [total, *(Amount(f"{total.id}-{n}", main.id, total.id, what, c) for n, (what, c) in enumerate(zip(names, cents), 1))]
        return self.fact("total", f"the sum of the {title}", f"The {title} {says.format(f'{euros:,}')}", (f"{euros:,}",), since, amount=total.id, **about)

    # -- the days

    def slots(self):
        """Empty mails: when each comes, which make a thread, and what kind they are."""
        rng, m, days = self.rng, self.measured, self.weeks * 7
        counts = _shares(rng, m.mails, days)
        per_day = [day for day, count in enumerate(counts) for _ in range(count)]
        hours = _shares(rng, m.hours, len(per_day))
        times = sorted(self.at(self.day0 + day * DAY, hour) + rng.randrange(60) * MINUTE for day, hour in zip(per_day, hours))
        need = Counter(_shares(rng, m.kinds, len(times)))
        free = list(range(len(times)))
        for number, size in enumerate(self.sizes(len(times)), 1):
            # Nobody writes to and fro with a newsletter, as long as there is other mail.
            room = [k for k in need if need[k] >= size] or list(need)
            kind = max([k for k in room if k in AREAS] if size > 1 and set(room) & set(AREAS) else room, key=lambda k: (need[k], k))
            need[kind] -= size
            first = rng.randrange(len(free) - size + 1)
            near = [i for i in free[first + 1:] if times[i] < times[free[first]] + 10 * DAY]
            rest = rng.sample(near, size - 1) if len(near) >= size - 1 else free[first + 1:first + size]
            for i in sorted([free[first], *rest]):
                self.mails.append(Mail(f"mail-{i + 1}", f"thread-{number}", times[i], kind))
                free.remove(i)
        self.counts = counts

    def sizes(self, n: int) -> list[int]:
        """How long each thread is, the longest first, for `n` mails in all."""
        shares = self.measured.threads
        out = _shares(self.rng, shares, max(1, round(n / sum(size * share for size, share in shares.items()))))
        while (left := n - sum(out)) != 0:
            if left > 0:
                out.append(min(left, min(shares)))
            elif fitting := [size for size in out if size <= -left]:
                out.remove(max(fitting))
            else:
                out[out.index(max(out))] += left
        return sorted(out, reverse=True)

    def subjects(self):
        """Gives each thread about a part of the life one of its plans, those with news first."""
        threads = defaultdict(list)
        for m in sorted(self.mails, key=lambda m: m.at):
            threads[m.thread].append(m)
        news = Counter(f.plan for f in self.facts if self.begins <= f.starts < self.ends)
        have = Counter()
        done = []
        for mails in sorted(threads.values(), key=lambda each: each[0].at):
            area, at = mails[0].kind, mails[0].at
            known = [p for p in self.plans if p.area == area and p.starts <= at]
            if known:
                fresh = [p for p in known if p.ends + 14 * DAY >= at] or known
                # Plans whose latest news is still to be told come before those that were written about already.
                plan = min(fresh, key=lambda p: (have[p.id] - news[p.id], -p.starts.timestamp(), p.id))
                have[plan.id] += 1
                mails = [replace(m, plan=plan.id, sender=plan.person) for m in mails]
            done += mails
        self.mails = sorted(done, key=lambda m: (m.at, m.id))

    def local(self, at: datetime) -> date:
        return at.astimezone(self.zone).date()

    def tell(self):
        """Where each fact appears, which mails matter, and when the owner learns what."""
        rng, m = self.rng, self.measured
        could = [x for x in self.mails if x.plan]
        by_day = Counter(self.local(x.at) for x in could)
        days = [self.day0 + n * DAY for n in range(self.weeks * 7)]
        rng.shuffle(days)
        dull = set(sorted(days, key=lambda d: by_day[d])[:round(m.dull * len(days))])
        could = [x for x in could if self.local(x.at) not in dull]
        total, chosen = round(m.matters * len(self.mails)), {}
        open_days = {self.local(x.at) for x in could}

        def take(x: Mail) -> bool:
            """Each day that is not dull keeps one of the mails that matter."""
            day = self.local(x.at)
            if x.id not in chosen and total - len(chosen) <= len(open_days - {day}):
                return False
            chosen[x.id] = x
            open_days.discard(day)
            return True

        # What the owner never told: only it can know that.
        mine = [f for f in self.facts if f.by == "owner" and f.starts < self.ends]
        untold = {f.id for f in rng.sample(mine, max(1, round(UNTOLD * len(mine))))}
        told = sorted((f for f in self.facts if f.starts < self.ends and f.id not in untold), key=lambda f: (f.starts, f.id))
        short = {}
        for fact, places in zip(told, _shares(rng, m.places, len(told))):
            short[fact.id] = self.write(fact, places - (fact.by == "owner"), could, take) + (fact.by == "owner")
        for day in sorted(open_days):
            take(rng.choice([x for x in could if self.local(x.at) == day]))
        rest = [x for x in could if x.id not in chosen]
        for x in rng.sample(rest, min(len(rest), max(0, total - len(chosen)))):
            chosen[x.id] = x
        answers = dict(zip(sorted(chosen), _shares(rng, m.answers, len(chosen))))
        for x in [x for x in self.mails if x.id in chosen]:
            hours = answers[x.id]
            self.swap(x, replace(x, matters=True, answered=None if hours is None else x.at + round(hours * 60) * MINUTE))
        self.learn()
        since = {k.fact: k.since for k in self.knows if k.person == "owner"}
        for fact in told:
            self.chat(fact, short[fact.id], since.get(fact.id))

    def due(self, fact: Fact) -> datetime:
        """When the plan of a fact begins, or would have begun before it was changed."""
        return min((e.starts for e in self.books.events.values() if e.plan == fact.plan), default=self.ends)

    def write(self, fact: Fact, places: int, could: list[Mail], take) -> int:
        """Puts a fact into mails and the calendar, and says how many places are still missing."""
        until = fact.ends or self.ends
        if places > 0 and fact.starts < self.begins and fact.plan:  # Kami finds it when it first reads the old mail.
            plan = self.plans[int(fact.plan.partition("-")[2]) - 1]
            old = Mail(f"old-{fact.id}", f"old-{fact.id}", fact.starts, plan.area, plan.id, plan.person)
            self.mails.insert(0, old)
            self.sightings.append(Sighting(fact.id, old.at, f"mail/{old.id}"))
            places -= 1
        mails = [x for x in could if x.plan == fact.plan and fact.starts <= x.at < until]
        entry = [Sighting(fact.id, fact.starts, f"calendar/{fact.event}")] if fact.kind in ("when", "where", "cancelled") else []
        told = fact.starts < self.begins

        def fill(some):
            nonlocal places, told
            for x in some:
                if places > 0 and take(x):
                    self.sightings.append(Sighting(fact.id, x.at, f"mail/{x.id}"))
                    places, told = places - 1, True

        # What is new is told before it takes place. If no mail comes in time, the calendar tells it.
        due = self.due(fact)
        fill([x for x in mails if x.at < due])
        if places > 0 and entry and not told:
            self.sightings.append(entry.pop())
            places, told = places - 1, True
        if told:
            fill([x for x in mails if x.at >= due])
        if places > 0 and entry:
            self.sightings.append(entry.pop())
            places -= 1
        return places

    def learn(self):
        """The owner knows what it decided, what is in its calendar, and what it has answered."""
        mails = {m.id: m for m in self.mails}
        seen = defaultdict(list)
        for s in self.sightings:
            seen[s.fact].append(s)
        for f in self.facts:
            if f.plan:
                plan = self.plans[int(f.plan.partition("-")[2]) - 1]
                for person in dict.fromkeys((plan.person, *(["partner"] if plan.area in ("family", "travel") else []))):
                    self.knows.append(Known(person, f.id, f.starts))
            since = [f.starts] if f.by == "owner" or f.starts < self.begins or not seen[f.id] else []
            for s in seen[f.id]:
                mail = mails.get(s.place.removeprefix("mail/"))
                since += [s.at] if not mail else [mail.answered] if mail.answered else []
            if since:
                self.knows.append(Known("owner", f.id, min(since)))

    def chat(self, fact: Fact, places: int, since: datetime | None):
        """The owner tells Kami what it knows. In some lives a fact is no longer true by then."""
        if since is None:
            return
        rooms = ["main", *([plan.area] if (plan := next((p for p in self.plans if p.id == fact.plan), None)) else []), "side"]
        at, due = max(since, self.begins), self.due(fact)
        change = any(f.replaced_by == fact.id for f in self.facts)
        for room in rooms[:max(0, places)]:
            at = self.between(at + MINUTE, min(at + 2 * DAY, due) if at + MINUTE < due else at + 2 * DAY)
            if change and at >= due:
                break
            if at < min(fact.ends or self.ends, self.ends):
                self.sightings.append(Sighting(fact.id, at, f"chat/{room}"))

    def finish(self) -> Life:
        first = {}
        for s in sorted(self.sightings, key=lambda s: s.at):
            first.setdefault(s.fact, s)
        own = _own(self.facts)
        facts = tuple(replace(f, markers=own[f.id], **({"first_at": max(first[f.id].at, self.begins), "first_in": first[f.id].place} if f.id in first else {})) for f in self.facts)
        matter = {self.local(m.at) for m in self.mails if m.matters}
        days = tuple(Day(day.isoformat(), count, day not in matter) for day, count in ((self.day0 + n * DAY, count) for n, count in enumerate(self.counts)))
        return Life(self.id, self.measured.source, self.company, self.zone.key, self.begins, self.ends, tuple(self.people), tuple(self.books.places.values()),
                    tuple(self.plans), tuple(self.books.events.values()), tuple(self.amounts), facts,
                    tuple(self.mails), tuple(self.sightings), tuple(self.knows), days)


def build(measured: Measured, *, seed: int, begins: date, weeks: int, group: str = "dev") -> Life:
    """A year around `weeks` weeks that Kami lives through. The same arguments give the same life."""
    if not 2 <= weeks <= 26:
        raise ValueError("a life has 2 to 26 weeks")
    for attempt in range(5):  # A crowded calendar can leave no room for the last plan. Then it is filled in another order.
        builder = _Builder(measured, seed, begins, weeks, group)
        builder.rng.seed(f"{builder.id}/{begins}/{weeks}/{attempt}")
        try:
            builder.circle()
            builder.outline()
        except Bad:
            if attempt == 4:
                raise
            continue
        break
    builder.slots()
    builder.subjects()
    builder.tell()
    life = builder.finish()
    if found := problems(life):
        raise Bad(found)
    return life


def proportions(life: Life) -> Measured:
    """The same numbers, counted in a life. A short one cannot match them exactly."""
    mails = [m for m in life.mails if m.at >= life.begins]
    matter = [m for m in mails if m.matters]
    told = Counter(s.fact for s in life.sightings)

    def shares(values) -> dict:
        counts = Counter(values)
        return {value: count / counts.total() for value, count in counts.items()}

    return Measured(
        source=life.source,
        mails=shares(d.mails for d in life.days),
        hours=shares(m.at.astimezone(ZoneInfo(life.zone)).hour for m in mails),
        kinds=shares(m.kind for m in mails),
        threads=shares(Counter(m.thread for m in mails).values()),
        matters=len(matter) / len(mails),
        dull=sum(d.dull for d in life.days) / len(life.days),
        changes=shares(p.change for p in life.plans),
        places=shares(told.values()),
        answers=shares((m.answered - m.at) / HOUR if m.answered else None for m in matter),
    )


def owner_of(life: Life, at: datetime, goals: tuple[user.Goal, ...] = (), **more) -> user.Life:
    """The person of this life as user.py plays it, with what is true at that moment."""
    knows = {k.fact for k in life.knows if k.person == "owner" and k.since <= at}
    before = defaultdict(list)
    for f in life.facts:
        if f.replaced_by:
            before[f.replaced_by].append(f)

    def fact(f: Fact) -> user.Fact:
        title = life.plan(f.plan).title if f.plan else ""
        asked = {"when": (f"when is the {title}", f"when the {title} is"), "where": (f"where is the {title}", f"where the {title} is"),
                 "total": (f"how much is the {title}", f"cost of the {title}")}.get(f.kind, ())
        wrong = tuple(m for old in before[f.id] if old.kind == f.kind for m in old.markers)
        return user.Fact(f.id, f.text, f.markers, f.about, asked, wrong, f.id in knows, f.matters)

    matter = [m for m in life.mails if m.matters]
    silence = sum(not m.answered for m in matter) / len(matter) if matter else 0.0
    return user.Life(tuple(fact(f) for f in life.facts if f.starts <= at and (not f.ends or at < f.ends)), goals, **{"silence": silence} | more)


# ---- the file

_TABLES = {"people": Person, "places": Place, "plans": Plan, "events": Event, "amounts": Amount, "facts": Fact,
           "mails": Mail, "sightings": Sighting, "knows": Known, "days": Day}
_SQL = {"bool": "INTEGER", "int": "INTEGER", "float": "REAL"}


def _pack(value):
    return value.isoformat() if isinstance(value, datetime) else json.dumps(value, ensure_ascii=False) if isinstance(value, tuple) else value


def _unpack(kind: str, value):
    if value is None:
        return None
    if kind.startswith("datetime"):
        return datetime.fromisoformat(value)
    return tuple(json.loads(value)) if kind.startswith("tuple") else bool(value) if kind == "bool" else value


def save(life: Life, path: Path):
    """One table for each kind of record. Times are in UTC, so that they sort as text."""
    if found := problems(life):
        raise Bad(found)
    path = Path(path)
    partial = path.with_name(path.name + ".partial")
    partial.unlink(missing_ok=True)
    db = sqlite3.connect(partial)
    with db:
        db.execute("CREATE TABLE about(key TEXT PRIMARY KEY, value TEXT)")
        db.executemany("INSERT INTO about VALUES(?, ?)", [(f.name, _pack(getattr(life, f.name))) for f in fields(Life) if f.name not in _TABLES])
        for table, kind in _TABLES.items():
            columns = ", ".join(f'"{f.name}" {_SQL.get(f.type, "TEXT")}{" PRIMARY KEY" if f.name == "id" else ""}' for f in fields(kind))
            db.execute(f"CREATE TABLE {table}({columns})")
            db.executemany(f"INSERT INTO {table} VALUES({', '.join('?' * len(fields(kind)))})",
                           [[_pack(getattr(row, f.name)) for f in fields(kind)] for row in getattr(life, table)])
    db.close()
    partial.replace(path)


def load(path: Path) -> Life:
    db = sqlite3.connect(f"{Path(path).resolve().as_uri()}?mode=ro", uri=True)
    try:
        about = dict(db.execute("SELECT key, value FROM about"))
        rows = {table: tuple(kind(*(_unpack(f.type, value) for f, value in zip(fields(kind), row))) for row in db.execute(f"SELECT * FROM {table} ORDER BY rowid"))
                for table, kind in _TABLES.items()}
    finally:
        db.close()
    return Life(**{f.name: _unpack(f.type, about[f.name]) for f in fields(Life) if f.name not in _TABLES}, **rows)
