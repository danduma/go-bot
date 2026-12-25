"""Where a message from Kami's own work arrives, in the real Host program with a scripted model."""

import json
from datetime import datetime, timezone

import pytest

from kamisim.host import Call, Host, ScriptedModel, plain_answer, written

START = datetime(2031, 3, 4, 8, tzinfo=timezone.utc)
NEWS = "Flight KM-41 is cancelled."


@pytest.mark.parametrize("important", [True, False])
def test_a_message_reaches_a_topic_where_nobody_has_written(important):
    calls = []

    def answer(asked):
        if asked.kind == "background" and not calls:
            calls.append(asked)
            return Call("message_owner", {"topic": "travel", "text": NEWS, "important": important, "chance": 0.9, "reason": "They fly today"})
        if asked.kind == "chat":
            return "LINE" if "already written to the user in the topic" in asked.said else "DETAILS"
        return plain_answer(asked)

    model = ScriptedModel(answer)
    try:
        with Host.start(START, model) as host:
            travel = next(t["sessionId"] for t in host.call("GET", "/v1/topics")["topics"] if t["slug"] == "travel")
            welcome = written(host.journal(host.main))

            def check():
                assert written(host.journal(travel)) == ["DETAILS"]
                assert written(host.journal(host.main)) == welcome + ["LINE"] * important
                assert not json.loads((host.data / ".dsh/storages/proactive.json").read_text()).get("messages")
                seq = next(e["seq"] for e in host.journal(travel) if e["type"] == "assistant/message")
                marks = host.call("GET", f"/v1/sessions/{host.main}/transcript").get("marks") or {}
                links = [mark["link"] for mark in marks.values() if "link" in mark]
                assert [(link["sessionId"], link["seq"]) for link in links] == [(travel, seq)] * important

            host.background(True)
            host.idle()
            check()
            host.halt()
            host.run()
            host.move(hours=2)
            check()
    finally:
        model.close()
