"""Runs Kami on the owner's real mail and calendar, as they were on a day in the past.

    python -m kamisim.private prepare          # after each run of save_google.py
    python -m kamisim.private compare-search   # against Gmail itself; prints only counts
    python -m kamisim.private measure          # time and disk of a run; prints only counts

    with private.life(datetime(2026, 12, 1, 8, tzinfo=UTC), model) as host:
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
import html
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
from datetime import datetime, timezone
from pathlib import Path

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
    """When the newest complete copy began, in milliseconds. One of the history alone has no
    messages, and `labels` is what a full one writes first."""
    labels = [at for at, in source.execute("SELECT at FROM labels")]
    runs = [at for at, in source.execute("SELECT at FROM runs ORDER BY at")]
    full = [at for at, following in zip(runs, runs[1:] + [float("inf")]) if any(at <= label < following for label in labels)]
    if not full:
        raise RuntimeError("the copy of the account is not complete; run save_google.py again")
    return int(full[-1] * 1000)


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


def _parts(payload):
    yield payload
    for part in payload.get("parts", []):
        yield from _parts(part)


def _calendar_parts(payload):
    """An invitation often comes twice in one mail, as text and as a file. One is enough."""
    found = [p for p in _parts(payload) if p.get("mimeType") in ("text/calendar", "application/ics")]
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


# ---- a run

def begin(at: datetime, model=None, *, inbox: Inbox | None = None, main=(), zone="UTC", folder: Path | None = None, binary: Path | None = None) -> Host:
    """A new account at the time `at`, connected to the owner's mail and calendar of that time.

    Its folder stays with the private data: a temporary one that goes when the Host stops, or
    `folder`, which must be there too. To run the same day several times, `halt` this Host once
    and `copy` it, so the mail is read in only once.
    """
    inbox = inbox or prepare()
    runs = inbox.stored.parent / "runs"
    if folder and not Path(folder).resolve().is_relative_to(runs.parent.parent):
        raise ValueError("a run on real mail must stay in the folder of the private data")
    place = folder or tempfile.mkdtemp(prefix="run-", dir=runs)
    return Host(place, binary or build(), model, zone=zone, keep=folder is not None, inbox=inbox)._started(at, main)


class SeenTooEarly(AssertionError):
    """The model was given something that had not happened yet."""


@contextlib.contextmanager
def life(at: datetime, model=None, **more):
    """`begin` with an end: the run fails if any model request holds something from its future."""
    with begin(at, model, **more) as host:
        yield host
        host.idle()
        check(host)


def check(host: Host):
    """Raises SeenTooEarly with counts. `too_early` has the details, which are private."""
    found = too_early(host)
    if found:
        kinds = [f["kind"] for f in found]
        raise SeenTooEarly(", ".join(f"{kinds.count(k)} × {k}" for k in sorted(set(kinds))) + " in requests from before their time")


def _strings(value):
    if isinstance(value, str):
        yield value
    elif isinstance(value, dict):
        for name, each in value.items():
            yield name
            yield from _strings(each)
    elif isinstance(value, list):
        for each in value:
            yield from _strings(each)


def _words(text: str) -> list[str]:
    return re.findall(r"\w+", re.sub(r"\\[nrt\"]", " ", text).lower())


_RUN = 10  # Ten words in a row are hardly the same by chance.


def _phrases(words):
    return {" ".join(words[i : i + _RUN]) for i in range(len(words) - _RUN + 1)}


def _text(message: dict) -> str:
    """Subject and text of a message, about as Kami gets them."""
    headers = {h["name"].lower(): h["value"] for h in message["payload"].get("headers", [])}
    plain, rich = "", ""
    for part in _parts(message["payload"]):
        data = part.get("body", {}).get("data")
        if data and part.get("mimeType") in ("text/plain", "text/html"):
            text = base64.urlsafe_b64decode(data + "==").decode(errors="replace")
            if part["mimeType"] == "text/plain":
                plain += text
            else:
                rich += html.unescape(re.sub(r"(?s)<(script|style|head).*?</\1>|<!--.*?-->|<[^>]*>", " ", text))
    return headers.get("subject", "") + "\n" + (plain if plain.strip() else rich)


def _arrived(id: str, date=0) -> int:
    try:
        return max(date or 0, int(id, 16) >> 20)
    except ValueError:
        return date or 0


def too_early(host: Host) -> list[dict]:
    """Everything in the recorded model requests that is from later than the request.

    This does not trust the Host: it looks in what the model got for ids of mail and entries that
    were not there yet, for ten words in a row from a mail that came later, and for the title of
    an entry next to a time that it got later.
    """
    # Each text counts at the first time it was sent. A chat repeats what it holds.
    first: dict[str, int] = {}
    with open(host.state / "requests.jsonl") as lines:
        for line in lines:
            request = json.loads(line)
            at = int(datetime.fromisoformat(re.sub(r"(\.\d{6})\d+", r"\1", request["at"])).timestamp() * 1000)
            for text in _strings(request["body"]):
                first[text] = min(first.get(text, at), at)
    if not first:
        return []
    start, found = min(first.values()), []
    with contextlib.closing(sqlite3.connect(f"file:{urllib.parse.quote(str(host.inbox.archive))}?mode=ro&immutable=1", uri=True)) as archive:
        born = {id: _arrived(id, date) for id, date in archive.execute("SELECT id, date FROM mail")}
        for body, in archive.execute("SELECT body FROM history"):  # Also mail that was binned since.
            for each in json.loads(body).get("messages", []):
                born.setdefault(each["id"], _arrived(each["id"]))
        for body, in archive.execute("SELECT body FROM events"):
            event = json.loads(body)
            if "created" in event:
                born[event["id"]] = int(datetime.fromisoformat(event["created"]).timestamp() * 1000)
        later = {id for id, at in born.items() if at > start}
        phrases: dict[str, tuple[int, str]] = {}
        for id in later:
            row = archive.execute("SELECT body FROM mail WHERE id=? AND body IS NOT NULL", (id,)).fetchone()
            for phrase in _phrases(_words(_text(json.loads(zlib.decompress(row[0]))))) if row else ():
                if phrase not in phrases or born[id] < phrases[phrase][0]:
                    phrases[phrase] = born[id], id
        entries = _entry_times(archive)
        suspects = {}
        for text, at in first.items():
            for id in set(re.findall(r"[0-9a-z_]{10,}", text)) & later:
                if born[id] > at:
                    found.append({"kind": "id", "item": id, "at": at, "from": born[id]})
            for phrase in _phrases(_words(text)) & phrases.keys():
                if phrases[phrase][0] > at:
                    suspects.setdefault(phrase, at)
            for title, times in entries.items():
                for place in re.finditer(re.escape(title), text):
                    near = text[max(0, place.start() - 250) : place.end() + 500]  # Not the time of another entry.
                    found += [{"kind": "entry", "item": title, "at": at, "from": since} for when, since in times.items() if since > at and when in near]
        if suspects:  # Newsletters repeat themselves, so an older mail may have the same words.
            last = max(suspects.values())
            for id, date, body in archive.execute("SELECT id, date, body FROM mail WHERE body IS NOT NULL"):
                if born[id] <= last:
                    for phrase in _phrases(_words(_text(json.loads(zlib.decompress(body))))) & suspects.keys():
                        if born[id] <= suspects[phrase]:
                            del suspects[phrase]
        items = {phrases[phrase][1]: (at, phrases[phrase][0]) for phrase, at in suspects.items()}
        found += [{"kind": "words", "item": id, "at": at, "from": since} for id, (at, since) in items.items()]
    return found


def _entry_times(archive) -> dict[str, dict[str, int]]:
    """For each title in the calendar its starts, and since when anybody could know them."""
    invited = {}  # An invitation told it before the version that was saved.
    for mail, date, body in archive.execute("SELECT id, date, i.body FROM invitations i JOIN mail ON id=i.mail"):
        body = re.sub(r"\r?\n[ \t]", "", body)
        for uid in re.findall(r"(?m)^UID:(.*?)\s*$", body):
            for start in re.findall(r"(?m)^DTSTART.*?:([\dT]+)", body):
                invited[uid, start] = min(invited.get((uid, start), _arrived(mail, date)), _arrived(mail, date))
    times: dict[str, dict[str, int]] = {}
    for body, in archive.execute("SELECT body FROM events UNION ALL SELECT body FROM instances"):
        event = json.loads(body)
        title, start = event.get("summary", ""), event.get("start", {})
        when = start.get("dateTime") or start.get("date")
        if len(title) < 6 or not when:
            continue
        since = int(datetime.fromisoformat(event["updated"]).timestamp() * 1000)
        if "originalStartTime" in event and event["originalStartTime"] == start or event.get("status") == "cancelled":
            since = int(datetime.fromisoformat(event["created"]).timestamp() * 1000)
        since = min(since, invited.get((event.get("iCalUID"), re.sub(r"[-:]", "", when[:19])), since))
        known = times.setdefault(title, {})
        known[when] = min(known.get(when, since), since)
    return times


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
        at = _arrived(id, date)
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
        saved = {id: (date, json.loads(labels) if labels else []) for id, date, labels in archive.execute("SELECT id, date, labels FROM mail")}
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
                    wanted = [id for id, (since, _) in saved.items() if _arrived(id, since) == at]
                    result["mail itself as expected"] += (at <= now) == any(id in kami for id in wanted)
                    result["also in Kami's own copy"] += (at <= now) == any(id in answers[1] for id in wanted)
                    for id in set(kami) ^ set(real):
                        since, labels = saved.get(id, (None, []))
                        if id in kami:
                            kind = "only at Kami"
                        elif id not in saved:
                            kind = "only at Gmail: not in the copy"
                        elif "DRAFT" in labels:
                            kind = "only at Gmail: a draft"
                        elif _arrived(id, since) > now:
                            kind = "only at Gmail: dated earlier than it arrived"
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
    p.add_argument("what", choices=["prepare", "compare-search", "measure"])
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
    else:
        result = measure(inbox, day(a.start), a.days)
    print(json.dumps(result, indent=1))


if __name__ == "__main__":
    main()
