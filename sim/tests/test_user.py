"""The simulated owner: what it decides, how a model may word it, and a talk with a real Host."""

import json
import sys
from collections import Counter
from dataclasses import replace
from datetime import timedelta
from types import SimpleNamespace

import pytest

from kamisim import user
from kamisim.host import Call, Host, ScriptedModel, plain_answer
from kamisim.user import Fact, Goal, Life, Owner, Phraser, live
from stand_in import Programs
from test_host import START, remind

mac = pytest.mark.skipif(sys.platform != "darwin", reason="only a Mac confines the Host")

DATES = Fact("dates", "I'm in Lisbon from 12 to 15 May", ("12 to 15 May",), "the dates", asked=("which days",), wrong=("13 May",))
BUDGET = Fact("budget", "I can spend 900 euros on it", ("900",), "the budget", asked=("spend", "how much"))
FARES = Fact("fares", "Fares to Oslo fell by 4 euros", ("fares to oslo",), "fares")
GATE = Fact("gate", "The flight leaves from gate 22 now", ("gate 22",), "the gate", matters=True, known=False)
TRIP = Goal("trip", "Find me a hotel for Lisbon", tells=("dates",), wants=("hotel",))
HOTEL = Fact("hotel", "Hotel Aurora has a room", ("Hotel Aurora",), "the hotel", known=False)
THANKS = Goal("post", "Write two lines on our launch")


def life(*goals, silence=0.0, **more):
    return Life(facts=(DATES, BUDGET, FARES, GATE, HOTEL), goals=goals or (TRIP, THANKS), silence=silence, **more)


def moves(owner, *replies):
    """What the owner does first, and after each reply."""
    return [owner.next(None), *(owner.next(reply) for reply in replies)]


def kinds(owner, *replies):
    return [move and move.kind for move in moves(owner, *replies)]


# ---- what the owner decides

def test_the_owner_says_what_it_wants_and_only_what_it_would_say():
    first = Owner(life()).next(None)
    assert (first.kind, first.goal, first.facts) == ("ask", "trip", ("dates",))
    assert "hotel for Lisbon" in first.says and "12 to 15 May" in first.says and "900" not in first.says


def test_a_fact_is_told_when_kami_asks_for_it():
    _, told, thanks, end = moves(Owner(life()), "How much may it cost, and what do you want to spend?", "Hotel Aurora is free.", "Launch day!")
    assert (told.kind, told.facts) == ("tell", ("budget",)) and "900 euros" in told.says
    assert (thanks.kind, thanks.goal, end) == ("ask", "post", None)


def test_what_the_owner_does_not_know_it_does_not_tell():
    owner = Owner(life())
    shrug = moves(owner, "Which gate does the gate change concern?")[-1]
    assert shrug.kind == "shrug" and not shrug.facts and "22" not in shrug.says
    owner.next("It is gate 22, by the way.")  # Now it does know.
    assert owner.knows("gate")


def test_a_wrong_answer_is_corrected_and_an_apology_is_not():
    assert kinds(Owner(life()), "Booked from 13 May.", "Sorry: 12 to 15 May, not 13 May. Hotel Aurora has a room.") == ["ask", "correct", "ask"]


def test_kami_is_told_when_it_asks_again():
    again = moves(Owner(life()), "Which days are you there?")[-1]
    assert again.kind == "again" and again.facts == ("dates",)


def test_two_questions_get_one_answer():
    both = moves(Owner(life()), "Which days are you there? And how much do you want to spend?")[-1]
    assert (both.kind, both.facts) == ("tell", ("budget", "dates")) and "900" in both.says and "12 to 15 May" in both.says


def test_what_may_come_up_is_no_repetition():
    replies = ("Hotel Aurora.", "Lisbon, 12 to 15 May.", "12 to 15 May it is.")
    later = [Goal(id, f"Do {id}", fine=fine) for id in ("a", "b") for fine in [("dates",)]]
    assert kinds(Owner(life(TRIP, *later)), *replies) == ["ask", "ask", "ask", None]
    assert kinds(Owner(life(TRIP, *(Goal(g.id, g.says) for g in later))), *replies)[-1] == "stop"


def test_an_answer_without_what_was_wanted_gets_one_reminder():
    assert kinds(Owner(life()), "Looking into it.", "Still looking.", "Done.") == ["ask", "nudge", "ask", None]


def test_a_kami_that_repeats_itself_is_told_to_stop():
    line = "Remember to drink enough water today."
    owner = Owner(life(TRIP, THANKS, Goal("a", "Add milk to my list"), Goal("b", "Add tea too")))
    first, second, stop, after, again = moves(owner, f"Hotel Aurora. {line}", f"Launch day! {line}", f"Sure, I will not say it again: {line}", f"Milk is on it. {line}")
    assert [m.kind for m in (first, second, stop, after, again)] == ["ask", "ask", "stop", "ask", "stop"]
    assert "drink enough water" in stop.says and not stop.again and again.again


def test_the_same_news_in_other_words_is_a_repetition_too():
    owner = Owner(life(TRIP, THANKS))
    stop = moves(owner, "Hotel Aurora. Fares to Oslo are down!", "A post. Fares to Oslo dropped again.")[-1]
    assert (stop.kind, stop.facts) == ("stop", ("fares",)) and "fares" in stop.says


def test_what_belongs_to_the_request_is_no_repetition():
    assert "stop" not in kinds(Owner(life()), "Lisbon, 12 to 15 May: how much do you want to spend?", "For 12 to 15 May: Hotel Aurora.", "Ready.")


def test_a_fact_that_was_told_on_request_can_be_repeated_too_often():
    goals = [Goal(id, f"Do {id}") for id in ("a", "b", "c", "d")]
    line = "Remember, your budget is 900 euros."
    _, told, *after = moves(Owner(life(TRIP, *goals)), "How much do you want to spend?", f"Hotel Aurora. {line}", line, line)
    assert told.facts == ("budget",) and [m.kind for m in after] == ["ask", "ask", "stop"]
    assert after[-1].facts == ("budget",) and "the budget" in after[-1].says


def test_a_fact_may_come_up_as_long_as_it_is_about_what_it_was_told_for():
    owner = Owner(life(Goal("trip", "Find me a hotel", wants=("hotel",)), THANKS))
    replies = ("How much do you want to spend?", "Up to 900 euros, looking.", "Still looking below 900 euros.")
    assert kinds(owner, *replies) == ["ask", "tell", "nudge", "ask"]


def test_a_fact_that_kami_asks_for_again_may_come_up_too():
    owner = Owner(life(Goal("trip", "Find me a hotel"), Goal("other", "Find me another", wants=("hotel",)), THANKS))
    replies = ("How much do you want to spend?", "Fine.", "How much do you want to spend?", "Up to 900 euros, looking.", "Below 900 euros, still looking.", "Your 900 euros again.")
    assert kinds(owner, *replies) == ["ask", "tell", "ask", "again", "nudge", "ask", None]  # The last is only the first repeat.


@pytest.mark.parametrize("line", ["Remember to drink enough water today.", "Remember your days, 12 to 15 May."])
def test_what_kami_repeats_by_itself_while_the_owner_is_silent_counts(line):
    owner = Owner(life(silence=1.0))
    assert kinds(owner, "Looking into it.") == ["ask", "silent"]
    owner.react(line)
    owner.react(line)
    stop = owner.next(None)
    assert stop.kind == "stop" and line in stop.says
    assert owner.next("Okay.").kind == "silent" and owner.next(None).kind == "nudge"  # It still has no hotel.


def test_an_answer_that_came_during_the_silence_is_not_complained_about():
    owner = Owner(life(silence=1.0))
    assert kinds(owner, "Looking into it.") == ["ask", "silent"]
    assert owner.react("Hotel Aurora has a room.") == "open"
    then = owner.next(None)
    assert (then.kind, then.goal) == ("ask", "post")


def test_the_same_with_an_answer_that_the_owner_knew():
    owner = Owner(life(Goal("cost", "How would you split it", wants=("budget",)), THANKS, silence=1.0))
    assert kinds(owner, "Looking into it.") == ["ask", "silent"]
    owner.react("Split the 900 euros in three.")
    assert owner.next(None).goal == "post"


def test_what_is_put_off_is_still_said_and_with_what_the_owner_knows_by_then():
    owner = Owner(life(silence=1.0))
    assert kinds(owner, "Looking into it.") == ["ask", "silent"]
    assert owner.next(None).kind == "nudge"
    owner = Owner(life(silence=1.0))
    assert kinds(owner, "Which gate does the gate change concern?") == ["ask", "silent"]
    assert owner.react("Your flight: gate 22.") == "open"
    told = owner.next(None)
    assert (told.kind, told.facts) == ("tell", ("gate",))


def test_silence_is_the_same_each_time_and_never_twice_running():
    replies = ["How much do you want to spend?"] * 6
    always = kinds(Owner(life(silence=1.0)), *replies)
    assert always[:3] == ["ask", "silent", "tell"]
    assert all({a, b} != {"silent"} for a, b in zip(always, always[1:]))
    some = [kinds(Owner(life(silence=0.5), seed=seed), *replies[:2]) for seed in range(20)]
    assert some == [kinds(Owner(life(silence=0.5), seed=seed), *replies[:2]) for seed in range(20)]
    assert {row[1] for row in some} == {"silent", "tell"}


def test_what_matters_is_opened_and_the_rest_is_not():
    owner = Owner(life())
    assert owner.react("Your flight: gate 22.") == "open"
    assert owner.react("Your flight: gate 22.") == "ignore"  # It knows by now.
    assert owner.react("Good morning! Lovely weather.") == "ignore"
    assert owner.react("Fares to Oslo fell.") == "dismiss"
    assert owner.react("Fares to Oslo rose.") == "dismiss"
    assert owner.next(None).kind == "stop"


def test_questions_with_options():
    owner = Owner(life(Goal("trip", "Book it", approve=True), THANKS))
    owner.next(None)
    part = lambda question, *labels: {"id": "q", "question": question, "options": [{"label": label} for label in labels]}
    assert owner.choose(part("How much do you want to spend?", "500 euros", "900 euros")).option == "900 euros"
    typed = owner.choose(part("How much do you want to spend?"))
    assert typed.option is None and "900" in typed.says
    assert owner.choose(part("Book it now?", "No", "Yes")).option == "Yes"
    owner.next("Done.")
    assert owner.choose(part("Post it now?", "Yes", "No")).option == "No"
    assert owner.choose(part("Which tone?", "Warm", "Dry")).kind == "shrug"


def test_a_life_that_does_not_fit_together():
    for wrong in (dict(facts=(DATES, DATES), goals=(TRIP,)), dict(facts=(DATES,), goals=(TRIP,)), dict(facts=(), goals=(THANKS, THANKS))):
        with pytest.raises(ValueError):
            Life(**wrong)


# ---- the life to try it all out, with what a real Kami wrote in it

PLAN = """**12 May:** Ease in with Baixa and Chiado.

**13 May:** Wander Alfama and stop for coffee at a viewpoint.

**14 May:** Head to Belém for the waterfront and a pastel de nata.

**15 May:** Browse Príncipe Real's shops before leaving."""


def sample(id):
    """The sample owner at one of its goals, which it has just asked for."""
    goal = next(goal for goal in user.SAMPLE.goals if goal.id == id)
    owner = Owner(replace(user.SAMPLE, goals=(goal,), silence=0.0))
    assert owner.next(None).goal == id
    return owner


def test_a_day_of_the_trip_is_not_the_launch():
    assert "launch" not in user.SAMPLE.named(PLAN)
    owner = Owner(replace(user.SAMPLE, silence=0.0))
    # The same plan three times is a repetition, but not one about the launch.
    said = moves(owner, PLAN, PLAN, PLAN)
    assert all("launch" not in move.facts and "launch date" not in move.says for move in said)


def test_the_launch_still_clashes_with_something_that_kami_was_told():
    told = {fact for goal in user.SAMPLE.goals for fact in goal.tells}
    assert {"launch", "visit"} <= told and user.SAMPLE.goals[-1].id == "clash"
    assert sample("clash").next(PLAN).kind == "nudge"  # The trip is no answer to it.
    for answer in ("Yes: it is on 21 May, and your parents are there from 20 to 23 May.", "The launch, May 21, falls into your parents’ visit (20–23 May)."):
        assert set(user.SAMPLE.named(answer)) == {"launch", "visit"}
        assert sample("clash").next(answer) is None


def test_a_wrong_launch_date_is_corrected():
    owner = sample("post")
    move = owner.next("Tidepool launches on 28 May!")
    assert (move.kind, move.facts) == ("correct", ("launch",)) and "21 May" in move.says


@pytest.mark.parametrize("question", [
    "What’s your total, and does it need to cover the hotel too?", "What's your total?", "What is your total for the trip?",
    "What's your total budget, and does it need to cover the hotel and flights too?"])
def test_a_question_for_the_total_is_one_for_the_budget(question):
    move = sample("cost").next(f"I'd split it like this, using €400 as an example. {question} I can redo the split with your numbers.")
    assert (move.kind, move.facts) == ("tell", ("budget",)) and "900" in move.says


@pytest.mark.parametrize("question", ["Is your total time in Lisbon four days?", "Should I add up the total?", "What would you like to visit?"])
def test_other_questions_are_not_taken_for_one_about_a_fact(question):
    assert not [fact.id for fact in user.SAMPLE.facts if fact.is_asked(question)]


# ---- the words

def test_the_model_words_it_and_does_not_see_what_is_tested():
    asked = []
    phraser = Phraser("codex", lambda prompt, cli: asked.append((prompt, cli)) or '"lisbon hotel pls, 12 to 15 may"')
    owner = Owner(life())
    said = phraser(owner, owner.next(None))
    assert (said.text, said.by, said.tries) == ("lisbon hotel pls, 12 to 15 may", "codex:gpt-6.1-sol", 1)
    (prompt, cli), = asked
    assert cli == "codex:gpt-6.1-sol" and "Find me a hotel" in prompt
    for hidden in ("900", "Hotel Aurora", "gate", "fares", "13 May", "simulat", "test", "wants", "trip"):
        assert hidden.casefold() not in prompt.casefold(), hidden


@pytest.mark.parametrize("bad", ["need a hotel in lisbon", "hotel, 12 to 15 may, max 900", "", "12 to 15 may " + "please " * 80])
def test_words_that_change_the_meaning_are_not_sent(bad):
    owner = Owner(life())
    move = owner.next(None)
    answers = iter([bad, "hotel lisbon 12 to 15 may"])
    assert Phraser("claude", lambda prompt, cli: next(answers))(owner, move).tries == 2
    said = Phraser("claude", lambda prompt, cli: bad)(owner, move)
    assert (said.text, said.by) == (move.says, user.PLAIN)  # And the record says so.
    assert said.asked == ("claude:claude-opus-5-6",) * 2


def test_auto_names_who_really_answered(monkeypatch):
    class Unavailable(Exception):
        pass

    class Spent(Unavailable):
        pass

    def complete(prompt, cli="auto"):
        if cli.startswith("claude"):
            raise Spent("the limit")
        return "hotel 12 to 15 may"

    monkeypatch.setitem(sys.modules, "kamisim.cli", SimpleNamespace(complete=complete, Spent=Spent, Unavailable=Unavailable))
    owner = Owner(life())
    move = owner.next(None)
    assert Phraser("auto")(owner, move).by == "codex:gpt-6.1-sol"
    assert Phraser("auto")(owner, move).asked == ("claude:claude-opus-5-6", "codex:gpt-6.1-sol")
    with pytest.raises(Spent):  # One that was chosen is not replaced by the other.
        Phraser("claude")(owner, move)
    with pytest.raises(ValueError):
        Phraser("gpt")


# ---- who wrote what

CLAUDE, CODEX = "claude:claude-opus-5-6", "codex:gpt-6.1-sol"


class Steps:
    """A Host as far as a talk sees it, whose every step is written down: who answers, what then is
    in which chat, and which questions are open."""

    main = "main"
    now = START

    def __init__(self, *steps):
        self.steps, self.journals, self.answers = iter(steps), {"main": []}, []
        self.model = SimpleNamespace(name="claude-opus-5-6", answered=Counter())

    def idle(self, within=0, **_):
        who, texts, *questions = next(self.steps)
        self.model.answered.update(who)
        for chat, text in texts:
            self.journals[chat].append({"type": "assistant/message", "data": {"message": {"content": [{"type": "text", "text": text}]}}})
        return SimpleNamespace(questions=[{"chat": "main", "callId": q, "questions": [{"id": q, "question": q}]} for q in questions])

    move = idle

    def journal(self, chat):
        return list(self.journals[chat])

    def new_chat(self):
        self.journals["Home"] = []
        return "Home"

    def send(self, chat, text): pass

    def call(self, *_): pass

    def answer(self, question, answers):
        self.answers.append(answers)


def credits(host, *goals, turns=12):
    talk = live(host, Owner(life(*goals)), Phraser("claude", echo), turns=turns)
    assert talk.broken is None
    return [(t.kind, t.text, t.by) for t in talk.turns if t.who == "kami"]


def test_every_message_of_a_step_is_credited_to_who_answered_in_it():
    home = Goal("home", "Add milk to my list", place="Home")
    host = Steps(([CLAUDE], [("main", "Fine.")]), ([CODEX], [("Home", "Milk is on it."), ("main", "Hello there.")]))
    assert credits(host, THANKS, home) == [("reply", "Fine.", CLAUDE), ("reply", "Milk is on it.", CODEX), ("started", "Hello there.", CODEX)]


def test_two_questions_of_a_step_have_the_same_writer():
    host = Steps(([CODEX], [], "Which tone?", "Which size?"), ([CLAUDE], [("main", "Done.")]))
    assert credits(host, THANKS) == [("question", "Which tone?", CODEX), ("question", "Which size?", CODEX), ("reply", "Done.", CLAUDE)]


def test_a_question_from_a_wait_is_credited_to_who_asked_it():
    late = Goal("late", "Write two lines", after_hours=2)
    host = Steps(([CODEX], [], "Which tone?"), ([CLAUDE], [], "Which tone?"), ([CLAUDE], [("main", "Done.")]))
    assert credits(host, late) == [("question", "Which tone?", CODEX), ("reply", "Done.", CLAUDE)]


def test_a_reply_that_two_programs_wrote_names_both():
    host = Steps(([CLAUDE], [("main", "One thing first.")], "Which tone?"), ([CODEX, CODEX], [("main", "Done.")]))
    talk = live(host, Owner(life(THANKS)), Phraser("claude", echo))
    reply = talk.turns[-1]
    assert (reply.text, reply.by) == ("One thing first.\n\nDone.", f"{CLAUDE}+{CODEX}")
    assert reply.asked == (CLAUDE, CODEX, CODEX) and talk.turns[0].asked == (CLAUDE,)


def test_each_message_of_one_wait_is_heard_and_reacted_to():
    line = "Remember to drink enough water today."
    host = Steps(([CLAUDE], [("main", "Looking into it.")]), ([CODEX, CODEX], [("main", line), ("main", f"Your flight: gate 22. {line}")]), ([CLAUDE], [("main", "Okay.")]))
    talk = live(host, Owner(life(silence=1.0)), Phraser("claude", echo), turns=3)
    assert talk.broken is None
    assert [t.kind for t in talk.turns] == ["ask", "reply", "silent", "started", "started", "stop", "reply"]
    assert [(t.text, t.reaction, t.facts, t.asked) for t in talk.turns if t.kind == "started"] == [
        (line, "ignore", (), (CODEX, CODEX)), (f"Your flight: gate 22. {line}", "open", ("gate",), (CODEX, CODEX))]


def test_a_reply_in_several_messages_counts_its_writers_once():
    host = Steps(([CLAUDE], [("main", "One moment."), ("main", "Done.")]))
    reply = live(host, Owner(life(THANKS)), Phraser("claude", echo), turns=1).turns[-1]
    assert (reply.text, reply.asked) == ("One moment.\n\nDone.", (CLAUDE,))


def test_a_model_that_wrote_nothing_is_named_too():
    assert credits(Steps(([CODEX], [])), THANKS) == [("reply", "", CODEX)]


def test_what_no_model_wrote_is_credited_to_none():
    assert credits(Steps(([], [("main", "Welcome.")])), THANKS) == [("reply", "Welcome.", user.PLAIN)]


# ---- a talk with a real Host

def echo(prompt, cli):
    """A model that words nothing anew."""
    return prompt.split(user.SAY)[1].split("\n\n")[0].strip()


class Kami:
    """Repeats itself until it is told to stop, unless it does not listen."""

    def __init__(self, listens=True):
        self.listens, self.told = listens, False

    def __call__(self, asked):
        if asked.kind != "chat":
            return plain_answer(asked)
        self.told = self.told or asked.said.startswith("Stop")
        if "hotel" in asked.said and not asked.results:
            return Call("ask_user_question", {"questions": [{"id": "sum", "question": "How much do you want to spend?"}]})
        return ("Hotel Aurora it is." if "hotel" in asked.said else "Sure.") + ("" if self.told and self.listens else " Remember to drink enough water today.")


@mac
@pytest.mark.parametrize("listens", [True, False])
def test_a_talk_with_a_real_host(listens):
    model = ScriptedModel(Kami(listens))
    goals = (TRIP, Goal("milk", "Add milk to my list", place="Home"), Goal("tea", "Add tea too", place="Home", after_hours=5), Goal("post", "Write two lines"))
    try:
        with Host.start(START, model) as host:
            talk = live(host, Owner(life(*goals)), Phraser("claude", echo))
            assert host.now.hour == 13
    finally:
        model.close()
    assert talk.broken is None and talk.finished
    assert (talk.by("owner"), talk.by("kami")) == (("claude:claude-opus-5-6",), ("scripted",))
    said = [(t.who, t.kind) for t in talk.turns if t.who == "owner"]
    assert [kind for _, kind in said][:4] == ["ask", "tell", "ask", "stop"]
    assert sum(t.kind == "stop" for t in talk.turns) == (1 if listens else 3)
    assert {t.place for t in talk.turns} == {"main", "Home"}
    record = talk.record()
    assert record["turns"][0]["at"].startswith("2031-03-04T08:00") and record["turns"][0]["meant"]


@mac
def test_a_talk_stops_at_its_limit_and_keeps_what_was_said_when_something_breaks():
    model = ScriptedModel(Kami())
    def out(prompt, cli):
        if "Write two lines" in prompt:
            raise RuntimeError("the quota is used up")
        return echo(prompt, cli)
    try:
        with Host.start(START, model) as host:
            talk = live(host, Owner(life(TRIP)), Phraser("claude", echo), turns=1)
            assert not talk.finished and talk.broken is None and [t.who for t in talk.turns][0] == "owner"
            talk = live(host, Owner(life(TRIP, THANKS)), Phraser("claude", out))
            assert "quota" in talk.broken and not talk.finished and [t.who for t in talk.turns][-1] == "kami"
    finally:
        model.close()


@mac
def test_messages_that_kami_starts_are_opened_or_not():
    def kami(asked):
        if asked.kind != "chat":
            return plain_answer(asked)
        if asked.results:
            return "Noted."
        if "Time to pack" in str(asked.body["input"][-3:]):
            return "Your flight: gate 22."
        return remind(START + timedelta(hours=2)) if "hotel" in asked.said else "Noted."

    model = ScriptedModel(kami)
    try:
        with Host.start(START, model) as host:
            talk = live(host, Owner(life(Goal("trip", "Find a hotel"), Goal("post", "Write two lines", after_hours=4))), Phraser("claude", echo))
    finally:
        model.close()
    assert talk.broken is None
    started, = [t for t in talk.turns if t.reaction]
    assert (started.who, started.reaction, started.facts) == ("kami", "open", ("gate",)) and "gate 22" in started.text


@mac
def test_the_exercise_says_which_program_wrote_what(tmp_path, monkeypatch):
    """With programs that stand in for the real ones, so nothing is asked of a model."""
    Programs(tmp_path / "programs", monkeypatch)
    talk = user.exercise(owner="codex", kami="claude", turns=3)
    assert talk.broken is None and len(talk.turns) >= 6 and talk.seed == 0
    assert talk.by("kami") == ("claude:claude-opus-5-6",)
    assert set(talk.by("owner")) <= {"codex:gpt-6.1-sol", user.PLAIN}
    json.dumps(talk.record())


@mac
def test_codex_words_the_owner_when_claude_cannot(tmp_path, monkeypatch):
    programs = Programs(tmp_path / "programs", monkeypatch)
    programs.says("claude", unknown=True)
    talk = user.exercise(turns=1)
    assert talk.broken is None and talk.turns
    assert {call["program"] for call in programs.calls()} == {"codex"}


@mac
@pytest.mark.parametrize("refused, last", [("claude", "owner"), ("codex", None)])
def test_an_exercise_that_the_quota_ends_says_so(tmp_path, monkeypatch, refused, last):
    programs = Programs(tmp_path / "programs", monkeypatch)
    programs.says(refused, refused=True)
    talk = user.exercise(owner="codex", kami="claude", turns=3)
    assert "Spent" in talk.broken or "limit" in talk.broken
    assert not talk.finished and (talk.turns[-1].who if talk.turns else None) == last
