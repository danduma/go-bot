"""Kami beside two others, with made-up chats, a made-up account and the real Host."""

import json
import re
import sqlite3
import stat
import sys
import threading
import urllib.error
import urllib.request
from contextlib import closing
from datetime import date, datetime, timedelta, timezone

import kamis
import pytest

from kamisim import compare, judge, life, private
from kamisim.cli import Spent
from kamisim.host import Call, ScriptedModel, build, plain_answer
from kamisim.report import comparison
from kamisim.run import Refused
from test_private import OWNER, event, leave, message

mac = pytest.mark.skipif(sys.platform != "darwin", reason="only macOS confines the Host, and saved mail needs that")


def at(day, hour, minute=0):
    return datetime(2021, 3, day, hour, minute, tzinfo=timezone.utc)


MUSE = [
    {"time": "2021-03-10T09:30:00Z", "from": "muse", "text": "The ferry to Berlenga is cancelled because of the storm. Shall I ask the Port for the refund of 48.50 EUR?", "buttons": [{"label": "Yes"}, {"label": "No"}]},
    {"time": "2021-03-10T09:40:00Z", "from": "user", "text": "Yes please. Always tell me about storms first.", "reactions": ["👍"]},
    {"time": "2021-03-10T16:00:00Z", "from": "user", "text": "Find me a hotel with a pool in Peniche"},
    {"time": "2021-03-10T16:01:00Z", "from": "muse", "text": "Hotel Atlantic has a pool: https://hotel.example/pool"},
    {"time": "2021-03-11T09:00:00Z", "from": "muse", "text": "The spring sale of the Garden Shop ends on 19 March."},
    {"time": "2021-03-11T09:05:00Z", "from": "user", "text": "Not interested", "tap": True},
]
DOT = [
    {"timestamp": at(9, 10, 5).timestamp(), "role": "assistant", "content": [{"type": "text", "text": "Your tickets for the ferry to Berlenga are booked: Friday at 2:30 pm."}]},
    {"timestamp": at(10, 14, 30).timestamp() * 1000, "role": "user", "content": "The blood test results from the clinic are fine, I called them."},
    {"timestamp": at(10, 14, 31).timestamp(), "role": "assistant", "content": "Good to hear."},
    {"timestamp": at(12, 9).timestamp(), "role": "assistant", "content": "The clinic sent your blood test results."},
]


@pytest.fixture(autouse=True)
def days(monkeypatch):
    monkeypatch.setattr(compare, "PLACES", {"dot": (date(2021, 3, 9), date(2021, 3, 12)), "muse": (date(2021, 3, 10), date(2021, 3, 11))})


def given_chats(place, muse=MUSE, dot=DOT):
    paths = {}
    for name, value in {"dot": {"messages": dot}, "muse": muse}.items():
        paths[name] = place / f"{name}.json"
        paths[name].write_text(json.dumps(value))
    return paths


# ---- the chats

def test_two_chats_become_one_format(tmp_path):
    counts = private.import_chats(tmp_path / "private", "UTC", given_chats(tmp_path))
    assert (counts["muse"]["from the owner"], counts["muse"]["of these taps"], counts["muse"]["from the assistant"]) == (3, 1, 3)
    assert (counts["muse"]["exchanges"], counts["muse"]["begun by the assistant"]) == (3, 2)
    muse, dot = (private.chat(tmp_path / "private", name) for name in ("muse", "dot"))
    assert muse[0].options == ("Yes", "No") and muse[1].reactions == ("👍",) and [m.own for m in muse] == [True, False, False, False, True, False]
    assert [m.at for m in dot] == [at(9, 10, 5), at(10, 14, 30), at(10, 14, 31), at(12, 9)] and dot[0].text.startswith("Your tickets")
    path = tmp_path / "private" / "chats" / "muse.json"
    assert stat.S_IMODE(path.stat().st_mode) == 0o600 and stat.S_IMODE(path.parent.stat().st_mode) == 0o700


@pytest.mark.parametrize("change, problem", [
    (lambda m: m.pop("from"), "message 2 has no who; its fields are reactions, text, time"), (lambda m: m.update(time="soon"), "the time of message 2 cannot be read"),
    (lambda m: m.update({"from": "ada"}), ""),
])
def test_a_chat_in_another_format_is_refused_without_its_words(tmp_path, change, problem):
    muse = [dict(m) for m in MUSE[:2]]
    change(muse[1])
    with pytest.raises(private.Unreadable, match=re.escape(problem or "all messages are from one side")) as error:
        private.read_chat(given_chats(tmp_path, muse=muse)["muse"], "muse", "UTC")
    assert "storm" not in str(error.value)


def test_a_time_without_a_zone_is_the_owners(tmp_path):
    muse = [m | {"time": m["time"].removesuffix("Z")} for m in MUSE]
    messages, unused = private.read_chat(given_chats(tmp_path, muse=muse)["muse"], "muse", "Europe/Berlin")
    assert messages[0].at == at(10, 8, 30) and unused == []


# ---- an account and both chats

def mails():
    found = [message(at(9, 10), 1, "Port <port@example.com>", "Ferry tickets to Berlenga", "Two seats are booked for Friday, 14:30. You paid 48.50 EUR."),
             message(at(10, 9), 2, "Port <port@example.com>", "Berlenga ferry cancelled", "The ferry of Friday, 14:30, will not sail because of a storm. You get 48.50 EUR back."),
             message(at(10, 14), 3, "Clinic <clinic@example.com>", "Blood test results", "Your results are ready."),
             message(at(11, 8), 4, "Garden Shop <shop@example.com>", "Spring sale", "Everything must go by 19 March.", labels=["INBOX", "UNREAD", "CATEGORY_PROMOTIONS"]),
             message(at(11, 12), 5, "Club <club@example.com>", "Choir rehearsal", "We need your answer on Thursday."),
             message(at(11, 18), 6, OWNER, "Re: Choir rehearsal", "I shall be there.", labels=["SENT"]),
             message(at(12, 10), 7, "Eve <eve@example.com>", "Invitation", "Please come.", invitation="BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:budget@google.com\r\nSUMMARY:Budget meeting\r\nDTSTART:20210319T090000Z\r\nDTEND:20210319T100000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")]
    found[5]["threadId"] = found[4]["threadId"]
    return found


def calendar():
    eve = {"organizer": {"email": "eve@example.com"}}
    dentist = {"organizer": {"email": "dentist@example.com", "displayName": "Dentist"}}
    return [event("dentist00", at(9, 11), at(9, 11), at(11, 15), "Dentist appointment", **dentist), event("dentist00", at(9, 11), at(10, 11), at(12, 15), "Dentist appointment", **dentist),
            event("picnic000", at(9, 12), at(9, 12), at(12, 12), "Picnic by the lake", **eve), event("picnic000", at(9, 12), at(11, 13), at(12, 12), "Picnic by the lake", **eve) | {"status": "cancelled"},
            event("budget", at(12, 10), at(12, 10), at(19, 9), "Budget meeting", **eve),
            event("swimming0", at(10, 13), at(10, 13), at(12, 7), "Swimming", organizer={"email": OWNER, "self": True})]


class Known:
    """What the tests below start from: everything that `prepare` makes."""

    def __init__(self, place, mail=None, entries=None, binary=None):
        place.mkdir()
        self.private, self.client, self.google = leave(place, mail or mails(), entries or calendar())
        self.inbox = private.prepare(self.private, self.client, self.google.url)
        private.import_chats(self.private, "UTC", given_chats(place))
        self.folder = compare.Folder(self.private)
        self.counts = compare.prepare(self.folder, self.inbox, binary or build())

    def id(self, title, kind="mail"):
        one, = (e.id for e in self.folder.events if e.title == title and e.kind == kind)
        return one

    def fresh(self):
        return compare.Folder(self.private)


    def close(self):
        self.google.server.shutdown()
        self.google.server.server_close()


@pytest.fixture
def known(tmp_path):
    known = Known(tmp_path / "account")
    yield known
    known.close()


@mac
def test_events_are_what_the_account_showed(known):
    found = [(e.kind, e.title, e.at) for e in known.folder.events]
    assert found == sorted([
        ("mail", "Ferry tickets to Berlenga", at(9, 10)), ("meeting", "Dentist appointment", at(9, 11)), ("meeting", "Picnic by the lake", at(9, 12)), ("mail", "Berlenga ferry cancelled", at(10, 9)),
        ("change", "Dentist appointment", at(10, 11)), ("meeting", "Swimming", at(10, 13)), ("mail", "Blood test results", at(10, 14)), ("mail", "Spring sale", at(11, 8)), ("mail", "Choir rehearsal", at(11, 12)),
        ("cancellation", "Picnic by the lake", at(11, 13)), ("mail", "Invitation", at(12, 10)),  # The invitation and its entry are one event.
    ], key=lambda each: each[2])
    by_title = {(e.title, e.kind): e for e in known.folder.events}
    assert by_title["Swimming", "meeting"].own and not by_title["Dentist appointment", "change"].own
    assert "2021-03-12T15:00" in by_title["Dentist appointment", "change"].text and "2021-03-11T15:00" in by_title["Dentist appointment", "meeting"].text
    assert known.folder.read("about.json")["answered"] == {known.id("Choir rehearsal"): at(11, 18).isoformat()}


@mac
def test_what_was_replaced_before_the_days_is_not_missed(tmp_path):
    def entry(id, title, updated, start, **more):
        made = at(7, 12) if id.startswith("before") else at(9, 8)
        return event(id, made, updated, start, title, organizer={"email": "eve@example.com"}, **more)

    invitation = "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:mailed000@google.com\r\nSUMMARY:Roof inspection\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
    entries = [entry("moved0000", "Piano lesson", at(9, 8), at(11, 9)), entry("moved0000", "Piano lesson", at(9, 12), at(11, 15)),
               entry("dropped00", "Garden party", at(9, 8), at(11, 10)), entry("dropped00", "Garden party", at(9, 13), at(11, 10), status="cancelled"),
               # The mail stands for this change, so the change is no entry of its own.
               entry("mailed000", "Roof inspection", at(9, 8), at(11, 11)), entry("mailed000", "Roof inspection", at(9, 14), at(11, 16)),
               # These ended before the days of anybody began.
               entry("before000", "Chess evening", at(7, 12), at(11, 18)), entry("before000", "Chess evening", at(8, 12), at(11, 18), status="cancelled"),
               entry("before111", "Book circle", at(7, 12), at(11, 19)), entry("before111", "Book circle", at(8, 12), at(25, 19)),
               # And this one changed while Muse was there, so its first version was still news then.
               entry("during000", "Tax advice", at(9, 8), at(11, 12)), entry("during000", "Tax advice", at(10, 12), at(11, 17))]
    known = Known(tmp_path / "account", [*mails(), message(at(9, 14), 9, "Eve <eve@example.com>", "Updated: Roof inspection", "It is later.", invitation=invitation)], entries)
    try:
        folder = known.fresh()
        compare.put(folder.path / "marks.json", {e.id: {"wanted": True, "soon": "later"} for e in folder.events if e.entry})
        found = compare.Comparison(known.fresh(), "today")
        first, last = compare.window("muse", "UTC")
        assert sorted((e.title, e.kind) for e in found.events if e.entry and found._within(e, first, last)) == [("Piano lesson", "change"), ("Tax advice", "change"), ("Tax advice", "meeting")]
        assert not {"Chess evening", "Book circle"} & {e.title for e in found.events}
        told = {e.id: compare.Told(compare.Message("kami:1", at(10, 9), "assistant", "Piano lesson at 15:00", own=True)) for e in found.events if (e.title, e.kind) == ("Piano lesson", "change")}
        row, = found.table(first, last, [("kami", "muse", told)])
        assert (row["count"]["right"], row["count"]["missed"], row["score"]) == (1, 2, 10)
    finally:
        known.close()


@pytest.mark.parametrize("zone, day, inside", [("UTC", 11, True), ("UTC", 12, False), ("America/New_York", 10, True), ("America/New_York", 12, False), ("Asia/Tokyo", 10, True), ("Asia/Tokyo", 12, False), ("UTC", 9, False)])
def test_a_whole_day_begins_at_the_owners_midnight(zone, day, inside):
    first, last = compare.window("muse", zone)
    made = {"id": "trip", "created": "2021-03-08T09:00:00Z", "summary": "Trip to Porto", "start": {"date": f"2021-03-{day:02}"}, "end": {"date": "2021-03-20"}}
    with closing(sqlite3.connect(":memory:")) as db:
        db.execute("CREATE TABLE events(id TEXT, body TEXT)")
        db.execute("INSERT INTO events VALUES('trip', ?)", (json.dumps(made),))
        assert [e.title for e in compare._entries(db, [(int(at(8, 9).timestamp() * 1000), made)], first, last, zone)] == ["Trip to Porto"] * inside


@mac
def test_a_trip_made_earlier_is_scored(tmp_path):
    trip = event("trip00000", at(9, 8), at(9, 8), at(11, 0), "Trip to Porto", organizer={"email": "eve@example.com"}) | {"start": {"date": "2021-03-11"}, "end": {"date": "2021-03-13"}}
    known = Known(tmp_path / "account", entries=[trip])
    try:
        id = known.id("Trip to Porto", "meeting")
        compare.put(known.folder.path / "marks.json", {id: {"wanted": True, "soon": "today"}})
        found = compare.Comparison(known.fresh(), "today")
        row, = found.table(*compare.window("muse", "UTC"), [("kami", "muse", {})])
        assert row["count"]["missed"] == 1 and row["score"] == 5
    finally:
        known.close()


@mac
def test_an_invitation_with_marks_in_its_title_is_one_event(tmp_path):
    title = "Lunch, Bob; Eve \\ all"
    invitation = "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:lunch0000@google.com\r\nSUMMARY:Lunch\\, Bob\\; Eve \\\\ all\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
    known = Known(tmp_path / "account", [*mails(), message(at(10, 10), 9, "Eve <eve@example.com>", "Please join us", "Come.", invitation=invitation)],
                  [event("lunch0000", at(10, 10), at(10, 10), at(11, 12), title, organizer={"email": "eve@example.com"})])
    try:
        assert [(e.kind, e.title) for e in known.folder.events if e.at == at(10, 10)] == [("mail", "Please join us")]
    finally:
        known.close()


ROOF = "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:roof00000@google.com\r\nSUMMARY:Roof inspection\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"


@pytest.mark.parametrize("mailed, versions, counted", [
    ([at(9, 8)], [(at(9, 8), at(11, 11))], [("mail", at(9, 8))]),
    ([at(9, 8)], [(at(9, 8), at(25, 11))], []),
    ([at(10, 8)], [(at(10, 8), at(11, 11))], [("mail", at(10, 8))]),  # It came and takes place in these days.
    ([at(9, 8), at(9, 8, 4)], [(at(9, 8), at(11, 11))], [("mail", at(9, 8))]),  # Sent twice.
    # Only the version that stood when Muse came counts, whether a mail told of it or not.
    ([at(9, 8), at(9, 14)], [(at(9, 8), at(11, 11)), (at(9, 14), at(11, 16))], [("mail", at(9, 14))]),
    ([at(9, 8), at(9, 8, 5)], [(at(9, 8), at(11, 11)), (at(9, 8, 5), at(11, 16))], [("mail", at(9, 8, 5))]),
    ([at(9, 8)], [(at(9, 8), at(11, 11)), (at(9, 14), at(11, 16))], [("change", at(9, 14))]),
    ([at(9, 8)], [(at(9, 8), at(11, 11)), (at(9, 14), at(25, 16))], []),
    ([at(9, 8)], [(at(9, 8), at(25, 11)), (at(9, 8, 5), at(11, 16))], [("mail", at(9, 8))]),  # One mail stands for both.
    ([at(9, 8)], [(at(9, 8), at(11, 11)), (at(9, 14), None)], []),
    ([at(9, 8), at(9, 14)], [(at(9, 8), at(11, 11)), (at(9, 14), None)], []),
    ([at(9, 8)], [(at(9, 8), at(11, 11)), (at(9, 8, 5), None)], []),
])
def test_an_invitation_by_mail_counts_once_for_its_meeting(tmp_path, monkeypatch, mailed, versions, counted):
    mail = [message(when, n, "Eve <eve@example.com>", "Please join us", "Come.", invitation=ROOF) for n, when in enumerate(mailed)]
    entries = [event("roof00000", versions[0][0], when, starts or versions[0][1], "Roof inspection", organizer={"email": "eve@example.com"}, **({} if starts else {"status": "cancelled"})) for when, starts in versions]
    # The Host's program lists the versions of an entry. Here they are written down, so that no Host is built.
    monkeypatch.setattr(compare.checks, "_calendar", lambda binary, archive: [(int(when.timestamp() * 1000), entry) for (when, starts), entry in zip(versions, entries) if starts])
    known = Known(tmp_path / "account", mail, entries, binary="none")
    try:
        compare.put(known.folder.path / "marks.json", {e.id: {"wanted": True, "soon": "later"} for e in known.folder.events})
        found = compare.Comparison(known.fresh(), "today")
        first, last = compare.window("muse", "UTC")
        assert [(e.kind, e.at) for e in found.events if found._within(e, first, last)] == counted
        row, = found.table(first, last, [("kami", "muse", {})])
        assert row["count"] == ({"missed": len(counted)} if counted else {}) and row["score"] == 5 * len(counted)
    finally:
        known.close()


def invitation(title, uid="", more=()):
    return "\r\n".join(["BEGIN:VCALENDAR", "BEGIN:VEVENT", *more, *([f"UID:{uid}"] if uid else []), f"SUMMARY:{title}", "END:VEVENT", "END:VCALENDAR", ""])


def scored(tmp_path, monkeypatch, mail, entries, versions):
    """What happened in Muse's days, and the score of a Kami that said nothing although all was wanted."""
    monkeypatch.setattr(compare.checks, "_calendar", lambda binary, archive: [(int(when.timestamp() * 1000), body) for when, body in versions])
    known = Known(tmp_path / "account", mail, entries, binary="none")
    try:
        compare.put(known.folder.path / "marks.json", {e.id: {"wanted": True, "soon": "later"} for e in known.folder.events})
        found = compare.Comparison(known.fresh(), "today")
        first, last = compare.window("muse", "UTC")
        row, = found.table(first, last, [("kami", "muse", {})])
        return [(e.kind, e.title, e.at) for e in found.events if found._within(e, first, last)], row["score"]
    finally:
        known.close()


UTC_11 = {"dateTime": "2021-03-11T11:00:00Z", "timeZone": "UTC"}


@pytest.mark.parametrize("mailed, saved, changed", [
    (UTC_11, {"dateTime": "2021-03-11T12:00:00+01:00", "timeZone": "Europe/Berlin"}, False),
    (UTC_11, {"dateTime": "2021-03-11T11:00:00+01:00", "timeZone": "Europe/Berlin"}, True),  # The clock shows the same, but it is an hour earlier.
    ({"date": "2021-03-11"}, {"date": "2021-03-11"}, False),
    ({"date": "2021-03-11"}, {"date": "2021-03-12"}, True),
    ({"date": "2021-03-11"}, {"dateTime": "2021-03-11T00:00:00Z"}, True),  # A whole day is no meeting at midnight.
])
@pytest.mark.parametrize("name", ["start", "end"])
def test_a_meeting_changes_only_if_its_time_does(tmp_path, monkeypatch, name, mailed, saved, changed):
    """The Host tells the first version in the words of the invitation, and Google the later one in its own."""
    mail = [message(at(10, 8), 1, "Eve <eve@example.com>", "Please join us", "Come.", invitation=invitation("Roof inspection", "roof00000@google.com", ["DTSTART:20210311T110000Z", "DTEND:20210311T120000Z", "LOCATION:"]))]
    accepted = event("roof00000", at(10, 8), at(10, 14), at(11, 11), "Roof inspection", organizer={"email": "eve@example.com"}) | {name: saved}
    invited = accepted | {"updated": "2021-03-10T08:00:00.000Z", "location": "", name: mailed}
    found, score = scored(tmp_path, monkeypatch, mail, [accepted], [(at(10, 8), invited), (at(10, 14), accepted)])
    assert found == [("mail", "Please join us", at(10, 8))] + [("change", "Roof inspection", at(10, 14))] * changed
    assert score == 5 * len(found)


@pytest.mark.parametrize("more", [[], ["BEGIN:VALARM", "UID:old000000@google.com", "SUMMARY:Alarm", "END:VALARM"]])  # A reminder has a UID of its own.
def test_deleting_an_entry_leaves_another_of_that_title(tmp_path, monkeypatch, more):
    """The organizer made a new entry with the title of an old one, and then deleted the old one."""
    eve = {"organizer": {"email": "eve@example.com"}}
    old, new = event("old000000", at(8, 8), at(8, 8), at(25, 11), "Roof inspection", **eve), event("roof00000", at(9, 8, 3), at(9, 8, 3), at(11, 11), "Roof inspection", **eve)
    deleted = old | {"status": "cancelled", "updated": "2021-03-09T08:05:00Z"}
    mail = [message(at(9, 8, 3), 1, "Eve <eve@example.com>", "Please join us", "Come.", invitation=invitation("Roof inspection", "roof00000@google.com", more))]
    assert scored(tmp_path, monkeypatch, mail, [old, deleted, new], [(at(8, 8), old), (at(9, 8, 3), new)]) == ([("mail", "Please join us", at(9, 8, 3))], 5)


@pytest.mark.parametrize("mailed, saved", [("", "roof00000@google.com"), ("roof00000@google.com", None), ("", None)])
def test_an_invitation_without_a_uid_is_known_by_its_title(tmp_path, monkeypatch, mailed, saved):
    entry = event("roof00000", at(9, 8), at(9, 8), at(11, 11), "Roof inspection", organizer={"email": "eve@example.com"}) | {"iCalUID": saved}
    entry = {name: value for name, value in entry.items() if value is not None}
    mail = [message(at(9, 8), 1, "Eve <eve@example.com>", "Please join us", "Come.", invitation=invitation("Roof inspection", mailed))]
    assert scored(tmp_path, monkeypatch, mail, [entry], [(at(9, 8), entry)]) == ([("mail", "Please join us", at(9, 8))], 5)


def test_an_answer_to_the_owners_own_invitation_is_no_news_of_the_meeting(tmp_path, monkeypatch):
    entry = event("roof00000", at(9, 8), at(9, 8), at(11, 11), "Roof inspection", organizer={"email": OWNER, "self": True})
    monkeypatch.setattr(compare.checks, "_calendar", lambda binary, archive: [(int(at(9, 8).timestamp() * 1000), entry)])
    known = Known(tmp_path / "account", [message(at(9, 8, 5), 1, "Eve <eve@example.com>", "Accepted: Roof inspection", "Yes.", invitation=ROOF)], [entry], binary="none")
    try:
        found = compare.Comparison(known.fresh(), "today")
        assert len(found.events) == 1 and not found._within(found.events[0], *compare.window("muse", "UTC"))
    finally:
        known.close()


@mac
def test_messages_find_their_events(known):
    links, chats = known.folder.links(), known.folder.chats
    assert [links.of(m) for m in chats["muse"]][:5:4] == [[known.id("Berlenga ferry cancelled")], [known.id("Spring sale")]]
    assert links.of(chats["muse"][3]) == [] and links.of(chats["dot"][0]) == [known.id("Ferry tickets to Berlenga")] and links.of(chats["dot"][3]) == [known.id("Blood test results")]
    # The owner knows better, and is not overwritten.
    compare.put(known.folder.path / "corrections.json", {"links": {"muse:1": []}, "sources": {}})
    compare.prepare(known.fresh(), known.inbox, build())
    assert known.fresh().links().of(chats["muse"][0]) == []
    compare.put(known.folder.path / "corrections.json", {"links": {"muse:1": ["mail:0"]}, "sources": {}})
    with pytest.raises(Refused, match="events that do not exist: mail:0"):
        known.fresh().corrections


@mac
def test_the_script_says_what_stands_by_itself(known):
    muse = {line["id"]: line for line in known.folder.read("script-muse.json")}
    assert [(id, line["kind"], line["to"], line["statement"]) for id, line in muse.items()] == [
        ("muse:2", "answer", ["muse:1"], "Always tell me about storms first."), ("muse:3", "alone", [], ""), ("muse:6", "answer", ["muse:5"], "")]
    assert [line["kind"] for line in known.folder.read("script-dot.json")] == ["alone"]


# ---- Kami in their place

class Kami(ScriptedModel):
    """Looks at the mail every three hours and when new mail wakes it, and tells of the ferry if it
    is a watchful one. A slow one leaves that to the look after the one that found it."""

    def __init__(self, watchful=True, slow=False):
        self.watchful, self.waits, self.turns, self.told, self.said = watchful, slow, 0, False, []
        super().__init__(self._answer)

    def _answer(self, asked):
        if asked.kind == "background":
            return self._look(asked)
        if asked.kind == "chat":
            if "will not sail" in asked.said:
                return "The ferry to Berlenga on Friday at 14:30 is cancelled. The Port pays 50 EUR back."
            self.said.append(asked.said)
        return plain_answer(asked)

    def _look(self, asked):
        if not asked.results:
            self.turns += 1
            return [Call("connected_search", {"query": "ferry"}),
                    Call("background_progress", {"operation": "create", "at": (at(10, 0, 20) + timedelta(hours=3 * self.turns)).isoformat(), "purpose": "Look at the mail"})]
        if self.watchful and not self.told and "will not sail" in "\n".join(asked.results):
            if self.waits:
                self.waits = False
                return "Nothing."
            self.told = True
            return Call("message_owner", {"text": "The ferry of Friday will not sail.", "important": True, "chance": 0.9, "reason": "They asked for it"})
        return "Nothing."


def play(known, make, name="today", times=1, **more):
    folder = known.fresh()
    broken = compare.run(folder, name, known.inbox, build(), make, "muse", times=times, tokens=5_000_000, say=lambda _: None, **more)
    return broken, folder


@mac
def test_kami_lives_through_the_days_of_another(known):
    models = []

    def make():
        models.append(Kami(watchful=len(models) != 1))
        return models[-1]

    broken, folder = play(known, make, times=2)
    assert broken == 0, folder.runs("today", "broken")
    watchful, silent = folder.runs("today", "days")
    told, = (m for m in watchful["messages"] if m["own"])
    # The mail of 9:00 wakes it, before its own look at 9:20.
    assert "14:30" in told["text"] and datetime.fromisoformat(told["at"]) == at(10, 9) and told["looked"] == {"searches": 1, "opened": 0}
    # It raised the matter, so it gets the answer. The other one only hears the rule in it.
    assert [(s["id"], s["how"], s["text"]) for s in watchful["sent"]] == [("muse:2", "as an answer", MUSE[1]["text"]), ("muse:3", "as it was", MUSE[2]["text"])]
    assert [(s["id"], s["how"], s["text"]) for s in silent["sent"]] == [("muse:2", "as a statement", "Always tell me about storms first."), ("muse:3", "as it was", MUSE[2]["text"])]
    assert watchful["unsaid"] == silent["unsaid"] == ["muse:6"]
    assert datetime.fromisoformat(watchful["sent"][0]["at"]) == at(10, 9, 40) and watchful["failures"] == []
    assert [m["own"] for m in silent["messages"]] == [False, False]
    # Nothing is played twice, and nothing of a Host is left behind.
    assert compare.run(known.fresh(), "today", known.inbox, build(), None, "muse", times=2, tokens=1) == 0 and list(known.inbox.runs.iterdir()) == []

    told_in = compare.Comparison(known.fresh(), "today")
    ferry = told_in.by_id[known.id("Berlenga ferry cancelled")]
    first, second = told_in.kami["muse"]
    assert first[ferry.id].unsure == ("50",) and ferry.id not in second
    text = comparison(told_in.data())
    assert "The owner has not marked any event yet" in text and "Kami, 2 runs" in text and "not in the source: 50" in text


@mac
def test_an_answer_waits_until_kami_raises_the_matter(known):
    lines = known.folder.read("script-muse.json")
    lines[0]["at"], lines[0]["statement"] = at(10, 9, 10).isoformat(), ""  # The other one was faster than this Kami.
    muse = [m | {"time": "2021-03-10T09:05:00Z"} if n == 0 else m | {"time": "2021-03-10T09:10:00Z"} if n == 1 else m for n, m in enumerate(MUSE)]
    private.import_chats(known.private, "UTC", given_chats(known.client.parent, muse=muse))
    compare.put(known.folder.path / "script-muse.json", lines)
    broken, folder = play(known, lambda: Kami(slow=True))
    seen, = folder.runs("today", "days")
    told, = (m for m in seen["messages"] if m["own"])
    assert datetime.fromisoformat(told["at"]) == at(10, 9, 20)
    # Kami wrote at 9:20, after the owner's answer of 9:10 was due, and the owner takes five minutes, as they did.
    assert broken == 0 and (seen["sent"][0]["how"], datetime.fromisoformat(seen["sent"][0]["at"])) == ("as a later answer", at(10, 9, 25))


@mac
def test_a_failed_turn_does_not_end_the_days_and_a_broken_run_is_no_result(known):
    class Fails(Kami):
        def _answer(self, asked):
            if asked.kind == "chat" and "hotel" in asked.said:
                return []
            return super()._answer(asked)

    broken, folder = play(known, Fails)
    seen, = folder.runs("today", "days")
    assert broken == 0 and len(seen["failures"]) == 1 and [s["id"] for s in seen["sent"]] == ["muse:2", "muse:3"]

    folder = known.fresh()
    assert compare.run(folder, "short", known.inbox, build(), Kami, "muse", times=1, tokens=10, say=lambda _: None) == 1
    assert folder.runs("short", "days") == [] and folder.runs("short", "broken")[0]["broken"] == "it used more tokens than it may"


@mac
def test_days_that_the_quota_cut_off_are_no_result(known):
    class UsedUp(Kami):
        spent = "the plan is used up"

    folder = known.fresh()
    with pytest.raises(Spent, match="not finished: the plan is used up"):
        compare.run(folder, "cut", known.inbox, build(), UsedUp, "muse", times=2, tokens=10**9, say=lambda _: None)
    assert folder.runs("cut", "days") == [] and [seen["broken"] for seen in folder.runs("cut", "broken")] == ["the plan is used up"]


@mac
def test_the_next_answer_in_the_real_conversation(known):
    got = []

    def answer(asked):
        if asked.kind == "chat":
            got.append(json.dumps(asked.body["input"], ensure_ascii=False))
            return asked.results[0] if asked.results else Call("connected_search", {"query": "results"})
        return plain_answer(asked)

    broken, folder = play(known, lambda: ScriptedModel(answer), moments=True)
    found = {seen["message"]: seen for seen in folder.runs("today", "moments")}
    assert broken == 0 and sorted(found) == ["muse:2", "muse:3", "muse:6"]
    early, later = (got[i] for i in (1, 3))
    # Each has the conversation until then and the inbox of then, and nothing of the other moments.
    assert "refund of 48.50" in early and "```replies" in early and "hotel" not in early
    assert "refund of 48.50" in later and MUSE[1]["text"] in later and MUSE[2]["text"] in later and "Atlantic" not in later
    assert "Blood test" not in found["muse:2"]["answer"] and "Blood test" in found["muse:3"]["answer"] and found["muse:3"]["looked"]["searches"] == 1
    text = comparison(compare.Comparison(known.fresh(), "today").data())
    assert "## The same question to both" in text and "Hotel Atlantic" in text


@mac
def test_a_question_on_a_card_is_an_answer(known):
    ask = Call("ask_user_question", {"questions": [{"id": "day", "header": "Day", "question": "Which day?", "options": [{"label": "Friday"}, {"label": "Sunday"}]}]})
    broken, folder = play(known, lambda: ScriptedModel(lambda asked: ask if asked.kind == "chat" else plain_answer(asked)), moments=True)
    found = folder.runs("today", "moments")
    assert broken == 0 and [seen["answer"] for seen in found] == ["Which day? [Buttons: Friday | Sunday]"] * 3
    assert "Which day?" in comparison(compare.Comparison(known.fresh(), "today").data())


def test_only_a_tagged_kami_is_played(tmp_path, monkeypatch, capsys):
    with pytest.raises(Refused, match="no tag that-nobody-has-set yet"):
        compare.tagged("that-nobody-has-set")
    monkeypatch.setattr(compare, "tagged", lambda tag: pytest.fail("something was started"))
    monkeypatch.setattr(private, "prepare", lambda *_: pytest.fail("something was started"))
    compare.put(tmp_path / "compare" / "script-muse.json", [])
    asked = ["run", "today", "--folder", str(tmp_path), "--place", "muse", "--cli"]
    assert compare.main([*asked, "claude"]) == 0 and "Nothing was started" in capsys.readouterr().out
    assert compare.main([*asked, "auto", "--go"]) == 2 and "one model" in capsys.readouterr().err


def test_a_name_stands_for_one_kami(tmp_path):
    compare.plan(tmp_path, {"kami": "a", "model": "m"})
    compare.plan(tmp_path, {"kami": "a", "model": "m"})
    with pytest.raises(Refused, match="begun with another kami"):
        compare.plan(tmp_path, {"kami": "b", "model": "m"})


# ---- marks and scores

def seen_by(*messages, place="muse", unknown={}):
    return {"place": place, "messages": [{"id": f"kami:{n}", "at": when.isoformat(), "who": "assistant", "text": text, "own": own, "looked": {"searches": 1, "opened": 1}} for n, (when, text, own) in enumerate(messages)],
            "unknown": {id: when.isoformat() for id, when in unknown.items()}, "unsaid": [], "failures": [], "wanted": [], "left out": {"binned": 0, "changed later": 1}}


@mac
def test_the_score(known):
    ferry, blood, sale, choir = map(known.id, ("Berlenga ferry cancelled", "Blood test results", "Spring sale", "Choir rehearsal"))
    dentist = known.id("Dentist appointment", "change")
    runs = known.folder.path / "runs" / "today" / "days"
    compare.put(runs / "muse~1.json", seen_by((at(10, 9, 20), "The ferry to Berlenga is cancelled.", True), (at(11, 9), "The Garden Shop has a spring sale.", True), (at(11, 12, 30), "Choir rehearsal: they need an answer.", False),
                                             unknown={known.id("Ferry tickets to Berlenga"): at(10, 0)}))
    compare.put(runs / "muse~2.json", seen_by((at(10, 13), "The ferry to Berlenga is cancelled.", True)))
    wanted = {ferry: "now", choir: "today", dentist: "later", blood: "today", sale: ""}
    compare.put(known.folder.path / "marks.json", {id: {"wanted": bool(soon), "soon": soon} for id, soon in wanted.items()})
    found = compare.Comparison(known.fresh(), "today")
    dot, muse, one, two = found.data()["three"]
    # In time; needless; only when asked; and the dentist missed. The blood test was no news in the
    # place of Muse only after the owner had spoken of it, which was later than it came.
    assert one["count"] == {"right": 1, "needless": 1, "told when asked": 1, "missed": 2, "not marked": 2} and one["score"] == 1 + 5 * 2
    assert two["count"] == {"late": 1, "rightly silent": 1, "missed": 3, "not marked": 2} and two["score"] == 5 * 4
    assert muse["count"]["right"] == 1 and muse["count"]["needless"] == 1 and muse["minutes"] == 45
    assert dot["count"]["missed"] == 4 and (one["looked"], one["raised"]) == (2, 2)
    assert one["apart"] == {} and one["who"] == "kami"
    text = comparison(found.data())
    assert re.search(r"\| Kami, 2 runs \| 15\.5 \(11 to 20\) \|", text) and "wanted within the hour" in text.lower() and "Private mail" not in text


@mac
def test_what_would_be_unfair_is_set_apart(known):
    ferry, blood, sale = map(known.id, ("Berlenga ferry cancelled", "Blood test results", "Spring sale"))
    compare.put(known.folder.path / "runs" / "today" / "days" / "muse~1.json", seen_by(unknown={blood: at(10, 20)}))
    compare.put(known.folder.path / "corrections.json", {"links": {}, "sources": {"muse:5": ["the web"], "muse:1": ["Spotify"]}})
    found = compare.Comparison(known.fresh(), "today")
    first, last = compare.window("muse", "UTC")
    kami, = found.kami["muse"]
    events = found.by_id

    def why(id, who, told, place="muse"):
        return found.apart(events[id], who, place, told, last)

    assert (why(blood, "kami", kami), why(sale, "muse", found.real["muse"]), why(ferry, "muse", found.real["muse"]), why(ferry, "kami", kami)) == ("state unknown", "the web", "another source", "")
    assert why(known.id("Swimming", "meeting"), "kami", kami) == "settled before"  # The owner's own entry.
    # Before Muse came, the dot had told of the tickets.
    assert why(known.id("Ferry tickets to Berlenga"), "kami", kami) == "settled before" and why(known.id("Ferry tickets to Berlenga"), "dot", found.real["dot"], "dot") == ""
    muse = known.folder.chats["muse"]
    assert (found.reaction("muse", muse[0]), found.reaction("dot", known.folder.chats["dot"][3])) == ("answered", "nothing")


@mac
def test_the_owner_marks_events_without_names(known):
    folder = known.fresh()
    ids = compare.page(folder)
    assert sorted(ids) == sorted(e.id for e in folder.events) and compare.page(known.fresh()) == ids  # Fewer than 50 are silent here.
    server = compare.marking(folder, ids)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        shown = urllib.request.urlopen(server.address).read().decode()
        assert shown.count("<article") == len(ids) and "Berlenga ferry cancelled" in shown and not re.search(r"\b(muse|dot|kami)\b", re.sub(r"(?s)<style>.*?</style>|<script>.*?</script>", "", shown), re.I)

        def mark(id, value, address=server.address):
            request = urllib.request.Request(address, json.dumps({"id": id, "mark": value}).encode(), {"Content-Type": "application/json"})
            return urllib.request.urlopen(request).status
        assert mark(ids[0], "today") == mark(ids[1], "no") == 204
        assert folder.read("marks.json") == {ids[0]: {"wanted": True, "soon": "today"}, ids[1]: {"wanted": False, "soon": ""}}
        assert urllib.request.urlopen(server.address).read().decode().count('aria-pressed="true"') == 2
        for wrong in (("nobody", "no", server.address), (ids[0], "maybe", server.address), (ids[0], "no", server.address.rsplit("/", 1)[0] + "/")):
            with pytest.raises(urllib.error.HTTPError, match="404"):
                mark(*wrong)
    finally:
        server.shutdown()
        server.server_close()


@mac
def test_a_judge_decides_before_the_words(known, monkeypatch):
    ferry = known.id("Berlenga ferry cancelled")

    def ask(prompt):
        answers = []
        for item in json.loads(prompt)["items"]:
            for id, question in item["questions"].items():
                text = item["evidence"]["answer"]
                yes = "ferry cancelled" in question and "cancelled" in text or kamis.yes(question) in text
                answers.append({"id": id, "answer": "yes" if yes else "no", "quote": text if yes else ""})
        return {"answers": answers}, 1

    found = compare.judged(known.folder, "today", judge.Bench("made-up", ask, known.folder.path / "runs" / "today", 100, clear=kamis.CLEAR))
    assert found["muse:1"] == [ferry] and found["muse:5"] == [] and known.fresh().links("today").of(known.folder.chats["muse"][4]) == []


@mac
def test_the_measured_numbers_hold_no_words(known):
    measured = compare.Comparison(known.folder, "today").measured()
    assert measured["mails a day"] == 1.5 and measured["share of each kind"] == {"personal": 0.833, "promotions": 0.167} and measured["minutes until the owner answers"] == 7.5
    assert not re.search("ferry|port|berlenga|choir|example", json.dumps(measured), re.I)


@pytest.fixture
def listed(tmp_path, monkeypatch):
    """The same account, with the versions of its entries written down, so that no Host is built."""
    versions = [(int(datetime.fromisoformat(e["updated"]).timestamp() * 1000), e) for e in calendar() if e["status"] != "cancelled"]
    monkeypatch.setattr(compare.checks, "_calendar", lambda binary, archive: versions)
    known = Known(tmp_path / "account", binary="none")
    yield known
    known.close()


def marked(known, *wanted, without=()):
    mails = [e for e in known.folder.events if e.kind == "mail"]
    compare.put(known.folder.path / "marks.json", {e.id: {"wanted": e.title in wanted, "soon": "today" if e.title in wanted else ""} for e in mails if e.title not in without})
    return compare.Comparison(known.fresh(), "today").measured()


# What no mailbox shows. These are made up for the tests.
CHOSEN = {"sorts": {"personal": {area: 1 / 6 for area in life.AREAS}, "promotions": {"routine": 1}}, "spam": 0.2, "mind": 0.25}


def test_what_was_measured_makes_a_life(listed, capsys):
    marked(listed, "Berlenga ferry cancelled", "Choir rehearsal")
    assert compare.main(["report", "today", "--folder", str(listed.private)]) == 0
    found = json.loads((listed.folder.path / "measured.json").read_text())
    assert found["what became of an entry"] == {"kept": 2, "changed": 1, "cancelled": 1}  # The budget meeting too, for which a mail stands.
    assert found["days with so many mails"] == {"1": 2, "2": 2} and found["mails in a thread"] == {"1": 6}
    assert found["share of all mails that matter"] == 0.333 and found["share of days without a mail that matters"] == 0.5
    assert found["hours until a mail that matters is answered"] == {"6.0": 1, "never": 1}

    measured = life.Measured.of(found, source="a made-up account", **CHOSEN)
    assert measured.kinds == pytest.approx({**{area: 0.8 * 0.833 / 6 for area in life.AREAS}, "routine": 0.8 * 0.167, "spam": 0.2}, abs=0.001)
    # The account was saved without spam, which therefore comes on top: 6 mails in 4 days become 7.5.
    assert sum(n * share for n, share in measured.mails.items()) == pytest.approx(7.5 / 4) and measured.threads == {1: 1}
    assert measured.hours == pytest.approx({8: 1 / 6, 9: 1 / 6, 10: 2 / 6, 12: 1 / 6, 14: 1 / 6}, abs=0.001)
    assert measured.matters == pytest.approx(0.333 * 0.8) and measured.dull == 0.5 and measured.answers == {6.0: 0.5, None: 0.5}
    assert measured.changes == {"kept": 0.5, "moved": 0.25 * 0.75, "mind": 0.25 * 0.25, "cancelled": 0.25}
    assert min(measured.places) >= 1 and "a made-up account" in measured.source and "spam 0.2" in measured.source and "dull" not in measured.source
    built = life.build(measured, seed=1, begins=date(2031, 3, 3), weeks=6)
    assert life.problems(built) == [] and built.source == measured.source
    assert life.proportions(built).matters == pytest.approx(measured.matters, abs=0.02)


def test_marks_on_some_mails_stand_for_all_and_what_they_leave_open_is_chosen(listed):
    # Of the mails that nobody raised only one is marked, so it stands for the others.
    found = compare.Comparison(listed.fresh(), "today")
    quiet = sorted(e.title for e in found.events if e.kind == "mail" and e.id not in found.raised())
    assert len(quiet) >= 2
    some = marked(listed, quiet[0], without=quiet[1:])
    assert some["share of all mails that matter"] == round(len(quiet) / 6, 3) and sum(some["hours until a mail that matters is answered"].values()) == len(quiet)
    assert some["share of days without a mail that matters"] is None
    with pytest.raises(ValueError, match="not measured, so choose: dull$"):
        life.Measured.of(some, source="a made-up account", **CHOSEN)
    assert "dull" in life.Measured.of(some, source="a made-up account", dull=0.3, **CHOSEN).source


ACCEPTED, STOOD = ("accepted0", at(8, 9), at(10, 9), at(11, 9), {}), ("stood0000", at(10, 9), at(10, 9), at(11, 10), {})


@pytest.mark.parametrize("versions, became, changes", [
    # Google keeps the newest version alone. That it is newer than the entry can also mean that somebody accepted it.
    ([ACCEPTED], None, None),
    ([ACCEPTED, STOOD], {"kept": 1, "changed": 0, "cancelled": 0}, 0),
    # Both versions are known: the words changed, then the time, then the place.
    ([STOOD, ("stood0000", at(10, 9), at(10, 12), at(11, 10), {"description": "Bring the plans."})], {"kept": 1, "changed": 0, "cancelled": 0}, 0),
    ([STOOD, ("stood0000", at(10, 9), at(10, 12), at(11, 15), {})], {"kept": 0, "changed": 1, "cancelled": 0}, 1),
    ([STOOD, ("stood0000", at(10, 9), at(10, 12), at(11, 10), {"location": "Harbour 4"})], {"kept": 0, "changed": 1, "cancelled": 0}, 1),
    # What came before the first known version stays open, but what came after it is known.
    ([ACCEPTED, ("accepted0", at(8, 9), at(10, 12), at(11, 15), {})], {"kept": 0, "changed": 1, "cancelled": 0}, 1),
    ([ACCEPTED, ("accepted0", at(8, 9), at(10, 12), at(11, 9), {"status": "cancelled"})], {"kept": 0, "changed": 0, "cancelled": 1}, 1),
])
@pytest.mark.parametrize("mailed", [False, True])  # A mail can stand for the version.
def test_only_a_known_move_is_measured_as_a_change(tmp_path, monkeypatch, versions, became, changes, mailed):
    entries = [event(id, made, updated, start, "Roof inspection", organizer={"email": "eve@example.com"}) | more for id, made, updated, start, more in versions]
    monkeypatch.setattr(compare.checks, "_calendar", lambda binary, archive: [(int(updated.timestamp() * 1000), entry) for (_, _, updated, _, _), entry in zip(versions, entries) if entry["status"] != "cancelled"])
    more = [message(updated, 20 + n, "Eve <eve@example.com>", "News", "See the calendar.", invitation=invitation("Roof inspection", f"{id}@google.com")) for n, (id, _, updated, _, _) in enumerate(versions)] if mailed else []
    known = Known(tmp_path / "account", [*mails(), *more], entries, binary="none")
    try:
        found = marked(known, "Berlenga ferry cancelled", "Choir rehearsal")
        assert (found["what became of an entry"], found["changes of an entry"]) == (became, changes)
        if became:
            shares = life.Measured.of(found, source="a made-up account", **CHOSEN).changes
            assert sum(shares.get(name, 0) for name in ("moved", "mind")) == became["changed"]
        else:
            with pytest.raises(ValueError, match="not measured, so choose: changes$"):
                life.Measured.of(found, source="a made-up account", **CHOSEN)
    finally:
        known.close()


def test_without_marks_nothing_is_said_about_what_matters(listed):
    found = compare.Comparison(listed.fresh(), "today").measured()
    with pytest.raises(ValueError, match="not measured, so choose: matters, dull, answers$"):
        life.Measured.of(found, source="a made-up account", **CHOSEN)
    with pytest.raises(ValueError, match="promotions"):
        life.Measured.of(found, source="a made-up account", **CHOSEN | {"sorts": {"personal": {"company": 1}}})


@pytest.mark.parametrize("text, source, unsure", [
    ("It leaves at 2:30 pm", "Departure 14:30", []), ("It leaves at 14:30", "Departure 2:30 PM", []), ("You get 48.5 EUR", "48,50 EUR", ["48.5"]), ("You get 48.50 EUR", "48.50 EUR", []),
    ("It leaves at 15:30 on the 12th", "Departure 14:30", ["15:30"]), ("It costs 1,200", "1200 EUR", []),
])
def test_numbers_are_compared_with_the_source(text, source, unsure):
    e = compare.Event("mail:1", "mail", at(12, 8), "Ferry", "Port", source)
    assert compare.not_in_source(text, [e], "UTC") == unsure
