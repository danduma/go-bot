"""Runs Kami on the owner's real mail and calendar, as they were on a day in the past.

    python -m kamisim.private prepare          # after each run of save_google.py
    python -m kamisim.private chats            # the owner's chats with Muse and the dot
    python -m kamisim.private compare-search   # against Gmail itself; prints only counts
    python -m kamisim.private measure          # time and disk of a run; prints only counts

    with private.begin(datetime(2026, 12, 1, 8, tzinfo=UTC), model) as host:
        host.move(days=1)                      # Kami meets each mail when it arrived

save_google.py has copied the account to ~/kami-sim-private. Nothing here changes that copy or
the sign-in beside it; what is made from them goes to its folder `asof`. Google is asked with the
owner's read-only sign-in, and only with GET, apart from the renewal of the access token.

Nothing of the content may leave that folder: no subject, address, name, text or id belongs in a
log, a test or the repository. This program prints counts.
"""

from __future__ import annotations

import argparse
import base64
import contextlib
import json
import os
import random
import re
import sqlite3
import ssl
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
import zlib
from dataclasses import asdict, dataclass
from datetime import datetime, timedelta, timezone
from pathlib import Path
from zoneinfo import ZoneInfo

from .checks import arrived, check, parts
from .host import REPOSITORY, Call, Host, Inbox, ScriptedModel, build, plain_answer

FOLDER = Path.home() / "kami-sim-private"
CLIENT = REPOSITORY.parent / "brain" / "client_secret_desktop.json"
READ_ONLY = {"https://www.googleapis.com/auth/gmail.readonly", "https://www.googleapis.com/auth/calendar.readonly"}
MESSAGES = "https://gmail.googleapis.com/gmail/v1/users/me/messages"
CALENDARS = "https://www.googleapis.com/calendar/v3/calendars/"
DAY = 86400

# internal/connectors/asof reads this. Its test helper has the same tables.
SCHEMA = """CREATE TABLE about(key TEXT PRIMARY KEY, value TEXT);
CREATE TABLE mail(id TEXT PRIMARY KEY, thread TEXT, date INTEGER, labels TEXT, history TEXT, body BLOB);
CREATE TABLE history(id INTEGER PRIMARY KEY, body TEXT);
CREATE TABLE labels(at REAL PRIMARY KEY, body TEXT);
CREATE TABLE calendars(id TEXT PRIMARY KEY, body TEXT);
CREATE TABLE events(calendar TEXT, id TEXT, updated TEXT, body TEXT, PRIMARY KEY(calendar, id, updated));
CREATE TABLE instances(calendar TEXT, id TEXT, body TEXT, PRIMARY KEY(calendar, id));
CREATE TABLE invitations(mail TEXT, part TEXT, body TEXT, PRIMARY KEY(mail, part));"""


class Google:
    """Reads the account. The access token stays in memory, so the owner's file is not touched."""

    def __init__(self, sign_in: dict, base=""):
        self.sign_in, self.base = sign_in, base
        self.until = 0.0
        self.asked = 0
        self._tls = ssl.create_default_context(cafile="/etc/ssl/cert.pem" if os.path.exists("/etc/ssl/cert.pem") else None)

    def _open(self, url, data=None, **headers):
        if self.base:  # A made-up Google, with the real host in the path.
            url = self.base + "/" + url.removeprefix("https://")
        request = urllib.request.Request(url, data, headers)
        with urllib.request.urlopen(request, timeout=90, context=self._tls if url.startswith("https") else None) as answer:
            return json.load(answer)

    def _renew(self):
        s = self.sign_in
        form = {"grant_type": "refresh_token", "refresh_token": s["refresh"], "client_id": s["clientId"], "client_secret": s["clientSecret"]}
        token = self._open("https://oauth2.googleapis.com/token", urllib.parse.urlencode(form).encode())
        if not token.get("scope") or set(token["scope"].split()) - READ_ONLY:
            raise PermissionError("this sign-in permits more than reading, so it is not used")
        self.token, self.until = token["access_token"], time.time() + token["expires_in"] - 120

    def get(self, url, **query):
        for attempt in range(8):
            if time.time() > self.until:
                self._renew()
            try:
                self.asked += 1
                return self._open(f"{url}?{urllib.parse.urlencode(query)}", None, Authorization="Bearer " + self.token)
            except urllib.error.HTTPError as error:
                busy = error.code == 429 or error.code >= 500 or error.code == 403 and b"ateLimit" in error.read()
                if not busy or attempt == 7:
                    raise
            time.sleep(min(60, 2**attempt))

    def pages(self, url, key, **query):
        while True:
            page = self.get(url, **query)
            yield from page.get(key, [])
            if not page.get("nextPageToken"):
                return
            query["pageToken"] = page["nextPageToken"]


def sign_in(folder: Path = FOLDER, client: Path = CLIENT) -> dict:
    """The owner's sign-in, as the Host wants it. It is only read."""
    app = next(iter(json.loads(client.read_text()).values()))
    token = json.loads((folder / "google-token.json").read_text())
    if set(token["scope"].split()) - READ_ONLY:
        raise PermissionError("this sign-in permits more than reading, so it is not used")
    return {"clientId": app["client_id"], "clientSecret": app["client_secret"], "refresh": token["refresh_token"]}


# ---- the archive

def _place(folder: Path) -> Path:
    own = folder.resolve() / "asof"
    for each in (own, own / "stored", own / "runs"):
        each.mkdir(mode=0o700, exist_ok=True)
    return own


def _saved(folder: Path) -> sqlite3.Connection:
    return sqlite3.connect(f"file:{urllib.parse.quote(str(folder / 'mailbox.sqlite'))}?mode=ro", uri=True)


def _complete_until(source) -> int:
    """When the newest complete copy began, in milliseconds.

    save_google.py writes that one is `finished` since 25 December 2026. Until the next one is, the
    copy of that day has only the labels, which come before the messages. So the messages are
    counted in any case.
    """
    if source.execute("SELECT 1 FROM sqlite_master WHERE name='finished'").fetchone():
        at, days = source.execute("SELECT at, days FROM finished ORDER BY at DESC").fetchone()
    else:
        labels = [at for at, in source.execute("SELECT at FROM labels")]
        runs = [at for at, in source.execute("SELECT at FROM runs ORDER BY at")]
        full = [at for at, following in zip(runs, runs[1:] + [float("inf")]) if any(at <= label < following for label in labels)]
        if not full:
            raise RuntimeError("the copy of the account is not complete; run save_google.py again")
        at, days = full[-1], 396
    until = int(at * 1000)
    # The first day is not whole: the copy counts it from when it came to the messages.
    first = until - (days - 1) * DAY * 1000
    missing = sum(first <= arrived(id) <= until for id, in source.execute("SELECT id FROM messages WHERE body IS NULL"))
    if missing:
        raise RuntimeError(f"{missing} messages have no text in the copy of the account; run save_google.py again")
    return until


def prepare(folder: Path = FOLDER, client: Path = CLIENT, google="") -> Inbox:
    """Makes the file that Hosts read, unless the copy is still the one it was made from."""
    own, access = _place(folder), sign_in(folder, client)
    with contextlib.closing(_saved(folder)) as source:
        until = _complete_until(source)
        archive = own / f"archive-{until}.sqlite"
        if not archive.exists():
            _build(source, until, archive, Google(access, google))
    return Inbox(archive, own / "stored", access, google)


def _build(source, until: int, archive: Path, google: Google):
    partial = archive.with_suffix(".partial")
    partial.unlink(missing_ok=True)
    os.close(os.open(partial, os.O_CREAT | os.O_WRONLY, 0o600))
    with contextlib.closing(sqlite3.connect(partial)) as out:
        out.executescript("PRAGMA journal_mode=OFF; PRAGMA synchronous=OFF;" + SCHEMA)
        for table, columns in {"history": "id, body", "labels": "at, body", "calendars": "id, body", "events": "calendar, id, updated, body"}.items():
            rows = source.execute(f"SELECT {columns} FROM {table}")
            out.executemany(f"INSERT INTO {table} VALUES({','.join('?' * len(columns.split(',')))})", rows)
        parts = []
        for id, thread, body in source.execute("SELECT id, thread, body FROM messages"):
            if body is None:
                out.execute("INSERT INTO mail(id, thread) VALUES(?,?)", (id, thread))
                continue
            message = json.loads(body)
            labels, history = message.pop("labelIds", []), message.pop("historyId")
            packed = zlib.compress(json.dumps(message, ensure_ascii=False, separators=(",", ":")).encode())
            out.execute("INSERT INTO mail VALUES(?,?,?,?,?,?)", (id, thread, int(message["internalDate"]), json.dumps(labels), history, packed))
            parts += [(id, *part) for part in _calendar_parts(message["payload"])]
        calendars = {id: json.loads(body) for id, body in out.execute("SELECT id, body FROM calendars")}
        owner = next(id for id, body in calendars.items() if body.get("primary"))
        _invitations(out, parts, archive.parent, google)
        window = {"timeMin": _utc(until / 1000 - 396 * DAY), "timeMax": _utc(until / 1000 + 366 * DAY)}
        for id in calendars:  # Google knows best on which days a series falls.
            events = google.pages(CALENDARS + urllib.parse.quote(id, safe="") + "/events", "items", singleEvents="true", showDeleted="true", maxResults=2500, **window)
            out.executemany("INSERT OR REPLACE INTO instances VALUES(?,?,?)", [(id, e["id"], json.dumps(e)) for e in events if e.get("recurringEventId")])
        out.executemany("INSERT INTO about VALUES(?,?)", {"owner": owner, "until": str(until)}.items())
        out.commit()
        out.execute("VACUUM")
    partial.rename(archive)


def _utc(seconds: float) -> str:
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(seconds))


def _calendar_parts(payload):
    """An invitation often comes twice in one mail, as text and as a file. One is enough."""
    found = [p for p in parts(payload) if p.get("mimeType") in ("text/calendar", "application/ics")]
    found.sort(key=lambda p: p["mimeType"] != "text/calendar")
    for part in found[:1]:
        kind = " ".join(h["value"] for h in part.get("headers", []) if h["name"].lower() == "content-type")
        if not re.search(r"method=\"?(reply|counter)", kind, re.I):  # An answer tells nothing about the entry.
            yield part.get("partId", ""), part.get("body", {}).get("data"), part.get("body", {}).get("attachmentId")


def _invitations(out, parts, own: Path, google: Google):
    known = {}
    for earlier in sorted(own.glob("archive-*.sqlite")):  # They never change, so they are fetched once.
        with contextlib.closing(sqlite3.connect(f"file:{urllib.parse.quote(str(earlier))}?mode=ro&immutable=1", uri=True)) as before:
            known |= {(mail, part): body for mail, part, body in before.execute("SELECT mail, part, body FROM invitations")}
    for mail, part, data, attachment in parts:
        body = known.get((mail, part))
        if body is None:
            if data is None and attachment:
                began = time.monotonic()
                data = google.get(f"{MESSAGES}/{mail}/attachments/{attachment}")["data"]
                if not google.base:
                    time.sleep(max(0.0, 0.3 - (time.monotonic() - began)))  # The quota is per minute.
            body = base64.urlsafe_b64decode((data or "") + "==").decode(errors="replace")
        out.execute("INSERT OR REPLACE INTO invitations VALUES(?,?,?)", (mail, part, body))


def opened(archive: Path) -> sqlite3.Connection:
    return sqlite3.connect(f"file:{urllib.parse.quote(str(archive))}?mode=ro&immutable=1", uri=True)


def zone_of(archive: Path) -> str:
    """The time zone of the owner's own calendar."""
    with contextlib.closing(opened(archive)) as db:
        found = [json.loads(body) for body, in db.execute("SELECT body FROM calendars")]
    return next((c["timeZone"] for c in found if c.get("primary") and c.get("timeZone")), "UTC")


# ---- the chats with the two others

OTHERS = {name: REPOSITORY / ".local" / f"{name}-reference" / "conversation.json" for name in ("dot", "muse")}
OWNER = {"owner", "user", "me", "you", "human"}
PAUSE = timedelta(hours=3)  # A longer one begins another exchange.
FRESH = timedelta(hours=1)  # What comes later than this after the owner's words is no answer to them.

_FIELDS = {  # What each part of a message can be called.
    "at": ("at", "time", "timestamp", "date", "ts", "created_at", "createdAt"), "who": ("who", "from", "role", "author", "sender"),
    "text": ("text", "content", "body", "markdown", "message"), "options": ("options", "buttons", "choices", "replies"),
    "reactions": ("reactions", "reaction"), "tap": ("tap", "tapped", "button", "is_tap"),
}


@dataclass(frozen=True)
class Message:
    """One message of a chat, the same for all assistants."""

    id: str
    at: datetime
    who: str  # owner or assistant
    text: str
    options: tuple[str, ...] = ()
    reactions: tuple[str, ...] = ()
    tap: bool = False  # The owner pressed a button instead of writing.
    own: bool = False  # The assistant wrote it without being asked.


class Unreadable(Exception):
    """A chat has another format. The text names fields and places, and nothing of the content."""


def read_chat(path: Path, name: str, zone: str) -> tuple[list[Message], list[str]]:
    """The messages in the order of their times, and the names of fields that were not used."""
    raw = json.loads(Path(path).read_text())
    if isinstance(raw, dict):
        raw = next((raw[key] for key in ("messages", "conversation", "items") if isinstance(raw.get(key), list)), None)
    if not isinstance(raw, list):
        raise Unreadable(f"{name}: there is no list of messages")
    found, unused = [], set()
    for n, each in enumerate(raw, 1):
        if not isinstance(each, dict):
            raise Unreadable(f"{name}: message {n} is no object")
        names = {part: next((key for key in keys if key in each), None) for part, keys in _FIELDS.items()}
        if missing := [part for part in ("at", "who", "text") if names[part] is None]:
            raise Unreadable(f"{name}: message {n} has no {' and no '.join(missing)}; its fields are {', '.join(sorted(each))}")
        unused |= each.keys() - set(names.values())
        value = {part: each[key] if key else None for part, key in names.items()}
        try:
            at = _when(value["at"], ZoneInfo(zone))
        except (TypeError, ValueError):
            raise Unreadable(f"{name}: the time of message {n} cannot be read") from None
        who = "owner" if str(value["who"]).lower() in OWNER else "assistant"
        found.append((at, n, who, "\n".join(_labels(value["text"])).strip(), _labels(value["options"]), _labels(value["reactions"]), who == "owner" and bool(value["tap"])))
    if len({who for _, _, who, *_ in found}) < 2:
        raise Unreadable(f"{name}: all messages are from one side")
    found.sort(key=lambda each: each[:2])
    messages, asked, last = [], None, None
    for at, n, who, *rest in found:
        if last and at - last > PAUSE:
            asked = None
        messages.append(Message(f"{name}:{n}", at, who, *rest, own=who == "assistant" and (asked is None or at - asked > FRESH)))
        asked, last = at if who == "owner" else asked, at
    return messages, sorted(unused)


def _when(value, zone: ZoneInfo) -> datetime:
    if isinstance(value, (int, float)) and not isinstance(value, bool):
        return datetime.fromtimestamp(value / 1000 if value > 1e11 else value, timezone.utc)
    at = datetime.fromisoformat(value)
    return (at if at.tzinfo else at.replace(tzinfo=zone)).astimezone(timezone.utc)


def _labels(value) -> tuple[str, ...]:
    """The texts in a value that can be one, an object with one, or a list of them."""
    if not value:
        return ()
    if isinstance(value, str):
        return (value,)
    if isinstance(value, dict):
        return _labels(next((value[key] for key in ("text", "label", "title", "emoji", "name", "content") if value.get(key)), None))
    return tuple(label for each in value for label in _labels(each)) if isinstance(value, list) else ()


def exchanges(messages: list[Message]) -> list[list[Message]]:
    found: list[list[Message]] = []
    for m in messages:
        if not found or m.at - found[-1][-1].at > PAUSE:
            found.append([])
        found[-1].append(m)
    return found


def put(path: Path, value):
    """Writes a file with private things in it: whole or not at all, and for the owner only."""
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    fresh = path.with_name(path.name + ".new")
    fresh.unlink(missing_ok=True)
    with open(os.open(fresh, os.O_CREAT | os.O_WRONLY | os.O_EXCL, 0o600), "w") as file:
        file.write(value if isinstance(value, str) else json.dumps(value, ensure_ascii=False, indent=1))
    os.replace(fresh, path)


def import_chats(folder: Path, zone: str, sources: dict[str, Path] = OTHERS) -> dict:
    """Puts both chats into one format. The counts show whether they were understood."""
    counts = {}
    for name, path in sources.items():
        messages, unused = read_chat(path, name, zone)
        put(folder / "chats" / f"{name}.json", [asdict(m) | {"at": m.at.isoformat()} for m in messages])
        talks = exchanges(messages)
        counts[name] = {"from the owner": sum(m.who == "owner" for m in messages), "of these taps": sum(m.tap for m in messages), "from the assistant": sum(m.who == "assistant" for m in messages),
                        "exchanges": len(talks), "begun by the assistant": sum(t[0].who == "assistant" for t in talks), "without text": sum(not m.text for m in messages), "fields not used": unused}
    return counts


def chat(folder: Path, name: str) -> list[Message]:
    lists = ("options", "reactions")
    return [Message(**{**m, "at": datetime.fromisoformat(m["at"]), **{key: tuple(m[key]) for key in lists}}) for m in json.loads((folder / "chats" / f"{name}.json").read_text())]


# ---- a run

def begin(at: datetime, model=None, *, inbox: Inbox | None = None, main=(), zone="UTC", folder: Path | None = None, binary: Path | None = None) -> Host:
    """A new account at the time `at`, connected to the owner's mail and calendar of that time.

    Its folder stays with the private data, in `inbox.runs`: a temporary one that goes when the
    Host stops, or `folder`. Use it in a `with` block: leaving it checks the run. To run the same
    day several times, `halt` this Host once and `copy` it, so the mail is read in only once.
    """
    inbox = inbox or prepare()
    place = folder or tempfile.mkdtemp(prefix="run-", dir=inbox.runs)
    return Host(place, binary or build(), model, zone=zone, keep=folder is not None, inbox=inbox)._started(at, main)


# ---- against the real account

class Looks(ScriptedModel):
    """Asks for one page of a Gmail search, and for the same words in Kami's own copy."""

    def __init__(self):
        self.words = ""
        super().__init__(self._answer)

    def _answer(self, asked):
        if asked.kind != "chat":
            return plain_answer(asked)
        if asked.results:
            return "Done."
        return [Call("connected_api", {"connection": "google", "method": "GET", "url": MESSAGES, "query": {"q": self.words, "maxResults": "500", "fields": "messages/id,nextPageToken"}}),
                Call("connected_search", {"query": self.words, "source": "mail", "limit": 50})]


def _ten_mails(archive, first: int, second: int, seed: int) -> list[tuple[int, str]]:
    """Mails that a person could look for, each with its arrival and the words for it: who it is
    from and two words of its subject. Four came before the first date, four between the two and
    two after the second."""
    chance = random.Random(seed)
    found = {"before": [], "between": [], "after": []}
    rows = archive.execute("SELECT id, date, labels FROM mail WHERE body IS NOT NULL AND date > ?", (first - 90 * DAY * 1000,)).fetchall()
    chance.shuffle(rows)
    for id, date, labels in rows:
        at = arrived(id)
        group = found["before" if at <= first else "between" if at <= second else "after"]
        if len(group) >= 4 or {"SENT", "DRAFT", "CATEGORY_PROMOTIONS"} & set(json.loads(labels)):
            continue
        message = json.loads(zlib.decompress(archive.execute("SELECT body FROM mail WHERE id=?", (id,)).fetchone()[0]))
        headers = {h["name"].lower(): h["value"] for h in message["payload"]["headers"]}
        name = re.findall(r"[^\W\d_]{3,}", re.sub(r"<.*?>", "", headers.get("from", "")))
        subject = sorted(set(re.findall(r"[^\W\d_]{4,}", headers.get("subject", ""))), key=len, reverse=True)
        if name and len(subject) >= 2:
            group.append((at, " ".join([name[0], *subject[:2]])))
    return found["before"][:4] + found["between"][:4] + found["after"][:2]


def compare_search(inbox: Inbox, dates: list[datetime], seed=1) -> dict:
    """Ten searches at two dates: what Kami sees, against what Gmail shows for before: that date."""
    google = Google(inbox.sign_in, inbox.google)
    uri = f"file:{urllib.parse.quote(str(inbox.archive))}?mode=ro&immutable=1"
    model = Looks()
    result = {"searches": 0, "same": 0, "messages at Gmail": 0, "messages at Kami": 0, "messages at both": 0, "mail itself as expected": 0,
              "also in Kami's own copy": 0, "differences": {}}
    with contextlib.closing(sqlite3.connect(uri, uri=True)) as archive:
        saved = {id: json.loads(labels) if labels else [] for id, labels in archive.execute("SELECT id, labels FROM mail")}
        first, second = (int(d.timestamp() * 1000) for d in dates)
        mails = _ten_mails(archive, first, second, seed)
        with begin(dates[0], model, inbox=inbox) as host:
            for date in dates:
                host.move(date, within=600)
                now = int(date.timestamp() * 1000)
                for at, words in mails:
                    model.words = words
                    chat = host.new_chat()
                    host.say(chat, "Look it up")
                    answers = [json.dumps(i.get("output")) for i in host.requests(chat=chat, purpose="chat")[-1]["body"]["input"] if i.get("type") == "function_call_output"]
                    kami = re.findall(r"\b[0-9a-f]{16}\b", answers[0])
                    real = [m["id"] for m in google.get(MESSAGES, q=f"{words} before:{now // 1000}", maxResults=500).get("messages", [])]
                    if len(kami) >= 500 or len(real) >= 500:
                        kami, real = kami[:400], real[:400]  # The end of a cut-off page says nothing.
                    result["searches"] += 1
                    result["same"] += kami == real
                    result["messages at Gmail"] += len(real)
                    result["messages at Kami"] += len(kami)
                    result["messages at both"] += len(set(kami) & set(real))
                    wanted = [id for id in saved if arrived(id) == at]
                    result["mail itself as expected"] += (at <= now) == any(id in kami for id in wanted)
                    result["also in Kami's own copy"] += (at <= now) == any(id in answers[1] for id in wanted)
                    for id in set(kami) ^ set(real):
                        if id in kami:
                            kind = "only at Kami"
                        elif id not in saved:
                            kind = "only at Gmail: not in the copy"
                        elif "DRAFT" in saved[id]:
                            kind = "only at Gmail: a draft"
                        elif arrived(id) > now:
                            kind = "only at Gmail: arrived later by its id"
                        else:
                            kind = "only at Gmail: for another reason"
                        result["differences"][kind] = result["differences"].get(kind, 0) + 1
                    if kami != real and set(kami) == set(real):
                        result["differences"]["another order"] = result["differences"].get("another order", 0) + 1
            check(host)
            result["requests to Google"] = google.asked + len(host.notes("asked"))
    model.close()
    return result


def _size(folder: Path) -> int:
    return sum(p.stat().st_blocks * 512 for p in folder.rglob("*") if p.is_file())


def measure(inbox: Inbox, at: datetime, days: int) -> dict:
    """The time and disk that a run needs, with a scripted model that says nothing."""
    out = {"archive MB": inbox.archive.stat().st_size // 10**6}

    def timed(name, step):
        began = time.monotonic()
        value = step()
        out[name] = round(time.monotonic() - began, 1)
        return value

    host = timed("first start, s", lambda: begin(at, inbox=inbox))
    try:
        timed("halt, s", host.halt)
        out["folder MB"] = _size(host.folder) // 10**6
        free = os.statvfs(host.folder)
        copy = timed("copy, s", host.copy)
        try:
            now = os.statvfs(host.folder)
            out["disk for a copy MB"] = (free.f_bavail - now.f_bavail) * free.f_frsize // 10**6
            timed("start of a copy, s", copy.run)
            timed("one day, s", lambda: copy.move(days=1, within=900))
            if days > 1:
                timed(f"{days - 1} more days, s", lambda: copy.move(days=days - 1, within=3000))
            timed("check for the future, s", lambda: check(copy))
            out["folder afterwards MB"] = _size(copy.folder) // 10**6
            now = copy.inbox_now()
            out["mail seen"], out["state unknown"] = now["mail"], len(now["unknown"])
            out["entries left out"], out["entries deleted later"], out["mail binned since"] = len(now["changed"]), len(now["deleted"]), len(now["binned"])
        finally:
            copy.stop()
    finally:
        host.stop()
    return out


def main():
    p = argparse.ArgumentParser(prog="python -m kamisim.private", description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("what", choices=["prepare", "chats", "compare-search", "measure"])
    p.add_argument("--folder", type=Path, default=FOLDER)
    p.add_argument("--client", type=Path, default=CLIENT)
    p.add_argument("--dates", nargs=2, default=["2026-12-10", "2026-12-20"], help="for compare-search")
    p.add_argument("--seed", type=int, default=1, help="another one looks for ten other mails")
    p.add_argument("--from", dest="start", default="2026-12-01", help="for measure")
    p.add_argument("--days", type=int, default=1, help="for measure")
    a = p.parse_args()
    began = time.monotonic()
    inbox = prepare(a.folder, a.client)

    def day(text):
        return datetime.fromisoformat(text).replace(tzinfo=timezone.utc)

    if a.what == "prepare":
        with contextlib.closing(sqlite3.connect(f"file:{urllib.parse.quote(str(inbox.archive))}?mode=ro&immutable=1", uri=True)) as archive:
            result = {f"{table} rows": archive.execute(f"SELECT count(*) FROM {table}").fetchone()[0] for table in ("mail", "history", "events", "instances", "invitations")}
        result |= {"MB": inbox.archive.stat().st_size // 10**6, "seconds": round(time.monotonic() - began, 1)}
    elif a.what == "compare-search":
        result = compare_search(inbox, [day(d) for d in a.dates], a.seed)
    elif a.what == "chats":
        result = import_chats(a.folder, zone_of(inbox.archive))
    else:
        result = measure(inbox, day(a.start), a.days)
    print(json.dumps(result, indent=1))


if __name__ == "__main__":
    main()
