"""Goals with a topic, and what is unread, in the real Host program."""

import json
from datetime import datetime, timezone

import pytest

from kamisim.host import Host, HostError, ScriptedModel

START = datetime(2031, 3, 5, 8, tzinfo=timezone.utc)


@pytest.fixture
def model():
    script = ScriptedModel()
    yield script
    script.close()
    assert not script.errors


def refused(host, status, method, path, body):
    with pytest.raises(HostError) as error:
        host.call(method, path, body)
    assert error.value.status == status


def test_goals_and_unread_marks_follow_the_topic(model):
    with Host.start(START, model) as host:
        def topic():
            return next(t for t in host.call("GET", "/v1/topics")["topics"] if t["slug"] == "work")

        def listed(chat):
            return next(s for s in host.call("GET", "/v1/sessions?limit=100")["sessions"] if s["sessionId"] == chat)

        goal = host.call("POST", "/v1/board/goals", {"title": "Launch in May", "topic": "work"})
        assert goal["topic"] == "work"
        refused(host, 400, "POST", "/v1/board/goals", {"title": "Sail", "topic": "nowhere"})

        chat = topic()["sessionId"]
        assert topic()["unread"] == 0 and "lastMessageAt" not in topic()
        host.say(chat, "Good morning")
        assert "Launch in May" in json.dumps(host.requests(purpose="chat")[-1]["body"])
        host.say(chat, "And now?")
        assert topic()["unread"] == listed(chat)["unread"] == 2

        first, second = [e["seq"] for e in host.journal(chat) if e["type"] == "assistant/message"]
        read = f"/v1/sessions/{chat}/read"
        assert host.call("PUT", read, {"seq": second})["unread"] == 0
        late = host.call("PUT", read, {"seq": first})
        assert (late["readSeq"], late["unread"]) == (second, 0)
        host.say(chat, "One more")
        assert topic()["unread"] == 1

        host.halt()
        host.run()
        assert topic()["unread"] == listed(chat)["unread"] == 1

        side = host.new_chat()
        host.say(side, "Hello")
        host.call("PUT", f"/v1/sessions/{side}/read", {"seq": 1})
        assert side in (host.data / ".dsh/storages/readstate.json").read_text()
        host.call("DELETE", f"/v1/sessions/{side}")
        assert side not in (host.data / ".dsh/storages/readstate.json").read_text()
        refused(host, 404, "PUT", f"/v1/sessions/{side}/read", {"seq": 1})

        host.call("DELETE", "/v1/topics/work")
        refused(host, 400, "POST", "/v1/board/goals", {"title": "Sail", "topic": "work"})
        refused(host, 404, "PUT", read, {"seq": second})
