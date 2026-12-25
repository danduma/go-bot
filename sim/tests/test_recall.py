"""What the memory brings into a conversation, in the real Host program. Only the model is scripted."""

import json
from datetime import datetime, timezone

import pytest

from kamisim.host import Call, Host, HostError, ScriptedModel, plain_answer

START = datetime(2031, 3, 4, 8, tzinfo=timezone.utc)
FOLDER = {
    "me/core.md": ("Profile", "About you", "The owner is called CORE-NAME."),
    "people/zebra.md": ("Person", "Zebra", "Zebra plays the CHOSEN-CELLO."),
    "people/reader.md": ("Person", "Reader", "Reader lives in READ-TOWN."),
    "topics/travel/topic.md": ("Topic", "Travel", "The TRAVEL-STATE is open."),
    "topics/travel/preferences.md": ("Preference", "Travel rules", "Always take the TRAVEL-TRAIN."),
}


class Script(ScriptedModel):
    def __init__(self):
        self.chosen = '{"notes": [], "dates": []}'
        super().__init__(self._answer)

    def _answer(self, asked):
        if asked.kind == "recall":
            return self.chosen
        if asked.kind == "chat" and asked.said == "Look it up" and not asked.results:
            return Call("memory", {"action": "read", "path": "people/reader.md"})
        return plain_answer(asked)


@pytest.fixture
def model():
    script = Script()
    yield script
    script.close()
    assert not script.errors


@pytest.fixture
def host(model):
    with Host.start(START, model) as host:
        for name, (kind, title, body) in FOLDER.items():
            path = memory(host) / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(f"---\ntype: {kind}\ntitle: {title}\ndescription: About {title}\n---\n\n{body}\n")
        yield host


def memory(host):
    return host.data / "memory"


def last(host, chat):
    """What the model read before its last answer, as (role, text)."""
    body = host.requests(purpose="chat", chat=chat)[-1]["body"]
    return [(i["role"], p.get("text", "")) for i in body["input"] if i.get("role") for p in i["content"]]


def texts(host, chat):
    return json.dumps(host.requests(purpose="chat", chat=chat)[-1]["body"]["input"])


def test_every_policy_answers(host):
    for policy in ("none", "full", "grep", "folder", "walls", "scout", "oracle"):
        assert host.policy(policy) == policy
        chat = host.new_chat()
        assert host.say(chat, "Tell me about Zebra") == "You wrote: Tell me about Zebra"
        got = texts(host, chat)
        assert ("CORE-NAME" in got) == (policy != "none"), policy
        assert ("CHOSEN-CELLO" in got) == (policy in ("full", "grep")), policy
        assert all(text.strip() for role, text in last(host, chat) if role == "user"), policy
    with pytest.raises(HostError, match="400"):
        host.policy("guess")


def test_scout_chooses_with_the_owners_time_and_the_choice_leaves_with_its_turn(host, model):
    host.policy("scout")
    chat = host.new_chat()
    model.chosen = '```json\n{"notes": [{"path": "people/zebra.md", "mode": "mention"}], "dates": []}\n```'
    host.say(chat, "Who plays?")
    said = last(host, chat)
    assert "CHOSEN-CELLO" in said[[text for _, text in said].index("Who plays?") - 1][1]
    asked, = host.requests(purpose="recall", chat=chat)
    assert "Tuesday 2031-03-04T" in json.dumps(asked["body"])
    assert asked["body"]["reasoning"]["effort"] == "low" and not asked["body"].get("tools")
    model.chosen = '{"notes": [], "dates": []}'
    host.say(chat, "Look it up")
    assert "READ-TOWN" in texts(host, chat) and "CHOSEN-CELLO" not in texts(host, chat)
    host.say(chat, "Go on. " + "More about the day. " * 200)
    assert "READ-TOWN" not in texts(host, chat) and "removed after its turn" in texts(host, chat)
    assert host.compact(chat)
    for request in host.requests(purpose="compaction", chat=chat):
        assert not any(fact in json.dumps(request["body"]) for fact in ("CHOSEN-CELLO", "READ-TOWN", "CORE-NAME"))
    records = host.call("GET", f"/v1/sessions/{chat}/recall")
    assert [r["turn"] for r in records] == [1, 2, 3]
    first, = host.call("GET", f"/v1/sessions/{chat}/recall?turn=1")
    assert {"path": "people/zebra.md", "mode": "mention", "why": "scout"} in first["result"]["notes"]


def test_a_tag_brings_a_topic_and_goes_after_six_turns(host):
    chat = host.new_chat()
    host.say(chat, "@Travel plan it")
    assert "TRAVEL-TRAIN" in texts(host, chat)
    for n in range(5):
        host.say(chat, f"Next {n}")
        assert "TRAVEL-TRAIN" in texts(host, chat)
    host.say(chat, "Next 5")
    assert "TRAVEL-TRAIN" not in texts(host, chat)


def test_oracle_choices_are_scoped_to_the_chat_and_survive_restart(model, tmp_path):
    folder = tmp_path / "oracle"
    with Host.start(START, model, folder=folder) as host:
        path = memory(host) / "people" / "zebra.md"
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("---\ntype: Person\ntitle: Zebra\n---\n\nORACLE-CELLO.\n")
        chosen = host.new_chat()
        other = host.new_chat()
        host.policy("oracle", {chosen: ["people/zebra.md"]})
        host.say(chosen, "Who plays?")
        assert "ORACLE-CELLO" in texts(host, chosen)
        host.say(other, "Who plays?")
        assert "ORACLE-CELLO" not in texts(host, other)
    with Host.open(folder, model) as host:
        assert host.policy() == "oracle"
        host.say(chosen, "Who plays now?")
        assert "ORACLE-CELLO" in texts(host, chosen)


def test_the_policy_and_the_forgetting_outlive_a_restart(model, tmp_path):
    folder = tmp_path / "life"
    with Host.start(START, model, folder=folder) as host:
        (memory(host) / "me" / "preferences.md").write_text("---\ntype: Preference\ntitle: Preferences\n---\n\nALWAYS-RHYME.\n")
        host.policy("grep")
        chat = host.new_chat()
        host.say(chat, "One")
        assert "ALWAYS-RHYME" in texts(host, chat)
        (memory(host) / "me" / "preferences.md").write_text("---\ntype: Preference\ntitle: Preferences\n---\n")
    with Host.open(folder, model) as host:
        assert host.policy() == "grep"
        host.say(chat, "Two")
        assert "ALWAYS-RHYME" not in texts(host, chat)
