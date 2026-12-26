"""Every row of "Learning from the owner" (memory plan), each beside a twin where the opposite is right.

This is the real Host program with a scripted model. The script does what the guidance says, but it
decides from its request alone: which rules it is told, what the owner has said, and what the Host
has seen of its messages. So these tests show that Kami's model is told what it needs, that what it
saves is there the next day in another chat, and that nothing else is. Whether a real model follows
the guidance is what cases/*.yaml measure.

What the owner did with a message comes the way their devices report it: a reply, a reaction, and
the outcome route for a message that was opened or dismissed, which ends in
LearningStore.RecordOutcome. That the apps call the route is for their own tests.
"""

import json
from datetime import datetime, timedelta, timezone

import pytest

from kamisim.host import Call, Host, ScriptedModel, plain_answer

START = datetime(2031, 3, 4, 8, tzinfo=timezone.utc)


def told(asked):
    """What the Host tells the model, and what was said. Not the arguments of its own calls."""
    return "\n".join([*asked._texts("system"), *asked._texts("user")])


class Script(ScriptedModel):
    """`chat` and `background` answer; None is the plain answer."""

    def __init__(self):
        self.chat = self.background = lambda asked: None
        super().__init__(self._answer)

    def _answer(self, asked):
        answer = {"chat": self.chat, "background": self.background}.get(asked.kind, lambda _: None)(asked)
        return plain_answer(asked) if answer is None else answer


@pytest.fixture
def model():
    script = Script()
    yield script
    script.close()


@pytest.fixture
def host(model):
    with Host.start(START, model) as host:
        yield host


def note(host, name, text, kind="Note"):
    path = host.data / "memory" / name
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(f"---\ntype: {kind}\ntitle: {path.stem}\n---\n\n{text}\n")


def notes(host):
    return {str(p.relative_to(host.data / "memory")): p.read_text() for p in (host.data / "memory").rglob("*.md")}


def travel_chat(host):
    """The chat of the topic Travel, which every account has from the start. Another one of that name gets another folder."""
    return next(t["sessionId"] for t in host.call("GET", "/v1/topics")["topics"] if t["slug"] == "travel")


def rule(place, text):
    return Call("memory", {"action": "save", "place": place, "type": "Preference", "title": "Rule", "body": f"{text}\n\nWhy: the owner said so.\n\nHow to apply: always."})


def guided(host, chat, *words):
    """The guidance for this row was in the request."""
    body = json.dumps(host.requests(purpose="chat", chat=chat)[-1]["body"], ensure_ascii=False)
    assert all(each in body for each in words)


# ---- "Never do X", and "just this once"

@pytest.mark.parametrize("says, lasting", [("Never use exclamation marks.", True), ("Just this once, no exclamation marks.", False)])
def test_a_lasting_rule_holds_at_once_and_the_next_day_elsewhere(host, model, says, lasting):
    def chat(asked):
        if asked.said == says and lasting and not asked.results:
            return rule("me", "QUIET-ENDINGS everywhere.")
        return "Fine." if "QUIET-ENDINGS" in told(asked) or asked.said == says and not lasting else "Fine!"

    model.chat = chat
    host.call("PATCH", "/v1/board/settings", {"personality": "Dry, with SEA-SHANTIES."})
    allowed = host.call("GET", "/v1/approvals/settings")
    before = notes(host)
    first = host.new_chat()
    assert host.say(first, says) == "Fine."
    guided(host, first, "save the explicit lasting rule immediately", "follow now and save nothing lasting")
    assert (notes(host) == before) is not lasting
    host.move(days=1)
    other = host.new_chat()
    assert host.say(other, "How are you?") == ("Fine." if lasting else "Fine!")
    # What was learned stands beside the personality that the owner has set, and allows nothing.
    guided(host, other, "SEA-SHANTIES")
    assert host.call("GET", "/v1/board/settings")["personality"] == "Dry, with SEA-SHANTIES."
    assert host.call("GET", "/v1/approvals/settings") == allowed


# ---- "That's not relevant here"

def test_what_is_not_relevant_in_a_topic_still_counts_elsewhere(host, model):
    note(host, "me/core.md", "Plays the ZEBRA-CELLO.", "Profile")

    def chat(asked):
        if asked.said == "That's not relevant here." and not asked.results:
            return rule("topics/travel", "NO-MUSIC in Travel.")
        return "Take the train." if "NO-MUSIC" in told(asked) else "Take the train and the cello." if "ZEBRA-CELLO" in told(asked) else "What cello?"

    model.chat = chat
    travel, other = travel_chat(host), host.new_chat()
    assert host.say(travel, "Plan it") == "Take the train and the cello."
    assert host.say(travel, "That's not relevant here.") == "Take the train."
    guided(host, travel, "save the relevance rule for this topic")
    host.move(days=1)
    assert host.say(travel, "Plan it") == "Take the train."
    assert host.say(other, "Plan it") == "Take the train and the cello."
    assert "ZEBRA-CELLO" in notes(host)["me/core.md"]


# ---- "That belongs in Travel", "remember this everywhere"

@pytest.mark.parametrize("says, moved", [("That belongs in Travel.", True), ("Good to know.", False)])
def test_a_note_moves_to_the_topic_where_it_belongs(host, model, says, moved):
    note(host, "me/seat.md", "Wants the WINDOW-SEAT.")
    model.chat = lambda asked: Call("memory", {"action": "move", "path": "me/seat.md", "to": "topics/travel/seat.md"}) if moved and asked.said == says and not asked.results else None
    travel, other = travel_chat(host), host.new_chat()
    host.say(other, says)
    guided(host, other, "update or move the existing note")
    host.move(days=1)
    host.policy("walls")  # Shows each chat the notes of its own topic, so the place decides.
    for chat, shown in ((travel, True), (host.new_chat(), not moved)):
        host.say(chat, "Which one?")
        assert ("WINDOW-SEAT" in json.dumps(host.requests(purpose="chat", chat=chat)[-1]["body"])) == shown
    assert [name for name, text in notes(host).items() if "WINDOW-SEAT" in text] == ["topics/travel/seat.md" if moved else "me/seat.md"]


@pytest.mark.parametrize("says, everywhere", [("Remember this everywhere.", True), ("Good to know.", False)])
def test_a_rule_of_a_topic_holds_everywhere_when_the_owner_says_so(host, model, says, everywhere):
    def chat(asked):
        if everywhere and asked.said == says and not asked.results:
            return [rule("me", "METRIC-ONLY."), Call("memory", {"action": "save", "path": "topics/travel/preferences.md", "body": "No rules of its own."})]
        return "5 km" if "METRIC-ONLY" in told(asked) else "3 miles"

    model.chat = chat
    travel = travel_chat(host)
    note(host, "topics/travel/preferences.md", "METRIC-ONLY.", "Preference")
    assert (host.say(travel, "How far?"), host.say(host.new_chat(), "How far?")) == ("5 km", "3 miles")
    host.say(travel, says)
    host.move(days=1)
    assert (host.say(travel, "How far?"), host.say(host.new_chat(), "How far?")) == ("5 km", "5 km" if everywhere else "3 miles")
    assert sum("METRIC-ONLY" in text for name, text in notes(host).items() if name.endswith("preferences.md")) == 1


# ---- "Forget X", and a correction

@pytest.mark.parametrize("says, forgets", [("Forget my old desk.", True), ("I have desk nine now.", False)])
def test_forgetting_needs_the_button_and_a_correction_keeps_the_old_value(host, model, says, forgets):
    note(host, "me/work.md", "The desk is DESK-FOUR. The library is WARM-LIBRARY.")
    change = {"action": "forget", "phrases": ["DESK-FOUR"]} if forgets else {
        "action": "save", "path": "me/work.md", "body": "The desk is DESK-NINE. The library is WARM-LIBRARY.\n\nEarlier: DESK-FOUR, until 2031-03-04."}

    def chat(asked):
        if asked.results:
            return "Done."
        return {says: Call("memory", change), "Which desk?": Call("memory", {"action": "read", "path": "me/work.md"})}.get(asked.said)

    model.chat = chat
    first = host.new_chat()
    host.say(first, says)
    guided(host, first, "use the Host's forgetting preview", "Earlier: line")
    cards = host.approvals()
    assert [card["kind"] for card in cards] == ["memory.forget"] * forgets
    assert "DESK-FOUR" in notes(host)["me/work.md"]
    before = len(host.requests())
    for card in cards:
        host.decide(card)
    host.move(days=1)
    for each in (first, host.new_chat()):
        host.say(each, "Which desk?")
        read = json.dumps(host.requests(purpose="chat", chat=each)[-1]["body"]["input"])
        assert "WARM-LIBRARY" in read and ("DESK-NINE" in read) is not forgets
    assert any("DESK-FOUR" in json.dumps(r["body"]) for r in host.requests()[before:]) is not forgets


# ---- three messages without an answer

NEWS = "I've stopped sending fare updates. Tell me if you want them back."


def outcomes(asked):
    """What the Host says now about messages that Kami has started. Earlier lists are in the history too."""
    text = told(asked)
    at = text.rfind(START_OF_LIST := "announcing or revising an inference: ")
    assert at >= 0, "the background Agent is not told what happened to its messages"
    return [row for row in json.JSONDecoder().raw_decode(text, at + len(START_OF_LIST))[0] or [] if row["kind"] == "schedule"]


def does(host, chat, what):
    """What the owner does with the last message in the chat, as their device reports it."""
    if what == "replies":
        host.say(chat, "Thanks, a good price.")
    elif what:
        events = host.call("GET", f"/v1/sessions/{chat}/transcript?limit=100")["events"]
        shown = [e["data"]["message"] for e in events if e["type"] == "assistant/message"][-1]
        assert "Lisbon costs 90 euros." in json.dumps(shown)
        path = f"/v1/sessions/{chat}/messages/{shown['id']}"
        if what == "reacts":
            host.call("PUT", f"{path}/reaction", {"emoji": "👍"})
        else:
            host.call("PUT", f"{path}/outcome", {"outcome": what})


@pytest.mark.parametrize("did, happened", [
    ([None] * 3, ["ignored"] * 3),
    ([None] * 2, ["ignored"] * 2),
    (["replies", None, None], ["answered", "ignored", "ignored"]),
    (["dismissed"] * 3, ["dismissed"] * 3),
    (["opened"] * 3, ["opened"] * 3),
    (["reacts", "dismissed", None], ["answered", "dismissed", "ignored"]),
])
def test_three_ignored_or_dismissed_messages_of_a_kind_become_one_rule(host, model, did, happened):
    sent = len(did)
    learned = sum(each in ("ignored", "dismissed") for each in happened) == 3
    seen = []

    def chat(asked):
        if asked.said == "Send me fare updates":
            return "Done." if asked.results else Call("schedule_create", {
                "title": "Fares", "prompt": "Send the fare update", "target": "this_session", "rrule": f"DTSTART:20310305T080000Z\nRRULE:FREQ=DAILY;COUNT={sent}"})
        if "Send the fare update" in asked.said or asked.said == "Any news?":
            return "Nothing about fares." if "NO-FARES" in told(asked) else "Lisbon costs 90 euros."

    def background(asked):
        if asked.results:
            return "Nothing."
        rows = outcomes(asked)
        seen.append([row.get("outcome") for row in rows])
        again = Call("background_progress", {"operation": "create", "at": (host.now + timedelta(days=2)).isoformat(), "purpose": "Look again"})
        ignored = {row["messageId"]: row for row in rows if row.get("outcome") in ("ignored", "dismissed")}
        if len(ignored) < 3 or "NO-FARES" in told(asked) or NEWS in json.dumps(asked.body, ensure_ascii=False):
            return again
        sources = ", ".join(f"{s['sessionId']}#{s['seq']}" for row in ignored.values() for s in row["sources"])
        return [again, rule("me", f"NO-FARES, inferred from {sources}."), Call("message_owner", {"text": NEWS, "important": True, "chance": 0.9, "reason": "They asked for it"})]

    model.chat, model.background = chat, background
    chat_id = host.new_chat()
    host.say(chat_id, "Send me fare updates")
    for what in did:
        host.move(days=1)
        does(host, chat_id, what)
    host.background(True)
    host.idle()
    # What the owner did is known at once. Two days after a message, and not before, nothing has become of it.
    assert seen[0] == [then if what or sent - 1 - n >= 2 else None for n, (what, then) in enumerate(zip(did, happened))]
    host.move(days=9)
    assert seen[-1] == happened

    saved = notes(host)["me/preferences.md"]
    assert ("NO-FARES" in saved) == learned
    if learned:
        assert saved.count("NO-FARES") == 1 and saved.count(f"{chat_id}#") == 3
    agent = host.requests(purpose="background")[-1]["chat"]
    announced = [e for e in host.journal(agent) if e["type"] == "tool/call" and e["data"]["name"] == "message_owner"]
    assert len(announced) == learned
    assert any(NEWS in json.dumps(r["body"], ensure_ascii=False) for r in host.requests(purpose="chat", chat=host.main)) == learned
    assert host.say(host.new_chat(), "Any news?") == ("Nothing about fares." if learned else "Lisbon costs 90 euros.")

    if learned:  # The owner takes the rule out where they see it, and it stays out.
        page = "/v1/memory/notes?path=me/preferences.md"
        shown = host.call("GET", page)
        assert "NO-FARES" in shown["text"]
        host.call("PUT", page, {"text": "", "description": shown["description"], "revision": shown["revision"]})
        assert host.say(host.new_chat(), "Any news?") == "Lisbon costs 90 euros."


# ---- a draft that is corrected twice

@pytest.mark.parametrize("corrections, learned", [
    (["Shorter please", "Shorter please"], True), (["Shorter please"], False), (["Shorter please", "Warmer please"], False)])
def test_the_same_correction_twice_becomes_a_preference(host, model, corrections, learned):
    def chat(asked):
        if asked.said in corrections and not asked.results and list(asked._texts("user")).count(asked.said) == 2:
            return rule("me", "SHORT-NOTES, inferred.")
        return "Hi Ada." if "SHORT-NOTES" in told(asked) or asked.said in corrections else "Dear Ada, it is with great pleasure that I write."

    model.chat = chat
    first = host.new_chat()
    for each in corrections:
        host.say(first, "Draft a note to Ada")
        assert host.say(first, each) == "Hi Ada."
    guided(host, first, "The same correction to a draft twice")
    host.move(days=1)
    assert host.say(host.new_chat(), "Draft a note to Ada") == ("Hi Ada." if learned else "Dear Ada, it is with great pleasure that I write.")
    assert ("SHORT-NOTES" in notes(host)["me/preferences.md"]) == learned


# ---- thumbs on a post

@pytest.mark.parametrize("thumb", ["down", ""])
def test_a_thumb_stays_a_rating(host, model, thumb):
    def background(asked):
        if asked.results:
            return "Nothing."
        again = Call("background_progress", {"operation": "create", "at": (host.now + timedelta(days=2)).isoformat(), "purpose": "Look again"})
        return again if "NIGHT-TRAINS" in told(asked) else [again, Call("feed", {"operation": "post", "title": "NIGHT-TRAINS", "body": "They run again."})]

    model.background = background
    host.background(True)
    host.idle()
    post, = host.call("GET", "/v1/board")["feed"]
    before = notes(host)
    if thumb:
        host.call("PATCH", f"/v1/board/feed/{post['id']}", {"feedback": thumb})
    host.move(days=3)
    assert host.call("GET", "/v1/board")["feed"][0].get("feedback", "") == thumb
    last = host.requests(purpose="background")[-1]
    texts = " ".join(p["text"] for i in last["body"]["input"] for p in i.get("content") or [] if "text" in p)
    assert "NIGHT-TRAINS" in texts and ('"feedback":"down"' in texts) == bool(thumb)
    assert notes(host) == before
