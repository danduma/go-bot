"""Duties of a topic, from the owner's sentence to the result, in the real Host program."""

import json
from datetime import datetime, timedelta, timezone

import pytest

from kamisim.host import Call, Host, ScriptedModel, plain_answer

START = datetime(2031, 3, 5, 8, tzinfo=timezone.utc)  # A Wednesday.
MONDAY = datetime(2031, 3, 10, 9, tzinfo=timezone.utc)
RULE = "DTSTART;TZID=Europe/London:20310305T090000\nRRULE:FREQ=WEEKLY;BYDAY=MO"
NOTE = "memory/topics/work/duties/draft-posts.md"


class Script(ScriptedModel):
    def __init__(self):
        self.calls = {}
        super().__init__(self._answer)

    def _answer(self, asked):
        if asked.kind == "chat" and "[SCHEDULE REMINDER" in asked.said:
            return "Here are three posts."
        call = self.calls.get(asked.said) if asked.kind == "chat" else None
        return call if call and not asked.results else plain_answer(asked)


@pytest.fixture
def model():
    script = Script()
    yield script
    script.close()
    assert not script.errors


def topics(host, **arguments):
    """Has Kami use its tool because the owner said something, and returns what the tool said."""
    said = f"Please do this: {json.dumps(arguments)}"
    host.model.calls[said] = Call("topics", arguments)
    chat = host.new_chat()
    host.say(chat, said)
    asked = [r for r in host.requests(purpose="chat") if r["chat"] == chat][-1]
    output = [i for i in asked["body"]["input"] if i.get("type") == "function_call_output"][-1]["output"]
    return json.loads(output) if isinstance(output, str) and output.startswith(("{", "[")) else output


def duty(host):
    work = next(t for t in topics(host, action="list") if t["slug"] == "work")
    return work["duties"][0] if work["duties"] else None


def runs(host, session):
    return sum(e["type"] == "user/message" and "[SCHEDULE REMINDER" in json.dumps(e["data"]) for e in host.journal(session))


def test_a_duty_from_the_owners_word_to_its_end(model):
    with Host.start(START, model) as host:
        work = next(t for t in topics(host, action="list") if t["slug"] == "work")["sessionId"]
        made = topics(host, action="set_duty", slug="work", title="Draft posts", when="schedule", rrule=RULE,
                      instructions="Draft three posts. Ask before publishing.", ask_first=True)
        assert made["nextRun"] == "2031-03-10T09:00:00.000Z" and "problem" not in made
        assert "x-schedule" in (host.data / NOTE).read_text()

        host.move(MONDAY + timedelta(minutes=1))
        assert runs(host, work) == 1
        last = duty(host)["lastResult"]
        assert (last["outcome"], last["text"], last["sessionId"]) == ("completed", "Here are three posts.", work)

        # Paused by hand in the note, and nobody reads it before the next Monday.
        note = host.data / NOTE
        note.write_text(note.read_text().replace("x-state: active", "x-state: paused"))
        host.move(MONDAY + timedelta(days=7, minutes=1))
        assert runs(host, work) == 1 and duty(host)["paused"]

        host.halt()
        host.run()
        assert duty(host)["paused"] and duty(host)["lastResult"] == last
        host.move(MONDAY + timedelta(days=14, minutes=1))
        assert runs(host, work) == 1

        # The Tasks page resumes it, on another day, through the note.
        task = next(t for t in host.call("GET", "/v1/host/schedules")["tasks"] if t.get("duty"))
        assert (task["status"], task["topic"]) == ("paused", "work")
        patch = {"active": True, "timing": {"kind": "weekly", "weekly": {"time": "10:00:00", "time_zone": "Europe/London", "weekdays": [3]}}}
        host.call("PATCH", f"/v1/host/schedules/{task['record']['id']}", {"id": task["record"]["id"], "action": "update", "patch": patch, "expectedUpdatedAt": task["updatedAt"]})
        assert "BYDAY=WE" in note.read_text() and "x-state: active" in note.read_text()
        host.move(MONDAY + timedelta(days=17))
        assert runs(host, work) == 2

        topics(host, action="remove_duty", slug="work", duty="draft-posts")
        assert not note.exists() and duty(host) is None
        assert not [t for t in host.call("GET", "/v1/host/schedules")["tasks"] if t.get("duty")]
        host.move(days=8)
        assert runs(host, work) == 2


def test_the_background_agent_gets_duties_that_follow_the_news(model):
    with Host.start(START, model) as host:
        topics(host, action="set_duty", slug="travel", title="Fares", when="news", instructions="Tell me when fares to Lisbon fall.")
        host.background(True)
        host.move(hours=2)
        asked = host.requests(purpose="background")
        assert asked and "Tell me when fares to Lisbon fall." in json.dumps(asked[-1]["body"])
        assert "set_duty" not in json.dumps(asked[-1]["body"]["tools"])
