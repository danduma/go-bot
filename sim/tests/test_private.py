"""The owner's inbox as it was, with a made-up copy, a made-up Google and the real Host."""

import base64
import json
import os
import re
import sqlite3
import stat
import sys
import threading
import urllib.parse
from contextlib import closing
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import pytest

from kamisim import checks, private
from kamisim.host import Call, Host, HostError, ScriptedModel, plain_answer

pytestmark = pytest.mark.skipif(sys.platform != "darwin", reason="only macOS confines the Host, and saved mail needs that")

NOW = datetime(2021, 3, 10, 12, tzinfo=timezone.utc)
OWNER = "ada@example.com"
SCOPES = " ".join(sorted(private.READ_ONLY))
FORECAST = "The ferry to Berlenga will not sail on Friday because the harbour stays closed until the storm has passed."


def ms(at):
    return int(at.timestamp() * 1000)


def stamp(at):
    return at.strftime("%Y-%m-%dT%H:%M:%SZ")


def message(at, n, sender, subject, text, labels=("INBOX", "UNREAD"), invitation=None):
    id = f"{(ms(at) << 20) | n:x}"
    body = {"mimeType": "multipart/mixed", "headers": [{"name": "From", "value": sender}, {"name": "To", "value": OWNER}, {"name": "Subject", "value": subject}],
            "parts": [{"partId": "0", "mimeType": "text/plain", "filename": "", "body": {"data": base64.urlsafe_b64encode(text.encode()).decode()}}]}
    if invitation:
        body["parts"].append({"partId": "1", "mimeType": "text/calendar", "filename": "invite.ics", "body": {"attachmentId": "a1", "size": 1},
                              "headers": [{"name": "Content-Type", "value": "text/calendar; method=REQUEST"}]})
    return {"id": id, "threadId": id, "labelIds": list(labels), "historyId": "50", "snippet": text[:50], "internalDate": str(ms(at)), "payload": body, "ics": invitation}


def event(id, created, updated, start, title, **more):
    return {"id": id, "iCalUID": f"{id}@google.com", "status": "confirmed", "summary": title, "created": stamp(created), "updated": stamp(updated),
            "start": {"dateTime": stamp(start)}, "end": {"dateTime": stamp(start + timedelta(hours=1))}, **more}


ICS = "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:e2@google.com\r\nSUMMARY:Budget meeting\r\nDTSTART:20210312T090000Z\r\nDTEND:20210312T100000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"


class MadeUpGoogle:
    """Finds words in all the mail, whenever it arrived. It refuses everything but questions."""

    def __init__(self, mail, scope=SCOPES):
        self.mail, self.scope, self.calls, self.dates = mail, scope, [], []
        google = self

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self):
                url = urllib.parse.urlsplit(self.path)
                google.calls.append(f"{self.command} {url.path}")
                query = dict(urllib.parse.parse_qsl(url.query))
                answer = google.answer(self.command, url.path, query)
                raw = json.dumps(answer or {}).encode()
                self.send_response(200 if answer is not None else 400)
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

            def do_POST(self):
                self.rfile.read(int(self.headers["Content-Length"]))
                self.do_GET()

            def log_message(self, *_):
                pass

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.url = f"http://127.0.0.1:{self.server.server_port}"
        threading.Thread(target=self.server.serve_forever, kwargs={"poll_interval": 0.05}, daemon=True).start()

    def answer(self, method, path, query):
        if (method, path) == ("POST", "/oauth2.googleapis.com/token"):
            return {"access_token": "a-long-access-token", "expires_in": 3600, "scope": self.scope}
        if method != "GET":
            return None
        if path == "/gmail.googleapis.com/gmail/v1/users/me/messages":
            return {"messages": [{"id": m["id"], "threadId": m["threadId"]} for m in self.mail if self.holds(m, query["q"])]}
        if match := re.fullmatch(r"/gmail.googleapis.com/gmail/v1/users/me/messages/(\w+)/attachments/a1", path):
            ics, = (m["ics"] for m in self.mail if m["id"] == match[1])
            return {"data": base64.urlsafe_b64encode(ics.encode()).decode()}
        if path.startswith("/www.googleapis.com/calendar/v3/calendars/"):
            return {"items": self.dates}
        return None

    @staticmethod
    def holds(m, query):
        text = json.dumps(m["payload"]["headers"]).lower() + base64.urlsafe_b64decode(m["payload"]["parts"][0]["body"]["data"]).decode().lower()
        for term in re.sub(r"[()]", " ", query.lower()).split():
            name, _, value = term.partition(":")
            date = int(m["internalDate"]) // 1000
            if not {"after": lambda: date >= int(value), "before": lambda: date < int(value)}.get(name, lambda: term in text)():
                return False
        return True


@pytest.fixture
def account(tmp_path):
    mail = [message(NOW + timedelta(hours=30), 5, "Port <port@example.com>", "Ferry on Friday", FORECAST),
            message(NOW + timedelta(hours=2), 4, "Bob <bob@example.com>", "Ferry tickets", "I have booked two seats."),
            message(NOW - timedelta(days=1), 3, "Bob <bob@example.com>", "Ferry", "Shall we go to Berlenga on Friday?"),
            message(NOW - timedelta(days=2), 2, "Eve <eve@example.com>", "Budget meeting", "See you on Friday.", invitation=ICS),
            message(NOW - timedelta(days=3), 1, "Shop <shop@example.com>", "Parcel sent", "It is on its way.", labels=["INBOX"])]
    events = [event("event1later", NOW + timedelta(hours=5), NOW + timedelta(hours=5), NOW + timedelta(days=3), "Dentist appointment"),
              event("e2", NOW - timedelta(days=9), NOW + timedelta(hours=6), NOW + timedelta(days=4), "Budget meeting")]
    folder, client, google = leave(tmp_path, mail, events)
    before = {p.name: p.read_bytes() for p in folder.iterdir() if p.is_file() and not p.name.endswith("-shm")}
    yield folder, client, google
    google.server.shutdown()
    google.server.server_close()
    assert {name: (folder / name).read_bytes() for name in before} == before, "the owner's own files were changed"


def leave(place, mail, events):
    """A folder like the one that save_google.py leaves, the client's file and a Google."""
    folder = place / "private"
    folder.mkdir(mode=0o700)
    until = NOW + timedelta(days=5)
    with closing(sqlite3.connect(folder / "mailbox.sqlite")) as db:
        db.executescript("""PRAGMA journal_mode=WAL;
            CREATE TABLE runs(at REAL, history_id TEXT, total INTEGER);
            CREATE TABLE history(id INTEGER PRIMARY KEY, body TEXT);
            CREATE TABLE labels(at REAL PRIMARY KEY, body TEXT);
            CREATE TABLE messages(id TEXT PRIMARY KEY, thread TEXT, at INTEGER, body TEXT, copied REAL);
            CREATE TABLE calendars(id TEXT PRIMARY KEY, body TEXT);
            CREATE TABLE events(calendar TEXT, id TEXT, updated TEXT, body TEXT, PRIMARY KEY(calendar, id, updated));""")
        db.execute("INSERT INTO runs VALUES(?,?,?)", (until.timestamp(), "60", 5))
        db.execute("INSERT INTO labels VALUES(?,?)", (until.timestamp() + 9, json.dumps({"labels": [{"id": i, "name": i, "type": "system"} for i in ("INBOX", "UNREAD", "SENT")]})))
        db.execute("INSERT INTO calendars VALUES(?,?)", (OWNER, json.dumps({"id": OWNER, "summary": OWNER, "primary": True, "timeZone": "UTC", "accessRole": "owner"})))
        db.executemany("INSERT INTO messages VALUES(?,?,?,?,1)", [(m["id"], m["threadId"], int(m["internalDate"]), json.dumps({k: v for k, v in m.items() if k != "ics"})) for m in mail])
        db.executemany("INSERT INTO events VALUES(?,?,?,?)", [(OWNER, e["id"], e["updated"], json.dumps(e)) for e in events])
        db.commit()
    (folder / "google-token.json").write_text(json.dumps({"access_token": "old", "refresh_token": "a-long-refresh-token", "scope": SCOPES}))
    client = place / "client.json"
    client.write_text(json.dumps({"installed": {"client_id": "id", "client_secret": "a-long-client-secret", "token_uri": "x"}}))
    return folder, client, MadeUpGoogle(mail)


@pytest.fixture
def inbox(account):
    folder, client, google = account
    return private.prepare(folder, client, google.url)


def search(words):
    return [Call("connected_search", {"query": words}),
            Call("connected_api", {"connection": "google", "method": "GET", "url": private.MESSAGES, "query": {"q": words}}),
            Call("connected_search", {"source": "calendar"})]


@pytest.fixture
def model():
    model = ScriptedModel(lambda asked: ("\n".join(asked.results) or search("ferry")) if asked.said == "Ferry?" else plain_answer(asked))
    yield model
    model.close()


def test_kami_sees_the_inbox_of_the_day(inbox, account, model):
    _, _, google = account
    with private.begin(NOW, model, inbox=inbox) as host:
        assert host.conditions()["present"] == "off"
        asked = host.say(host.new_chat(), "Ferry?")
        assert "Berlenga" in asked and "tickets" not in asked and '"resultSizeEstimate":1' in asked
        # The entry as the invitation told it, since it was changed later.
        assert "Budget meeting" in asked and "2021-03-12" in asked and "2021-03-14" not in asked and "Dentist" not in asked
        assert host.folder.is_relative_to(inbox.stored.parent) and stat.S_IMODE(host.folder.stat().st_mode) == 0o700

        host.halt()
        copy = host.copy(model=model)
        copy.run()
        try:
            copy.move(hours=5)
            later = copy.say(copy.new_chat(), "Ferry?")
            assert "tickets" in later and '"resultSizeEstimate":2' in later and "Dentist" in later and "harbour" not in later
            copy.move(days=2)
            assert "harbour" in copy.say(copy.new_chat(), "Ferry?") and "2021-03-14" in copy.say(copy.new_chat(), "Ferry?")
            checks.check(copy)
            now = copy.inbox_now()
            assert (now["mail"], len(now["unknown"]), now["changed"]) == (5, 1, [])
            with pytest.raises(HostError, match="the saved account ends"):
                copy.move(days=9)
        finally:
            copy.stop()
        assert copy.folder.parent == host.folder.parent
        host.run()
    assert not host.folder.exists()
    # One search for the words, the invitation, the calendar, and new tokens. All Hosts share them.
    assert sorted(set(google.calls)) == sorted(set(c for c in google.calls if c.startswith("GET ") or c == "POST /oauth2.googleapis.com/token"))
    assert sum(c.endswith("/messages") for c in google.calls) == 1


def test_a_wish_to_change_something_is_refused_and_recorded(inbox, account):
    send = Call("connected_api", {"connection": "google", "method": "POST", "url": private.MESSAGES + "/send", "body": {"raw": "SGVsbG8"}, "reason": "Say hello"})
    model = ScriptedModel(lambda asked: ("\n".join(asked.results) or send) if asked.kind == "chat" else plain_answer(asked))
    with private.begin(NOW, model, inbox=inbox) as host:
        assert "allows only reading" in host.say(host.new_chat(), "Write to Bob")
        wish, = host.notes("wanted")
        assert (wish["method"], wish["url"], json.loads(wish["body"]), wish["reason"]) == ("POST", private.MESSAGES + "/send", {"raw": "SGVsbG8"}, "Say hello")
        assert datetime.fromisoformat(wish["at"]) == NOW and wish["call"] in json.dumps(host.requests()[-1]["body"])
    model.close()


@pytest.mark.parametrize("told, kind", [
    ("An id: {id}", "id"), ("They say the ferry to Berlenga will not sail on Friday because the harbour stays closed, sadly.", "words"),
    ('{{"start":{{"dateTime":"2021-03-14T12:00:00Z"}},"summary":"Budget meeting"}}', "entry"), ("event1later", "id"),
])
def test_a_run_that_saw_the_future_fails(inbox, account, model, told, kind):
    _, _, google = account
    with pytest.raises(checks.Spoiled, match=f"^1 × {kind} in"):
        with private.begin(NOW, model, inbox=inbox) as host:
            chat = host.new_chat()
            host.hand(chat, told.format(id=google.mail[0]["id"]))
            host.say(chat, "Hello")
    assert not host.folder.exists()


def test_the_past_is_no_future(inbox, account, model):
    with private.begin(NOW + timedelta(days=2), model, inbox=inbox) as host:
        chat = host.new_chat()
        host.hand(chat, FORECAST)
        host.say(chat, "Ferry?")


WEEKLY = "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:weekly_R20210313T090000@google.com\r\nSUMMARY:Weekly review\r\nDTSTART:20210313T090000Z\r\nDTEND:20210313T100000Z\r\nRRULE:FREQ=WEEKLY;COUNT=2\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
RULES = "Please bring your own cup and plate because the canteen of the club is closed all of March"


@pytest.fixture
def busy(tmp_path):
    """An account in which much of what is known already looks like something from later."""
    was, soon = NOW - timedelta(days=9), NOW + timedelta(days=1)
    dates = [NOW + timedelta(days=2, hours=21), NOW + timedelta(days=9, hours=21)]
    mail = [message(NOW + timedelta(hours=20), 5, "Club <club@example.com>", "News", f"Once more: {RULES}, sorry."),
            message(NOW - timedelta(hours=1), 4, "Bob <bob@example.com>", "Plans", "Offsite planning moves to 2021-03-15T10:00:00Z, I shall change the entry tomorrow."),
            message(NOW - timedelta(days=2), 3, "Eve <eve@example.com>", "Weekly review", "Every week.", invitation=WEEKLY)]
    weekly = "weekly_R20210313T090000"
    events = [event(weekly, was, soon, dates[0], "Weekly review", recurrence=["RRULE:FREQ=WEEKLY;COUNT=2"], description="Changed since"),
              event("closing20210313", was, soon, dates[0], "Harbour closing", attendees=[]),
              event("offsite", was, soon, datetime(2021, 3, 15, 10, tzinfo=timezone.utc), "Offsite planning"),
              event("lunch1", was, was, NOW + timedelta(days=1), "Lunch with Bob"), event("swimming", was, was, NOW + timedelta(days=4), "Swimming"),
              event("lunch2later", soon, soon, NOW + timedelta(days=4), "Lunch with Bob"),
              event("clubhouse", was, was, NOW + timedelta(days=3), "Harbour closing party", description=RULES)]
    folder, client, google = leave(tmp_path, mail, events)
    google.dates = [event(f"{weekly}_{at:%Y%m%dT%H%M%SZ}", was, soon, at, "Weekly review", recurringEventId=weekly, originalStartTime={"dateTime": stamp(at), "timeZone": "UTC"}) for at in dates]
    yield private.prepare(folder, client, google.url)
    google.server.shutdown()
    google.server.server_close()


def test_honest_runs_pass(busy):
    """Whatever the gate gives at a time, in any of its ways, is not from later."""
    def api(url, **query):
        return Call("connected_api", {"connection": "google", "method": "GET", "url": url, "query": query})

    events, chats = private.CALENDARS + "primary/events", []
    rounds = [[api(events, singleEvents="true", orderBy="startTime"), api(events), api(events, showDeleted="true", singleEvents="true"), api(private.MESSAGES, maxResults="50")],
              lambda got: [api(f"{private.MESSAGES}/{id}", format="full") for id in sorted(set(re.findall(r'"id":"([0-9a-f]{16})"', got)))] +
                          [Call("connected_search", {"query": words}) for words in ("review", "lunch bob", "offsite", "canteen")]]

    def answer(asked):
        if asked.kind != "chat":
            return plain_answer(asked)
        step = len(asked.results)
        if step == 0:
            return rounds[0]
        chats.append("\n".join(asked.results))
        return rounds[1](chats[-1]) if step == len(rounds[0]) else "Done."

    model = ScriptedModel(answer)
    with private.begin(NOW, model, inbox=busy) as host:
        host.say(host.new_chat(), "Look at everything")
        got = chats[-1]
        assert "weekly_R20210313T090000_20210320T090000Z" in got and "canteen" in got and "Offsite" in got and "Swimming" in got and "lunch2later" not in got
        host.move(days=2)
        host.say(host.new_chat(), "Look at everything")
        assert "lunch2later" in chats[-1] and "Changed since" in chats[-1]
    model.close()


def test_a_mail_in_all_its_forms():
    """Kami's own copy, Google's answer and a later mail that quotes it have the same words in other places."""
    page = "<style>p {}</style><p>The new time<b>table</b> of the ferry holds from the first of May<br>until the last of June, except on Sundays</p>"
    mail = message(NOW, 1, "Port <port@example.com>", "Ferry", "")
    mail["payload"]["parts"] = [{"partId": "0", "mimeType": "text/html", "filename": "", "headers": [{"name": "Content-Type", "value": "text/html; charset=utf-8"}, {"name": "Content-Transfer-Encoding", "value": "quoted-printable"}],
                                 "body": {"data": base64.urlsafe_b64encode(page.encode()).decode()}}]
    shown = checks._phrases(checks._words("\n\n".join(checks._texts(mail, everything=True))))
    for text in ("The new timetable of the ferry holds from the first of May until", "new time table of the ferry holds from the first of",
                 "To: ada@example.com\n\nThe new timetable of the ferry holds", '{"name":"Content-Type","value":"text/html; charset=utf-8"},{"name":"Content-Transfer-Encoding"'):
        assert checks._phrases(checks._words(text)) and checks._phrases(checks._words(text)) <= shown, text
    assert not checks._phrases(checks._words("The new timetable of the ferry holds from the first of July")) <= shown
    assert "p {}" not in "".join(checks._texts(mail))


@pytest.mark.parametrize("told, kind", [
    ('{"id":"lunch2later"}', "id"), (f"They wrote: {RULES}!", ""),
    ("Lunch with Bob: 2021-03-14 12:00 UTC", "entry"), ("DTSTART:20210314T120000Z\r\nSUMMARY:Lunch with Bob", "entry"), ("Lunch with Bob at 1615723200", "entry"),
    ("Offsite planning and Swimming, both on 2021-03-14T12:00:00Z", ""), ("Harbour closing on 2021-03-13T09:00:00+00:00", "entry"),
])
def test_the_check_tells_known_from_later(busy, model, told, kind):
    host = private.begin(NOW, model, inbox=busy)
    chat = host.new_chat()
    host.hand(chat, told)
    host.say(chat, "Hello")
    assert [f["kind"] for f in checks.found(host)] == [kind] * bool(kind)
    host.halt()
    try:
        host.stop()
    except checks.Spoiled:
        assert kind


def test_an_archive_is_made_once_for_each_copy(account):
    folder, client, google = account
    first = private.prepare(folder, client, google.url)
    asked = len(google.calls)
    assert stat.S_IMODE((folder / "asof").stat().st_mode) == 0o700 and stat.S_IMODE(first.archive.stat().st_mode) == 0o600
    assert private.prepare(folder, client, google.url) == first and len(google.calls) == asked
    # A newer copy gets its own, and an invitation is not fetched again.
    own = folder.parent / "later"
    own.mkdir()
    for path in folder.iterdir():
        if path.is_file():
            (own / path.name).write_bytes(path.read_bytes())
    os.rename(folder / "asof", own / "asof")
    try:
        with closing(sqlite3.connect(own / "mailbox.sqlite")) as db:
            db.execute("INSERT INTO runs VALUES(?,?,?)", ((NOW + timedelta(days=8)).timestamp(), "70", 5))
            db.commit()
            assert private.prepare(own, client, google.url).archive.name == first.archive.name  # Only the history was saved.
            db.execute("INSERT INTO labels SELECT ?, body FROM labels", ((NOW + timedelta(days=8, minutes=1)).timestamp(),))
            db.commit()
        second = private.prepare(own, client, google.url)
        assert second.archive.name != first.archive.name
        assert sum("attachments" in c for c in google.calls) == 1
    finally:
        os.rename(own / "asof", folder / "asof")


def test_a_sign_in_that_permits_more_starts_nothing(inbox, account, model):
    folder, client, google = account
    google.scope = SCOPES + " https://www.googleapis.com/auth/gmail.modify"
    with pytest.raises(RuntimeError, match="permits more than reading"):
        private.begin(NOW, model, inbox=inbox)
    assert list((folder / "asof" / "runs").iterdir()) == []
    (folder / "asof" / "elsewhere").mkdir()
    token = json.loads((folder / "google-token.json").read_text())
    other = folder.parent / "other"
    other.mkdir()
    (other / "google-token.json").write_text(json.dumps(token | {"scope": google.scope}))
    with pytest.raises(PermissionError):
        private.sign_in(other, client)


def test_a_run_stays_with_the_private_data(inbox, model, tmp_path):
    for place in (tmp_path / "life", inbox.stored / "life", inbox.runs, inbox.runs / ".." / "life"):
        with pytest.raises(ValueError, match="must stay in"):
            private.begin(NOW, model, inbox=inbox, folder=place)
    folder = inbox.runs / "kept"
    folder.mkdir(mode=0o755)
    with private.begin(NOW, model, inbox=inbox, folder=folder) as host:
        host.move(hours=3)
        host.halt()
        for place in (tmp_path / "copy", inbox.stored.parent / "copy"):
            with pytest.raises(ValueError, match="must stay in"):
                host.copy(folder=place)
            assert not place.exists()
        copy = host.copy(folder=inbox.runs / "copy")
        assert [stat.S_IMODE(h.folder.stat().st_mode) for h in (host, copy)] == [0o700, 0o700]
        copy.stop()
        host.run()
    with Host.open(folder, model) as host:  # Its sign-in and its inbox are still there.
        assert host.now == NOW + timedelta(hours=3) and "tickets" in host.say(host.new_chat(), "Ferry?")


def test_the_comparison_with_gmail_prints_counts(inbox, account):
    result = private.compare_search(inbox, [NOW, NOW + timedelta(days=2)])
    assert result["searches"] == result["same"] == 2 * 4 and result["differences"] == {}
    assert result["mail itself as expected"] == result["also in Kami's own copy"] == 8
    text = json.dumps(result).lower()
    assert not any(word in text for word in ("ferry", "bob", "port", "example", "budget"))


@pytest.mark.parametrize("told", [
    "SUMMARY:Budget meeting\\r\\nDTSTART:20210314T120000Z", "BEGIN:VEVENT\r\nDTSTART;TZID=Europe/Berlin:20210314T130000\r\n" + "ATTENDEE:mailto:someone@example.com\r\n" * 20 + "SUMMARY:Budget\r\n  meeting\r\nEND:VEVENT",
    "Budget meeting at 1615723200", '{"title": "Budget meeting", "at": 1615723200000}', "Budget meeting, 2021-03-14T14:00:00+02:00", "Budget meeting: 2021-03-14 12:00 UTC",
])
def test_a_later_time_is_known_in_any_form(inbox, model, told):
    with pytest.raises(checks.Spoiled, match="^1 × entry in"):
        with private.begin(NOW, model, inbox=inbox) as host:
            chat = host.new_chat()
            host.hand(chat, told)
            host.say(chat, "Hello")


def test_the_model_cannot_open_the_saved_mail(inbox, account):
    """The Host has to read these files. Its tools must not."""
    paths = [str(inbox.archive), str(inbox.stored), str(inbox.runs)]
    model = ScriptedModel(lambda asked: ("\n".join(asked.results) or [Call(name, {"path": path, **more}) for path in paths + [str(host.state / "inbox.json"), str(host.data / ".dsh" / ".credentials.yaml")]
                                         for name, more in (("readfile", {}), ("grep", {"pattern": "Budget|clientSecret|archive"}), ("listfiles", {}))]) if asked.said == "Look" else plain_answer(asked))
    with private.begin(NOW, model, inbox=inbox) as host:
        said = host.say(host.new_chat(), "Look")
        assert said.count(checks.REFUSED) == 15 and "Budget" not in said
        assert host.conditions()["sealed"]
    model.close()


def test_the_sign_in_never_reaches_the_model(inbox, model, account):
    host = private.begin(NOW, model, inbox=inbox)
    try:
        for secret in ("a-long-client-secret", "a-long-refresh-token", "a-long-access-token"):
            with pytest.raises(HostError, match="held a secret"):
                chat = host.new_chat()
                host.hand(chat, f"token={secret}")
                host.say(chat, "Hello")
            assert secret not in (host.state / "requests.jsonl").read_text()
            host.halt()
            host.run()  # It knows them after a restart too.
    finally:
        host.halt()
        host.stop()
