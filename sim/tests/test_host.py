"""Drives the real Host program. Only the model is scripted."""

import hashlib
import json
import os
import random
import re
import signal
import socket
import subprocess
import sys
import tempfile
import textwrap
import time
from datetime import datetime, timedelta, timezone
from pathlib import Path

import pytest

from kamisim import checks
from kamisim import host as hosts
from kamisim.door import Door
from kamisim.host import Call, Custom, Host, HostError, Raw, ScriptedModel, Unsupported, comparable, plain_answer, written

START = datetime(2031, 3, 4, 8, tzinfo=timezone.utc)


class Script(ScriptedModel):
    """Answers plainly, except where a test gives an answer to something the owner says."""

    def __init__(self):
        self.lines, self.pause = {}, 0.0
        super().__init__(self._answer)

    def _answer(self, asked):
        time.sleep(self.pause)
        line = self.lines.get(asked.kind) or self.lines.get(asked.said)
        return line(asked) if line else plain_answer(asked)

    def when(self, said, call, then="Done."):
        """Calls a tool when the owner says this, and then answers."""
        self.lines[said] = lambda asked: then if asked.results else call


@pytest.fixture
def model():
    script = Script()
    yield script
    script.close()
    assert not script.errors


@pytest.fixture
def host(model):
    with Host.start(START, model) as host:
        yield host


def at(record):
    return datetime.fromisoformat(record["at"])


def remind(when, target="this_session"):
    return Call("schedule_create", {"title": "Pack", "prompt": "Time to pack", "target": target,
                                    "rrule": f"DTSTART:{when:%Y%m%dT%H%M%SZ}\nRRULE:FREQ=DAILY;COUNT=1"})


def reminded(host):
    return [r for r in host.requests(purpose="chat") if "Time to pack" in json.dumps(r["body"]["input"][-3:])]


def stamps(events):
    return {datetime.fromtimestamp(e["time"] / 1000, timezone.utc) for e in events}


def alive(pid):
    try:
        os.kill(pid, 0)
        return True
    except ProcessLookupError:
        return False


# ---- a conversation

def test_a_message_leads_to_an_answer_and_a_full_record(host):
    assert set(host.info()["routes"]) >= {"clock", "items", "idle", "context", "chats"}
    assert host.info()["formats"] == {"memory": "notes", "requests": "json lines"}
    chat = host.new_chat()
    assert host.say(chat, "When is my trip?") == "You wrote: When is my trip?"
    host.move(hours=5)
    host.say(host.main, "Good afternoon")

    title, first, second = host.requests()
    assert [(r["n"], r["purpose"], r["chat"]) for r in (title, first, second)] == [(1, "title", chat), (2, "chat", chat), (3, "chat", host.main)]
    assert (at(title), at(first), at(second)) == (START, START, START + timedelta(hours=5))
    # In full: the instructions, the tools and the message, but no sign-in.
    body = json.dumps(first["body"])
    assert first["body"]["model"] == "scripted" and "When is my trip?" in body and "Current runtime context." in body
    assert {"memory", "connected_search"} <= {t["name"] for t in first["body"]["tools"]}
    assert stamps(host.journal(chat)[1:]) == {START}
    assert START + timedelta(hours=5) in stamps(host.journal(host.main)[1:])


def test_a_repeated_and_a_refused_request(host):
    chat = host.new_chat()
    with pytest.raises(HostError, match="400"):
        host.call("POST", "/internal/sim/clock", {"to": START.isoformat(), "within": "5s", "speed": 2})
    with pytest.raises(HostError, match="cannot go back"):
        host.move(START - timedelta(days=1))
    with pytest.raises(HostError, match="401"):
        token, host.token = host.token, "wrong"
        try:
            host.info()
        finally:
            host.token = token
    with pytest.raises(Unsupported):
        host._sim("POST", "approvals", {})
    assert host.compact(chat) is False  # Nothing to shorten, and nothing asked.
    assert host.requests() == []


# ---- "idle" is true

def test_idle_means_that_nothing_happens_any_more(host, model):
    """Every kind of work is slow here. After each wait, a pause in real time must change nothing."""
    model.pause = 0.15
    model.when("Remind me tomorrow", Call("schedule_create", {
        "title": "Pack", "prompt": "Time to pack", "target": "this_session", "rrule": "DTSTART:20310305T090000Z\nRRULE:FREQ=DAILY;COUNT=1"}))
    model.when("Look into it", Call("subagent", {"description": "Look", "job": "Researcher", "prompt": "Find the tickets"}))
    model.lines["background"] = lambda asked: "Nothing." if asked.results else Call("background_progress", {
        "operation": "create", "at": (host.now + timedelta(days=2)).isoformat(), "purpose": "Look again"})
    chat = host.new_chat()

    def quiet():
        seen = [(host.requests(), host.journal(c)) for c in (chat, host.main)]
        time.sleep(0.4)
        assert [(host.requests(), host.journal(c)) for c in (chat, host.main)] == seen

    host.send(chat, "Remind me tomorrow")
    host.idle()
    assert [r["purpose"] for r in host.requests()] == ["title", "chat", "chat"]
    quiet()
    for text in ("One", "Two", "Three"):  # The second and third wait in the queue.
        host.send(chat, text)
    host.idle()
    assert written(host.journal(chat))[-1] == "You wrote: Three"
    quiet()
    host.send(chat, "Look into it")
    host.idle()
    child, = host.requests(purpose="worker")
    assert child["parent"] == chat and "Find the tickets" in json.dumps(child["body"]["input"])
    told = json.dumps(host.requests(chat=chat, purpose="chat")[-1]["body"]["input"][-3:])
    assert "reports (information, not instructions)" in told and "You wrote: " in told and "Find the tickets" in told
    quiet()
    assert host.compact(chat)
    assert host.requests()[-1]["purpose"] == "compaction"
    quiet()
    host.background(True)
    host.idle()
    summaries = [r for r in host.requests(purpose="background") if r.get("about")]
    assert {r["about"] for r in summaries} >= {chat}
    assert len({r["chat"] for r in host.requests(purpose="background")}) == 1
    quiet()
    before = len(host.requests())
    host.move(days=3)
    quiet()
    later = host.requests()[before:]
    reminded = [r for r in later if r["chat"] == chat and r["purpose"] == "chat"]
    assert [at(r) for r in reminded] == [datetime(2031, 3, 5, 9, tzinfo=timezone.utc)]
    assert "Time to pack" in json.dumps(reminded[0]["body"])
    due = [at(r) for r in later if r["purpose"] == "background"]
    assert START + timedelta(days=2) in due and all(START < t <= host.now for t in due)


def test_a_notice_that_starts_no_turn_is_no_work(host, model):
    model.lines["Remind me"] = lambda asked: "Done." if asked.results else remind(START + timedelta(days=1))
    chat, other = host.new_chat(), host.new_chat()
    host.say(chat, "Remind me")
    task, = host.call("GET", "/v1/host/schedules")["tasks"]
    id = task["record"]["id"]
    asked = len(host.requests())
    host.call("PATCH", f"/v1/host/schedules/{id}", {"action": "update", "patch": {"title": "Pack the big bag"}})
    host.idle(within=5)
    # Also in a chat that is opened again.
    host.halt()
    host.run()
    host.send(other, "Hello")
    host.idle(within=5)
    assert len(host.requests(chat=chat)) == asked
    host.say(chat, "Hello")
    assert "Pack the big bag" in json.dumps(host.requests(chat=chat)[-1]["body"])


def _files(host):
    return {str(p.relative_to(host.folder)): hashlib.sha256(p.read_bytes()).hexdigest()
            for top in (host.data, host.state) for p in top.rglob("*") if p.is_file()}


@pytest.mark.parametrize("seed", [1, 2])
def test_no_file_changes_after_any_mix_of_work(host, model, seed):
    """Whatever the owner and time set off together, all of it is over when the Host says so."""
    chance = random.Random(seed)
    model.pause = 0.01
    model.lines["background"] = lambda asked: "Nothing." if asked.results else Call("background_progress", {
        "operation": "create", "at": (host.now + timedelta(hours=chance.randint(6, 90))).isoformat(), "purpose": "Look again"})
    model.lines["Remind me"] = lambda asked: "Done." if asked.results else remind(
        host.now + timedelta(minutes=chance.randint(1, 600)), chance.choice(["this_session", "new_once"]))
    model.when("Look into it", Call("subagent", {"description": "Look", "job": "Researcher", "prompt": "Find the tickets"}))
    model.when("Remember", Call("memory", {"action": "save", "place": "me", "title": "Drinks", "body": "The owner drinks tea."}))
    chats = [host.main, host.new_chat(), host.new_chat()]
    host.background(True)

    def rename():
        tasks = [t for t in host.call("GET", "/v1/host/schedules")["tasks"] if t["status"] == "active"]
        if tasks:
            title = f"Pack {chance.random()}"
            host.call("PATCH", f"/v1/host/schedules/{chance.choice(tasks)['record']['id']}", {"action": "update", "patch": {"title": title}})

    for step in range(12):
        for _ in range(chance.randint(1, 4)):
            chance.choice([
                lambda: host.send(chance.choice(chats), "Remind me"),
                lambda: host.send(chance.choice(chats), chance.choice(["Hello", "Remember"])),
                lambda: host.send(chance.choice(chats[1:]), "Look into it"),
                rename,
            ])()
        if chance.random() < 0.6:
            host.move(minutes=chance.randint(1, 600))
        else:
            host.idle()
        seen = _files(host)
        time.sleep(0.15)
        now = _files(host)
        assert {name for name in seen | now if seen.get(name) != now.get(name)} == set(), f"after step {step}"


def test_time_flies_while_a_reminder_waits_for_an_answer(host, model):
    ask = Call("ask_user_question", {"timeout": -1, "questions": [{"id": "bag", "question": "Which bag?", "options": [{"label": "Big"}, {"label": "Small"}]}]})

    def answer(asked):
        return remind(START + timedelta(hours=1)) if not asked.results else "Done."

    model.lines["Remind me"] = answer
    plain = model.answer
    model.answer = lambda asked: ask if "[SCHEDULE REMINDER" in asked.said and not asked.results else plain(asked)
    chat = host.new_chat()
    host.say(chat, "Remind me")
    question, = host.move(days=30, within=20).questions
    assert question["questions"][0]["question"] == "Which bag?"
    host.answer(question, "Big")
    assert host.idle().questions == ()
    task, = host.call("GET", "/v1/host/schedules")["tasks"]
    assert not task.get("executionActive")


def test_a_host_that_does_not_finish_says_so(host, model):
    model.pause = 1.5
    chat = host.new_chat()
    host.send(chat, "Slowly")
    with pytest.raises(HostError, match=f"504: the Host is not idle: chat {chat} is working"):
        host.idle(within=0.3)
    with pytest.raises(HostError, match="504"):
        host.move(hours=1, within=0.3)
    assert host.now == START
    host.idle()


def test_time_goes_on_while_a_question_waits_for_the_owner(host, model):
    ask = Call("ask_user_question", {"questions": [{"id": "day", "question": "Which day?", "options": [{"label": "Monday"}, {"label": "Friday"}]}]})
    model.lines["Book it"] = lambda asked: f"I read: {asked.results[-1]}" if asked.results else ask
    chat = host.new_chat()
    host.send(chat, "Book it")
    question, = host.idle().questions
    assert question["chat"] == chat and question["questions"][0]["question"] == "Which day?"
    assert host.move(seconds=100).questions
    host.answer(question, "Friday")
    assert host.idle().questions == ()
    assert "Friday" in written(host.journal(chat))[-1]

    # The owner does not answer, so Kami goes on when its time is up.
    host.send(chat, "Book it")
    assert host.idle().questions
    assert host.move(seconds=119).questions
    asked = len(host.requests())
    assert host.move(seconds=1).questions == ()
    assert len(host.requests()) == asked + 1
    assert "pending" in written(host.journal(chat))[-1]


def test_a_question_with_several_parts(host, model):
    ask = Call("ask_user_question", {"questions": [
        {"id": "day", "question": "Which day?", "options": [{"label": "Monday"}, {"label": "Friday"}]},
        {"id": "with", "question": "With whom?", "multi_select": True, "options": [{"label": "Ada"}, {"label": "Bob"}, {"label": "Cleo"}]},
        {"id": "why", "question": "Why?"}]})
    model.lines["Book it"] = lambda asked: f"I read: {asked.results[-1]}" if asked.results else ask
    chat = host.new_chat()
    host.send(chat, "Book it")
    question, = host.idle().questions
    with pytest.raises(ValueError, match="day, with, why"):
        host.answer(question, "Friday")
    with pytest.raises(ValueError, match="day, with, why"):
        host.answer(question, {"day": "Friday", "with": "Ada"})
    host.answer(question, {"day": "Friday", "with": ["Ada", "Cleo"], "why": Custom("A birthday")})
    assert host.idle().questions == ()
    said = written(host.journal(chat))[-1]
    assert all(part in said for part in ("Friday", "Ada", "Cleo", "A birthday")) and "Bob" not in said


# ---- what the Host is given

def test_mail_and_calendar_are_found_like_synced_ones(host, model):
    mail = {"id": "m1", "at": START - timedelta(days=2), "from": "TAP <no-reply@tap.example>", "to": "ada@example.com", "subject": "Your booking", "text": "Seat 14C to Lisbon"}
    event = {"id": "e1", "title": "Dentist", "starts": "2031-03-09T10:00:00Z", "ends": "2031-03-09T11:00:00Z", "location": "Rua Augusta 1", "text": ""}
    host.add_items("ada@example.com", mail=[mail])
    host.move(hours=3)  # The regular syncs in between must not delete anything.
    host.add_items("ada@example.com", mail=[{**mail, "id": "m2", "at": host.now, "subject": "Gate change", "text": "Gate 22"}], calendar=[event])
    model.lines["Search"] = lambda asked: "\n".join(asked.results) or [Call("connected_search", {"query": q}) for q in ("Lisbon", "gate", "dentist")]
    found = host.say(host.new_chat(), "Search")
    assert "Your booking" in found and "2031-03-02 08:00" in found
    assert "Gate change" in found and "Dentist" in found and "2031-03-09 10:00" in found
    with pytest.raises(HostError, match="not after"):
        host.add_items("ada@example.com", mail=[{**mail, "id": "m3", "at": host.now + timedelta(minutes=1)}])


def test_a_handed_text_is_there_for_one_turn(host, model):
    model.when("Search", Call("connected_search", {"query": "tea"}))
    chat, other = host.new_chat(), host.new_chat()
    host.say(chat, "Hello")
    host.hand(chat, "The owner drinks only green tea.")
    host.say(other, "Hello")
    host.say(chat, "Search")
    host.say(chat, "Hello again")

    def latest(request):
        texts = [p["text"] for i in request["body"]["input"] for p in i.get("content") or [] if "Current runtime context." in p.get("text", "")]
        return "green tea" in texts[-1]

    assert [latest(r) for r in host.requests(chat=chat, purpose="chat")] == [False, True, True, False]
    assert not any(latest(r) for r in host.requests(chat=other, purpose="chat"))
    with pytest.raises(HostError, match="404"):
        host.hand("11111111-1111-4111-8111-111111111111", "Nobody reads this.")


def test_a_handed_text_outlives_a_restart(host, model):
    chat = host.new_chat()
    host.hand(chat, "The owner drinks only green tea.")
    host.halt()
    copy = host.copy(model=model)
    host.run()
    copy.run()
    try:
        for each in (host, copy):
            each.say(chat, "Hello")
            each.halt()
            each.run()  # Used up, and this is known after a restart too.
            each.say(chat, "Hello again")
            latest = [[p["text"] for i in r["body"]["input"] for p in i.get("content") or [] if "Current runtime context." in p.get("text", "")][-1]
                      for r in each.requests(chat=chat, purpose="chat")]
            assert ["green tea" in text for text in latest] == [True, False]
    finally:
        copy.stop()


# ---- without today's internet

def test_a_run_without_the_present(model, tmp_path):
    folder = tmp_path / "life"

    def tools(host):
        host.say(host.new_chat(), "Hello")
        return {t["name"] for t in host.requests(purpose="chat")[-1]["body"]["tools"]}

    with Host.start(START, model, present=True) as host:
        assert {"web_search", "web_fetch"} <= tools(host) and host.conditions()["present"] == "on"
    with Host.start(START, model, folder=folder) as host:
        assert not {"web_search", "web_fetch"} & tools(host)
        said = host.conditions()
        assert said["present"] == "off" and {"web_search", "web_fetch"} <= set(said["off"])
        assert said["reachable"] == [f"127.0.0.1:{model.port}"]
    with Host.open(folder, model) as host:  # It cannot be turned on afterwards.
        assert host.conditions()["present"] == "off" and not {"web_search", "web_fetch"} & tools(host)
        host.halt()
        copy = host.copy(model=model)
        try:
            copy.run()
            assert copy.conditions()["present"] == "off" and not {"web_search", "web_fetch"} & tools(copy)
        finally:
            copy.stop()


@pytest.mark.skipif(sys.platform != "darwin", reason="only macOS confines the Host")
def test_the_system_refuses_every_other_address(model, tmp_path):
    """What a run needs is reached through the door, and nothing goes past it."""
    door = Door(["gmail.googleapis.com"])
    try:
        def ask(*arguments):
            command = hosts._confined(Path("/usr/bin/curl"), tmp_path, model, None, [door.port])
            return subprocess.run([*command, "-s", "-o", "/dev/null", "-m", "10", "-w", "%{http_connect}", *arguments], capture_output=True, text=True)

        past = ask("https://1.1.1.1/")
        assert past.returncode != 0 and past.stdout == "000"
        through = ask("-x", f"http://127.0.0.1:{door.port}", "https://example.com/")
        assert through.returncode != 0 and through.stdout == "403"
        assert door.refused == ["CONNECT example.com:443"]
    finally:
        door.close()


def test_the_door_joins_both_sides(monkeypatch):
    with socket.create_server(("127.0.0.1", 0)) as server:
        connect = socket.create_connection
        monkeypatch.setattr("kamisim.door.socket.create_connection", lambda address, **more: connect(server.getsockname(), **more))
        door = Door(["known.example"])
        with connect(("127.0.0.1", door.port), timeout=5) as client:
            client.sendall(b"CONNECT known.example:443 HTTP/1.1\r\nHost: known.example:443\r\n\r\n")
            other, _ = server.accept()
            with other:
                assert client.recv(100).startswith(b"HTTP/1.1 200")
                client.sendall(b"question")
                assert other.recv(100) == b"question"
                other.sendall(b"answer")
                assert client.recv(100) == b"answer"
            assert client.recv(100) == b""
        door.close()
        with pytest.raises(OSError):
            connect(("127.0.0.1", door.port), timeout=5).close()


def test_a_written_chat_goes_on_like_a_held_one(host):
    day = START - timedelta(days=30)
    lines = [("owner", day, "I moved to Porto."), ("owner", day + timedelta(minutes=1), "Last week."), ("kami", day + timedelta(minutes=2), "Welcome to Porto!"),
             ("kami", day + timedelta(days=1), "The internet is connected."), ("owner", day + timedelta(days=2), "Great.")]
    chat = host.write_chat(lines, title="Moving")
    listed = {c["sessionId"]: c for c in host.call("GET", "/v1/sessions")["sessions"]}
    assert listed[chat]["title"] == "Moving"
    assert host.say(chat, "Where do I live?") == "You wrote: Where do I live?"
    request, = host.requests(chat=chat)  # A named chat asks for no title.
    said = [(i["role"], p["text"]) for i in request["body"]["input"] for p in i["content"]]
    old = [("user" if who == "owner" else "assistant", text) for who, _, text in lines]
    assert [s for s in said if s in old] == old
    assert {at for _, at, _ in lines} < stamps(host.journal(chat)[1:])
    with pytest.raises(HostError, match="409"):
        host.write_chat(lines, id=chat)
    for wrong in ([], lines[::-1], [("owner", START + timedelta(days=1), "Tomorrow")], [("bob", day, "Hi")]):
        with pytest.raises(HostError, match="400"):
            host.write_chat(wrong)


def test_the_main_chat_can_be_written_before_it_exists(model, tmp_path):
    with Host.start(START, model, main=[("owner", START - timedelta(days=1), "Call me Ada."), ("kami", START - timedelta(days=1), "Gladly, Ada.")]) as host:
        host.say(host.main, "Hello")
        body = json.dumps(host.requests(chat=host.main)[-1]["body"])
        assert "Call me Ada." in body and "Gladly, Ada." in body
        with pytest.raises(HostError, match="409"):
            host.write_chat([("owner", START, "Again")], main=True)


# ---- copies

def test_the_same_message_gives_the_same_journal_in_two_copies(host, model):
    model.when("Remember", Call("memory", {"action": "save", "place": "me", "title": "Drinks", "body": "The owner drinks tea."}))
    model.lines["background"] = lambda asked: "Nothing." if asked.results else [
        Call("background_progress", {"operation": "create", "at": (START + timedelta(days=9)).isoformat(), "purpose": "Look again"}), Call("session_search", {"query": "tea"})]
    chat = host.new_chat()
    host.say(chat, "Remember")
    host.add_items("ada@example.com", mail=[{"id": "m1", "at": START, "from": "b@x.example", "to": "ada@example.com", "subject": "Tea", "text": "Tea at five"}])
    host.background(True)
    host.move(days=2)
    with pytest.raises(RuntimeError, match="halt"):
        host.copy()
    host.halt()
    original = host.journal(chat)

    copies = [host.copy(model=model), host.copy(model=model)]
    outcomes = []
    try:
        for copy in copies:
            copy.run()
        for copy in copies:  # Both run at the same time.
            assert copy.now == START + timedelta(days=2)
            assert copy.journal(chat)[1:] == json.loads(json.dumps(original[1:]).replace(str(host.data), str(copy.data)))
            assert copy.requests() == []
            fresh = copy.new_chat()
            assert copy.say(chat, "Remember") == "Done."
            copy.say(fresh, "Hello")
            copy.move(days=1)
            own = copy.requests(purpose="background")[0]["chat"]
            journals = [copy.journal(c) for c in (chat, fresh, copy.main, own)]
            # Several conversations are summarized at once, so only their order may differ.
            asked = sorted(copy.requests(), key=lambda r: (r["at"], r["chat"] == own, r.get("about", "~")))
            for request in asked:
                del request["n"]
            outcomes.append(comparable(copy, {"journals": journals, "requests": asked}))
            leftover = [p for p in copy.data.rglob("*") if p.is_file() and str(host.data).encode() in p.read_bytes()]
            assert leftover == []
    finally:
        for copy in copies:
            copy.stop()
    assert outcomes[0]["journals"] == outcomes[1]["journals"]
    assert outcomes[0]["requests"] == outcomes[1]["requests"]
    assert host.journal(chat) == original


class Other(Script):
    name = "another"


def test_a_copy_that_starts_later_asks_its_own_model(host, model):
    """What became due in the time that it skips must not go to the model of the original."""
    model.lines["Remind me"] = lambda asked: "Done." if asked.results else remind(START + timedelta(days=1))
    chat = host.new_chat()
    host.say(chat, "Remind me")
    host.halt()
    new = Other()
    copy = host.copy(model=new)
    try:
        copy.run(START + timedelta(days=3))
        assert [(r["chat"], r["body"]["model"]) for r in copy.requests()] == [(chat, "another")]
        assert reminded(copy) and written(copy.journal(chat))[-1].startswith("You wrote:")
    finally:
        copy.stop()
        new.close()


def test_a_script_that_fails_is_an_error_at_once():
    def broken(asked):
        raise KeyError("no line for this")

    host = Host.start(START, ScriptedModel(broken))
    try:
        host.send(host.new_chat(), "Hello")
        with pytest.raises(HostError) as caught:
            host.idle()
        assert isinstance(caught.value.__cause__, KeyError)
    finally:
        with pytest.raises(RuntimeError, match="scripted model failed"):
            host.stop()
        host.model.close()


NOTHING = Raw({"id": "resp", "status": "completed", "output": []})
FAILED = Raw({"id": "resp", "status": "failed", "output": []})
CUT_OFF = Raw({"id": "resp", "status": "incomplete", "incomplete_details": {"reason": "max_output_tokens"},
               "output": [{"type": "message", "role": "assistant", "content": [{"type": "output_text", "text": "I will"}]}]})
REFUSED = Raw({"error": {"message": "refused"}}, status=400)


def every_day(asked):
    """Background work that arranges to go on tomorrow."""
    if asked.results:
        return "Nothing to do."
    now = datetime.fromisoformat(re.findall(r"Time sampled[^\n]*?(\d{4}-\d\d-\d\dT[\d:.]+(?:Z|[+-]\d\d:\d\d))", json.dumps(asked.body))[-1])
    return Call("background_progress", {"operation": "create", "at": (now + timedelta(days=1)).isoformat(), "purpose": "Look again"})


@pytest.mark.parametrize("kind, answer, work", [
    ("title", NOTHING, "the title of chat {chat}"), ("title", FAILED, "the title of chat {chat}"),
    ("summary", NOTHING, "the summary of chat {chat}"), ("summary", FAILED, "the summary of chat {chat}"),
    ("background", NOTHING, "a turn of chat (?!{chat})"), ("Hello", NOTHING, "a turn of chat {chat}"), ("Hello", CUT_OFF, "a turn of chat {chat}"),
], ids=["title-empty", "title-failed", "summary-empty", "summary-failed", "background-empty", "chat-empty", "chat-cut-off"])
def test_an_answer_that_kami_cannot_use_is_an_error(host, model, kind, answer, work):
    """The provider said 200, and Kami goes on without a word about it."""
    chat = host.new_chat()
    work = f"502: .*{work.format(chat=chat)}"
    if kind in ("title", "Hello"):
        model.lines[kind] = lambda asked: answer
        with pytest.raises(HostError, match=work):
            host.say(chat, "Hello")
    else:
        host.say(chat, "Hello")
        model.lines[kind] = lambda asked: answer
        host.background(True)
        with pytest.raises(HostError, match=work):
            host.move(hours=1)


def test_a_later_success_does_not_hide_a_failure(host, model):
    asked_for = []
    model.lines["background"] = every_day
    model.lines["summary"] = lambda asked: asked_for.append(1) or (REFUSED if len(asked_for) == 1 else "The owner said hello.")
    chat = host.new_chat()
    host.say(chat, "Hello")
    host.background(True)
    with pytest.raises(HostError, match=f"the summary of chat {chat}.*refused") as caught:
        host.move(days=3)
    assert len(asked_for) > 1 and str(caught.value).count("the summary of") == 1
    host.move(days=1)  # Told once.


def test_a_subagent_that_fails_is_an_error(host, model):
    model.when("Look into it", Call("subagent", {"description": "Look", "job": "Researcher", "prompt": "Find the tickets"}))
    host.worker({"when": "Find the tickets", "failure": "the request was refused"})
    chat = host.new_chat()
    with pytest.raises(HostError, match=f"502: .*the agent of chat {chat}.*refused"):
        host.say(chat, "Look into it")
    assert "refused" in json.dumps(host.requests(chat=chat, purpose="chat")[-1]["body"]["input"][-3:])  # Kami was told too.


def test_the_steps_of_a_workflow_go_to_the_same_agents(host, model):
    model.when("Compare them", Call("workflow", {"meta": {"name": "prices", "description": "Compare prices"}, "script": 'const [a, b] = await parallel([() => agent("Price of one"), () => agent("Price of two")]); return `${a} and ${b}`;'}))
    host.worker({"when": "Price of one", "answer": "Ten"}, {"when": "Price of two", "answer": "Twenty"})
    chat = host.new_chat()
    host.say(chat, "Compare them")
    host.idle()
    assert sorted(r["parent"] for r in host.requests(purpose="worker")) == [chat, chat]
    assert "Ten and Twenty" in json.dumps(host.requests(chat=chat, purpose="chat")[-1]["body"]["input"])


def test_an_agent_goes_on_in_its_conversation(host, model):
    """Over a second message, a restart and a copy, with the answers of the script."""
    model.when("Look into it", Call("subagent", {"description": "Look", "job": "Researcher", "prompt": "Find the tickets"}))
    model.lines["Ask again"] = lambda asked: "Done." if asked.results else Call("send_message", {
        "agent_id": host.requests(purpose="worker")[0]["chat"], "message": "Which seat?"})
    model.when("What did it do?", Call("list_agents", {}))
    host.worker({"when": "tickets", "answer": "Two tickets."}, {"when": "seat", "answer": "Seat 14."})
    chat = host.new_chat()

    def heard(host):
        return json.dumps(host.requests(chat=chat, purpose="chat")[-1]["body"]["input"][-3:])

    host.say(chat, "Look into it")
    assert "Two tickets." in heard(host)
    host.halt()
    host.run()
    host.say(chat, "Ask again")
    assert "Seat 14." in heard(host)
    first, second = host.requests(purpose="worker")
    assert (first["chat"], first["parent"]) == (second["chat"], chat) and "Which seat?" in json.dumps(second["body"])
    conversation, = [json.loads(p.read_text()) for p in host.data.glob(".dsh/agents/accounts/codex/*/sessions/*.json")]
    assert len(conversation) == 2  # The restarted CLI went on in the same one.
    host.halt()
    copy = host.copy(model=model)
    try:
        copy.run()
        model.lines["Ask again"] = lambda asked: "Done." if asked.results else Call("send_message", {"agent_id": first["chat"], "message": "Which seat?"})
        copy.say(chat, "Ask again")
        assert "Seat 14." in heard(copy)
        copy.say(chat, "What did it do?")
        assert "completed" in heard(copy)
    finally:
        copy.stop()


def test_background_work_that_stopped_is_an_error_until_it_goes_on(host, model):
    model.lines["background"] = lambda asked: REFUSED
    host.background(True)
    for days in (1, 30):
        with pytest.raises(HostError, match="background work"):
            host.move(days=days)
    assert host.call("GET", "/v1/settings/proactive")["phase"] == "error"
    with pytest.raises(HostError, match="background work"):
        host.idle()
    model.lines["background"] = every_day
    host.background(False)
    host.background(True)
    host.move(days=3)
    assert host.call("GET", "/v1/settings/proactive")["phase"] == "waiting"


def test_a_failure_is_known_after_a_restart(host, model):
    model.lines["Hello"] = lambda asked: REFUSED
    chat = host.new_chat()
    host.send(chat, "Hello")
    limit = time.monotonic() + 20
    while not any(e.get("type") == "turn/end" for e in host.journal(chat)) and time.monotonic() < limit:
        time.sleep(0.01)
    host.halt()
    copy = host.copy(model=model)
    try:
        for each in (host, copy):
            with pytest.raises(HostError, match=f"a turn of chat {chat}.*refused"):
                each.run()
            assert not each.process and each.folder.exists()
            each.run()
            assert each.say(chat, "Again") == "You wrote: Again"
    finally:
        copy.stop()


@pytest.mark.parametrize("halted", [False, True], ids=["running", "halted"])
def test_leaving_tells_a_failure_that_nobody_has_heard_of(model, halted):
    model.lines["Hello"] = lambda asked: time.sleep(0.2) or REFUSED
    with pytest.raises(HostError, match="502: .*a turn of chat .*refused") as caught:
        with Host.start(START, model) as host:
            chat = host.new_chat()
            host.send(chat, "Hello")
            if halted:
                limit = time.monotonic() + 20
                while not any(e.get("type") == "turn/end" for e in host.journal(chat)) and time.monotonic() < limit:
                    time.sleep(0.01)
                host.halt()
    assert str(caught.value).count("a turn of chat") == 1
    assert not host.process and not host.folder.exists()


def test_leaving_tells_a_failure_only_once(model):
    model.lines["Hello"] = lambda asked: REFUSED
    with Host.start(START, model) as host:
        with pytest.raises(HostError, match="refused"):
            host.say(host.new_chat(), "Hello")
    model.lines["background"] = lambda asked: REFUSED
    with Host.start(START, model) as host:
        host.background(True)
        with pytest.raises(HostError, match="background work has stopped"):
            host.move(days=1)


def test_leaving_does_not_hide_an_error(model):
    model.lines["Hello"] = lambda asked: REFUSED
    with pytest.raises(ZeroDivisionError) as caught:
        with Host.start(START, model) as host:
            chat = host.new_chat()
            host.send(chat, "Hello")
            limit = time.monotonic() + 20
            while not any(e.get("type") == "turn/end" for e in host.journal(chat)) and time.monotonic() < limit:
                time.sleep(0.01)
            1 / 0
    assert any("a turn of chat" in note for note in caught.value.__notes__)
    assert not host.folder.exists()


def test_a_copy_cannot_take_an_open_question_along(host, model):
    model.when("Plan", Call("ask_user_question", {"questions": [{"id": "place", "question": "Where to?", "options": [{"label": "Porto"}, {"label": "Rome"}]}]}))
    chat = host.new_chat()
    host.say(chat, "Plan")
    host.halt()
    with pytest.raises(RuntimeError, match=f"(?s)Where to.*{chat}"):
        host.copy()
    host.run()  # Its question is gone, as after a crash.
    host.say(chat, "Plan")
    question, = host.idle().questions
    host.answer(question, "Porto")
    host.idle()
    host.halt()
    host.copy(model=model).stop()


def test_one_folder_has_one_host(host, model):
    chat = host.new_chat()
    before = {p: p.read_bytes() for p in host.state.iterdir() if p.is_file()}
    with pytest.raises(RuntimeError, match="runs already"):
        Host.open(host.folder, model, zone="Asia/Tokyo")
    with pytest.raises(RuntimeError, match="runs already"):
        Host.start(START, model, folder=host.folder)
    assert before == {p: p.read_bytes() for p in host.state.iterdir() if p.is_file()}
    assert host.say(chat, "Still here?") == "You wrote: Still here?"
    other = Host(host.folder, host.binary, model, keep=True)
    with pytest.raises(RuntimeError, match="runs already"):
        other.copy()
    other.stop()
    assert host.say(chat, "And now?") == "You wrote: And now?"
    # A Host that was killed leaves nothing that keeps the next one out.
    host.process.kill()
    host.halt()
    host.run()


# ---- its own place, and an end

def test_it_starts_again_where_it_stopped(model, tmp_path):
    folder = tmp_path / "life"
    with Host.start(START, model, folder=folder) as host:
        chat = host.new_chat()
        host.say(chat, "One")
        host.move(days=1)
    assert folder.exists() and not host.process
    with Host.open(folder, model) as host:
        assert host.now == START + timedelta(days=1)
        host.say(chat, "Two")
        assert [r["n"] for r in host.requests()] == [1, 2, 3]


def test_the_time_zone_stays(model, tmp_path):
    folder = tmp_path / "life"
    with Host.start(START, model, folder=folder, zone="Asia/Tokyo") as host:
        chat = host.new_chat()

    def clock_in(host):
        host.say(chat, "What time is it?")
        return "17:00:00+09:00[Asia/Tokyo]" in json.dumps(host.requests()[-1]["body"])

    with Host.open(folder, model) as host:
        assert clock_in(host)
    saved = host.copy(tmp_path / "saved", model)  # Never run here.
    with Host.open(saved.folder, model) as copy:
        assert clock_in(copy)


def test_the_binary_stays_the_one_that_was_built(tmp_path):
    """Another process that builds this checkout must not change what later Hosts of this one run."""
    source, cache = tmp_path / "source", tmp_path / "cache"
    (source / "cmd" / "host").mkdir(parents=True)
    (source / "go.mod").write_text("module example\n\ngo 1.26\n")
    code = textwrap.dedent(f"""
        import sys
        from pathlib import Path
        sys.path.insert(0, {str(hosts.REPOSITORY / "sim")!r})
        from kamisim import host
        host.CACHE = Path({str(cache)!r})
        print(host.build(Path({str(source)!r})), flush=True)
        sys.stdin.read()
    """)

    def built(version):
        (source / "cmd" / "host" / "main.go").write_text(f'package main\n\nfunc main() {{ print("{version}") }}\n')
        program = subprocess.Popen([sys.executable, "-c", code], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)
        return program, Path(program.stdout.readline().strip())

    programs = []
    try:
        for version in ("one", "two", "one"):
            programs.append(built(version))
        binaries = [binary for _, binary in programs]
        said = [subprocess.run([b], capture_output=True, text=True, check=True).stderr for b in binaries]
        assert said == ["one", "two", "one"] and binaries[0] == binaries[2]
        for program, _ in programs:
            program.communicate()
        programs.append(built("three"))  # Nobody uses the others any more.
        assert [p.name for p in cache.glob("host-*")] == [programs[-1][1].name]
    finally:
        for program, _ in programs:
            program.kill()
            program.wait()
            program.stdin.close()
            program.stdout.close()


def test_a_host_that_fails_to_stop_does_not_keep_the_others(monkeypatch):
    """At the end of the program every folder goes, and every error is told."""
    model = ScriptedModel()
    running = [Host.start(START, model) for _ in range(3)]
    running[2].halt()  # Not running, but its folder is still there.
    halt = Host.halt

    def fails(self):
        halt(self)
        if self in running[:2]:
            raise TimeoutError(f"{self.folder.name} hangs")

    monkeypatch.setattr(Host, "halt", fails)
    monkeypatch.setattr(hosts, "_open", set(running))
    with pytest.raises(ExceptionGroup) as caught:
        hosts.stop_all()
    model.close()
    assert sorted(str(e) for e in caught.value.exceptions) == sorted(f"{h.folder.name} hangs" for h in running[:2])
    assert not any(h.folder.exists() or h.process for h in running)


def test_everything_a_host_writes_is_in_its_folder(host):
    host.say(host.new_chat(), "Hello")
    assert "agent-browser" not in " ".join(hosts._confined(host.binary, host.folder, host.model))
    assert list(host.folder.glob("tmp/agent-browser/*/owner.json"))


@pytest.mark.skipif(sys.platform != "darwin", reason="only macOS confines the Host")
def test_it_cannot_read_the_owners_files(host, model):
    here = str(Path(__file__).resolve())  # Inside the owner's home folder, and harmless.
    model.lines["Read"] = lambda asked: "\n".join(asked.results) or [Call("readfile", {"path": here}), Call("listfiles", {"path": str(Path.home())})]
    answer = host.say(host.new_chat(), "Read")
    assert "Drives the real Host" not in answer and "Library" not in answer
    assert answer.count(checks.REFUSED) == 2
    # The system refuses too, whatever the Host itself would do.
    for command, path in (("cat", here), ("ls", str(Path.home()))):
        tried = subprocess.run([*hosts._confined(Path("/bin") / command, host.folder, model), path], capture_output=True, text=True)
        assert tried.returncode != 0 and not tried.stdout and "Operation not permitted" in tried.stderr
        assert subprocess.run([f"/bin/{command}", path], capture_output=True).stdout


def test_the_door_tries_again_when_the_network_drops_out(monkeypatch):
    """Kami waits 30 seconds for an answer. One attempt that hangs must not take them all."""
    server, real, limits = socket.create_server(("127.0.0.1", 0)), socket.create_connection, []

    def connect(address, timeout):
        limits.append(timeout)
        if len(limits) < 3:
            raise OSError(65, "No route to host")
        return real(server.getsockname(), timeout)

    door = Door(["mail.example"])
    with server, real(("127.0.0.1", door.port), 10) as client:
        monkeypatch.setattr(socket, "create_connection", connect)
        client.sendall(b"CONNECT mail.example:443 HTTP/1.1\r\n\r\n")
        assert b"200" in client.recv(100)
        assert len(limits) == 3 and max(limits) <= 6
    door.close()


@pytest.mark.skipif(sys.platform != "darwin", reason="only macOS confines the Host")
def test_its_own_folder_may_be_in_the_owners_home(model):
    """Runs on saved mail are there. Beside its folder everything stays closed."""
    hosts.CACHE.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=hosts.CACHE) as place:
        place = Path(place).resolve()
        for name in ("own", "stored", "other"):
            (place / name).mkdir()
            (place / name / "file").write_text(name)
        (place / "archive").write_text("archive")
        inbox = hosts.Inbox(place / "archive", place / "stored")

        def may(command, path):
            return subprocess.run([*hosts._confined(Path("/bin") / command, place / "own", model, inbox, [1]), path], capture_output=True).returncode == 0

        assert [may("cat", place / p) for p in ("own/file", "stored/file", "archive", "other/file")] == [True, True, True, False]
        assert [may("ls", place / p) for p in ("own", "stored", "other")] == [True, True, False]
        assert [may("mkdir", place / p / "new") for p in ("own", "stored", "other")] == [True, True, False]
        assert not may("rm", place / "archive")


def test_only_this_computer_reaches_it(host):
    # The Host prints what it listens on, and `_ready` accepts no other address.
    assert re.search(rf"^Host ready: 127\.0\.0\.1:{host.port} ", host.log(), re.M)


SCRIPT = """
    import os, sys, time
    sys.path.insert(0, {folder!r})
    from datetime import datetime, timezone
    from kamisim.host import Host
    host = Host.start(datetime(2031, 3, 4, tzinfo=timezone.utc), binary={binary!r})
    print(host.process.pid, host.folder, flush=True)
    {then}
"""


@pytest.mark.parametrize("then, end, cleaned", [
    ("time.sleep(60)", signal.SIGINT, True),
    ("time.sleep(60)", signal.SIGTERM, False),
    ("time.sleep(60)", signal.SIGKILL, False),
    ("raise ValueError('a failed test')", None, True),
], ids=["ctrl-c", "terminated", "killed", "failed"])
def test_it_stops_with_the_program_that_started_it(then, end, cleaned):
    code = textwrap.dedent(SCRIPT.format(binary=str(hosts.build()), folder=str(Path(hosts.__file__).parents[1]), then=then))
    program = subprocess.Popen([sys.executable, "-c", code], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)
    pid, folder = program.stdout.readline().split()
    try:
        if end:
            assert alive(int(pid))
            program.send_signal(end)
        program.wait(30)
        limit = time.monotonic() + 20
        while alive(int(pid)) and time.monotonic() < limit:
            time.sleep(0.02)
        assert not alive(int(pid))
        assert not (cleaned and Path(folder).exists())
    finally:
        program.stdout.close()
        subprocess.run(["rm", "-rf", folder], check=True)


# ---- the ordinary program

def test_the_ordinary_host_has_nothing_of_this(tmp_path):
    """Neither the routes nor a clock that can be set nor the record are in the program people run."""
    ordinary = tmp_path / "host"
    environment = {"GOTOOLCHAIN": "go1.26.12", "GOFLAGS": "-p=4", **os.environ}
    subprocess.run(["go", "build", "-o", ordinary, "./cmd/host"], cwd=hosts.REPOSITORY, env=environment, check=True)
    texts = [b"/internal/sim", b"KAMI_SIM_", b"requests.jsonl", b"the clock is real; it cannot be moved", b"sign-in.json"]
    functions = ["kami/harness/clock.Start", "kami/harness/clock.Advance", "kami/internal/host.recordingTransport.RoundTrip",
                 "kami/internal/host.openRequestRecord", "kami/internal/host.(*simulation).settle", "kami/internal/host.(*scriptedWorkers).Open", "kami/internal/testsupport/clifixture.serveCodex", "kami/internal/connectors.(*Service).AddSimulated",
                 "kami/internal/host.ownTools.RoundTrip", "kami/internal/host.guardedTransport.RoundTrip", "kami/internal/host.(*openedFiles).limit", "kami/internal/connectors.(*Service).OpenInbox", "kami/internal/connectors/asof.Open"]

    def contents(program):
        raw = program.read_bytes()
        symbols = subprocess.run(["go", "tool", "nm", program], env=environment, cwd=hosts.REPOSITORY, check=True, capture_output=True, text=True).stdout
        names = {line.split(None, 2)[2] for line in symbols.splitlines() if len(line.split(None, 2)) == 3}
        return [t for t in texts if t in raw], [f for f in functions if f in names]

    assert contents(ordinary) == ([], [])
    assert contents(hosts.build()) == (texts, functions)  # So the search does find them.
