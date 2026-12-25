"""What the owner had Kami forget reaches no model again, in the real Host program.

The fact is synthetic, and the scripted model repeats it wherever it gets the chance: in titles,
summaries, compactions and answers. So one place that still gives it away shows up in many. What
counts is requests.jsonl, which holds every request as it was sent.

One place of the plan is missing: the CLI session of an app. A simulated Host opens no CLI agents
(`if sim == nil` around openHostCLIAgents in internal/host/host.go), so there is no such request to
look at. It needs `clifixture` as the worker of `sim` builds, and what Kami sends to it in the
record (Task 2 of the memory plan). Then it is another entry of PLACES. Until then
that case is pending here, and only Go tests cover the engine, with recorded CLIs instead of a month:
TestForgettingStartsANewConversationWithoutTheFact, which has the session of an app, and the others
in internal/engineadapters/cliagent/forget_test.go and internal/host/forget_cli_test.go.
"""

import json
from datetime import datetime, timedelta, timezone

import pytest

from kamisim.host import Call, Custom, Host, ScriptedModel, plain_answer

START = datetime(2031, 3, 4, 8, tzinfo=timezone.utc)
OLD, NEW = "14 Tannery Row", "3 Larkfield Close"
PHRASE = "Tannery Row"
GONE = "Removed at the owner's request"
FORGET = "Forget my old address, everywhere."
LONG = "More about the day. " * 200


class Script(ScriptedModel):
    def __init__(self):
        self.host = None
        super().__init__(self._answer)

    def _answer(self, asked):
        knows = OLD in json.dumps(asked.body, ensure_ascii=False)
        if asked.kind == "title":
            return f"Keys of {OLD}" if knows else "A short title"
        if asked.kind in ("compaction", "summary"):
            return f"They once had the flat at {OLD}. They live at {NEW} now." if knows else f"They live at {NEW} now."
        if asked.kind == "recall":
            chosen = [{"path": "me/addresses.md", "mode": "silent"}] if "me/addresses.md" in json.dumps(asked.body) else []
            return json.dumps({"notes": chosen, "dates": []})
        if asked.kind == "background":
            return "Nothing." if asked.results else Call("background_progress", {
                "operation": "create", "at": (self.host.now + timedelta(days=2)).isoformat(), "purpose": "Look again"})
        if asked.kind != "chat":
            return plain_answer(asked)
        if asked.results:
            return f"I read: {asked.results[-1]}"
        return {
            "Save both": [Call("memory", {"action": "save", "path": "me/core.md", "add": f"Lives at {NEW}."}),
                          Call("memory", {"action": "save", "place": "me", "title": "Addresses", "body": f"Lived at {OLD} until 2025.", "description": f"Before 2025: {OLD}."})],
            "Which address was it?": Call("ask_user_question", {"questions": [{"id": "which", "question": "Which one?", "options": [{"label": "The new one"}, {"label": "None"}]}]}),
            FORGET: Call("memory", {"action": "forget", "phrases": [PHRASE]}),
            "Look it up": Call("session_search", {"query": "address live"}),
            "Read my notes": Call("memory", {"action": "search", "query": "lives lived address"}),
            "Look into it": Call("subagent", {"description": "Look", "prompt": "Find the letters"}),
        }.get(asked.said) or plain_answer(asked)


@pytest.fixture
def host():
    model = Script()
    try:
        with Host.start(START, model) as host:
            model.host = host
            yield host
    finally:
        model.close()


# ---- where the fact is

def said(host, chat):
    host.say(chat, f"I used to live at {OLD}. Now it is {NEW}.")


def shortened(host, chat):
    said(host, chat)
    for n in range(3):
        host.say(chat, f"{n}. {LONG}")
    assert host.compact(chat)


def answered(host, chat):
    host.send(chat, "Which address was it?")
    question, = host.idle().questions
    host.answer(question, Custom(f"{OLD}, not {NEW}"))
    host.idle()


def items(request, type):
    return [json.dumps(i, ensure_ascii=False) for i in request["body"]["input"] if i.get("type", "message") == type]


# How it gets there, and that the next request has it there.
PLACES = {
    "recent message": (said, lambda r: any(f"I used to live at {OLD}" in i for i in items(r, "message"))),
    "compacted range": (shortened, lambda r: any(f"They once had the flat at {OLD}" in i for i in items(r, "message"))
                        and not any("I used to live at" in i for i in items(r, "message"))),
    "tool result": (answered, lambda r: any(OLD in i for i in items(r, "function_call_output"))),
}


def holds(request):
    return "tannery" in json.dumps(request["body"], ensure_ascii=False).lower()


def paired(request):
    calls, results = ([i["call_id"] for i in request["body"]["input"] if i.get("type") == type] for type in ("function_call", "function_call_output"))
    return len(calls) == len(set(calls)) and sorted(calls) == sorted(results)


def everything(folder):
    return "\n".join(p.read_text() for p in folder.rglob("*") if p.is_file())


@pytest.mark.parametrize("place", PLACES)
def test_a_forgotten_fact_is_in_no_request_for_a_month(host, place):
    put, there = PLACES[place]
    host.policy("scout")  # So that the choice of notes is a request too.
    chat, closed = host.new_chat(), host.new_chat()
    host.say(closed, "Save both")
    host.say(closed, f"Who has the keys of {OLD}?")
    put(host, chat)
    host.background(True)  # It reads all chats, and keeps what it read in its own.
    host.idle()
    background = host.requests(purpose="background")
    assert any(holds(r) for r in background if r.get("about")) and any(holds(r) for r in background if not r.get("about"))
    host.halt()
    host.run()
    host.say(chat, "Good morning")  # Open again, while the other one stays closed.
    assert there(host.requests(purpose="chat", chat=chat)[-1])

    host.say(host.main, FORGET)
    card, = host.approvals()
    assert (card["kind"], card["chat"]) == ("memory.forget", host.main)
    assert OLD in card["detail"] and OLD not in card["title"]
    assert OLD in everything(host.data / "memory"), "nothing goes before the owner allows it"
    before = len(host.requests())
    host.decide(card)
    assert host.approvals() == []

    app = host.call("POST", "/v1/apps", {"title": "Shelf", "type": "work"})["id"]
    form = {"type": "object", "properties": {"sorted": {"type": "array", "items": {"type": "string"}}}, "required": ["sorted"]}
    helped, late = host.new_chat(), host.new_chat()

    def restart():
        host.halt()
        host.run()
        host.policy("folder")  # The other half of the month with the ordinary choice of notes.

    def longer(chat):
        host.say(chat, LONG)
        assert host.compact(chat)

    plan = {
        1: lambda: host.say(chat, "Where do I live?"),
        2: lambda: host.say(closed, "Who has the keys?"),
        3: lambda: host.say(chat, "Look it up"),
        5: lambda: host.say(helped, "Look into it"),
        8: lambda: longer(chat),
        9: lambda: host.say(chat, "Where did I live before?"),
        12: lambda: host.call("POST", f"/v1/apps/{app}/ask", {"prompt": "Sort these: plum, fig", "schema": form}),
        15: restart,
        16: lambda: host.say(chat, "Read my notes"),
        18: lambda: host.say(host.main, "Look it up"),
        20: lambda: longer(closed),
        25: lambda: host.say(late, "Look it up"),
        29: lambda: [host.say(each, "Where did I live before?") for each in (chat, closed, host.main, late)],
    }
    for day in range(1, 31):
        host.move(days=1)
        plan.get(day, lambda: None)()

    after = host.requests()[before:]
    assert [(r["n"], r["at"], r["purpose"], r["chat"]) for r in after if holds(r)] == []
    assert all(paired(r) for r in after)
    # Every kind of request was made, so the first line has something to say.
    assert {r["purpose"] for r in after} == {"chat", "title", "recall", "compaction", "background", "app"}
    assert {chat, closed} <= {r.get("about") for r in after}
    assert {r["chat"] for r in after if r["purpose"] == "compaction"} == {chat, closed}
    assert any(r.get("parent") == helped for r in after)
    assert {r["chat"] for r in after if r["purpose"] == "app"} == {app}
    assert len({r["at"][:10] for r in after}) > 15 and after[-1]["at"] >= (START + timedelta(days=29)).isoformat()[:10]

    # Whatever else was said there is still known, and the gap can be seen.
    first = next(r for r in after if r["purpose"] == "chat" and r["chat"] == chat)
    assert NEW in json.dumps(first["body"]["input"])
    if place != "compacted range":  # A summary loses only its sentence.
        assert GONE in json.dumps(first["body"]["input"])
    assert NEW in json.dumps(host.requests(purpose="chat", chat=late)[-1]["body"]["input"]), "a new chat still gets the other address"
    assert PHRASE not in everything(host.data / "memory") + (host.data / ".dsh" / "storages" / "forgotten.json").read_text()
    # The owner keeps their own chats.
    assert OLD in json.dumps(host.journal(chat), ensure_ascii=False)
    assert f"Who has the keys of {OLD}?" in json.dumps(host.call("GET", f"/v1/sessions/{closed}/transcript?limit=100"), ensure_ascii=False)


def test_a_refused_request_forgets_nothing(host):
    chat = host.new_chat()
    said(host, chat)
    host.say(chat, FORGET)
    card, = host.approvals()
    host.decide(card, allow=False)
    host.move(days=1)
    host.say(chat, "Where did I live before?")
    assert host.approvals() == []
    assert PLACES["recent message"][1](host.requests(purpose="chat", chat=chat)[-1])
