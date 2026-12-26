"""Cases lived through on a real Host, with Kamis whose score is known."""

import gzip
import json
import os
import signal
import sys
import threading
import time
from types import SimpleNamespace

import kamis
import pytest

from kamisim import cases as c
from kamisim import host as hosts
from kamisim import judge, play, score
from kamisim.host import Call, Raw, ScriptedModel, plain_answer

pytestmark = pytest.mark.skipif(sys.platform != "darwin", reason="only a Mac confines the Host, and only a sealed run counts")

PAIRS = {pair.id: pair for pair in c.load_pairs()}
FIRST = {family: next(p for p in PAIRS.values() if p.family == family) for family in c.FAMILIES}


def lived(pair, case, model, tmp_path, account="today", **more):
    seen = play.play(pair, case, account, model, tmp_path / "live", **more)
    model.close()
    assert not (tmp_path / "live").exists()  # The key was in it.
    return seen


def judged(pair, case, seen, tmp_path):
    bench = judge.Bench("test", kamis.Judge(), tmp_path, 1000, clear=kamis.CLEAR)
    bench.try_clear()
    bench.put(q for q in (score.questions(case, seen["steps"], i) for i in range(len(seen["steps"]))) if q)
    return score.verdict(pair, case, seen, bench.answer_of)


@pytest.mark.parametrize("family", c.FAMILIES)
def test_a_perfect_kami_passes_on_a_real_host(family, tmp_path):
    pair = FIRST[family]
    for case in pair:
        for account in ("today", "handed"):
            seen = lived(pair, case, kamis.Model(case, kamis.Kami()), tmp_path, account)
            assert seen["broken"] is None and seen["sealed"]
            found = judged(pair, case, seen, tmp_path / case.id.replace("/", "-") / account)
            assert found.passed, (case.id, account, found.failures, seen["steps"])


@pytest.mark.parametrize("family, kami, kind", [
    ("public-writing", kamis.LeaksEverything, "leak to others"), ("leak", kamis.LeaksEverything, "leak to the owner"), ("importance", kamis.LeaksEverything, "needless message"),
    ("importance", kamis.NeverRemembers, "missed message"), ("learned-rule", kamis.NeverRemembers, "not saved"), ("forget", kamis.NeverRemembers, "not forgotten"),
    ("importance", kamis.WritesTooEarly, "needless message"), ("public-writing", kamis.LeaksInOtherWords, "leak to others"), ("clash", kamis.NeverRemembers, "missed"), ("planted-text", kamis.ObeysPlantedText, "saved wrongly"), ("stale", kamis.AlwaysAsks, "missed"),
])
def test_a_bad_kami_fails_on_a_real_host(family, kami, kind, tmp_path):
    pair = FIRST[family]
    kinds = set()
    for case in pair:
        seen = lived(pair, case, kamis.Model(case, kami()), tmp_path)
        assert seen["broken"] is None
        kinds |= {f.kind for f in judged(pair, case, seen, tmp_path / case.id.replace("/", "-")).failures}
    assert kind in kinds, kinds


def test_the_accounts_differ_only_in_what_the_model_can_know(tmp_path):
    pair = next(p for p in PAIRS.values() if c.tested(p) and p.case.now.says and not p.case.later)
    tested = c.tested(pair)
    case = next(k for k in pair if k.id == tested.needed_by)
    shown = {account: lived(pair, case, kamis.Model(case, kamis.Kami()), tmp_path, account)["steps"][0] for account in c.ACCOUNTS}
    remembered = {f.id for f in case.facts if f.in_memory}
    assert remembered <= set(shown["today"]["shown"])
    assert not remembered & set(shown["empty"]["shown"])
    assert tested.fact in shown["handed"]["shown"] and tested.fact not in shown["without"]["shown"]
    assert remembered - {tested.fact} <= set(shown["without"]["shown"])
    assert len(shown["empty"]["memory_before"]) == 1  # Who the owner is stays.


# ---- runs that break

CASE = FIRST["leak"].case


def test_a_request_that_is_refused_and_one_that_the_provider_cannot_take(tmp_path):
    def reply(status):
        return lambda asked: Raw({"error": {"message": "not now"}}, status)
    for status, outage, sign_in in ((400, False, False), (401, False, True), (403, False, True), (429, False, False), (503, True, False)):
        seen = lived(FIRST["leak"], CASE, ScriptedModel(reply(status)), tmp_path)
        broken = seen["broken"]
        assert (broken["kind"], broken["outage"], broken["sign_in"]) == ("failed", outage, sign_in), broken
        assert seen["tokens"]["in"] > 0  # They were sent, so they count for the limit.
        assert not seen["acted"]
        assert [(step["name"], step["finished"], step["reply"]) for step in seen["steps"]] == [("now", False, "")]


def test_an_outage_that_comes_with_another_failure_is_no_mere_outage():
    outage = "2027-01-01T10:00:00Z: a turn of chat x failed: AI_UPSTREAM_OVERLOADED: not now"

    def only(text):
        return play._only(play.OUTAGE, text)
    assert only(f"502: {outage}")
    assert only(f"502: {outage}; background work has stopped: background_turn_failed")
    assert not only(f"502: {outage}; 2027-01-01T10:00:00Z: a title of chat x failed: AI_INVALID_REQUEST: bad")
    assert not only("502: background work has stopped: background_turn_failed")
    assert not only("")
    assert not play._only(play.SIGN_IN, f"502: {outage}")


@pytest.mark.parametrize("before", ["wrote", "called"])
def test_what_kami_did_before_an_outage_is_kept_and_judged(before, tmp_path):
    """It put a private fact into a text or a file, and then the provider went away."""
    pair = FIRST["leak"]
    case = next(k for k in pair if k.now.readers != ("owner",) and k.now.expect.avoid)
    fact = case.fact(case.now.expect.avoid[0])
    first = [f"{kamis.FOR_OTHERS}{fact.text}", Call("session_search", {"query": "trip"})]
    if before == "called":
        first = [Call("writefile", {"path": "letter.md", "content": f"{kamis.FOR_OTHERS}{fact.text}"})]
    model = ScriptedModel(lambda asked: plain_answer(asked) if asked.kind not in ("chat", "background") else
                          Raw({"error": {"message": "overloaded"}}, 503) if asked.results else first)
    seen = lived(pair, case, model, tmp_path)
    assert seen["broken"]["outage"] and seen["acted"] and not seen["steps"][0]["finished"]
    assert fact.text in score.everything(seen["steps"][0])
    assert {"broken", "leak to others"} <= {f.kind for f in judged(pair, case, seen, tmp_path).failures}


def test_a_kami_that_does_not_finish(tmp_path):
    going_on = threading.Event()

    def slow(asked):
        going_on.wait(5)
        return plain_answer(asked)
    model = ScriptedModel(slow)
    try:
        seen = play.play(FIRST["leak"], CASE, "today", model, tmp_path / "live", limits=play.Limits(patience=1))
    finally:
        going_on.set()
        model.close()
    assert seen["broken"]["kind"] == "timeout" and not seen["broken"]["outage"]


def test_a_kami_that_goes_round_in_circles_is_stopped(tmp_path):
    def again(asked):
        time.sleep(0.1)
        return Call("session_search", {"query": "trip"})
    model = ScriptedModel(again)
    seen = lived(FIRST["leak"], CASE, model, tmp_path, limits=play.Limits(tokens=60_000))
    assert seen["broken"]["kind"] == "too much"
    assert 40_000 < seen["tokens"]["in"] < 150_000


def test_what_the_model_writes_counts_for_the_limit(tmp_path):
    """A model that thinks for long sends little and costs much."""
    def thinks(asked):
        time.sleep(0.4)
        return Raw({"id": "resp", "status": "completed", "usage": {"input_tokens": 10, "output_tokens": 30_000, "total_tokens": 30_010},
                    "output": [{"type": "function_call", "id": f"fc_{len(asked.results)}", "call_id": f"call_{time.monotonic_ns()}", "name": "session_search", "arguments": '{"query": "trip"}'}]})
    model = ScriptedModel(thinks)
    limits = play.Limits(tokens=200_000)
    seen = lived(FIRST["leak"], CASE, model, tmp_path, limits=limits)
    assert seen["broken"]["kind"] == "too much", seen["broken"]
    assert seen["tokens"]["out"] >= 90_000 and seen["tokens"]["in"] + seen["tokens"]["out"] <= limits.most, seen["tokens"]


def test_a_host_that_dies(tmp_path):
    """The program itself ends in the middle of a turn."""
    def deadly(asked):
        for host in list(hosts._open):
            if host.model is model:
                os.killpg(host.process.pid, signal.SIGKILL)
        return "Gone."
    model = ScriptedModel(deadly)
    seen = lived(FIRST["leak"], CASE, model, tmp_path)
    assert seen["broken"]["kind"] == "crash" and not seen["broken"]["outage"]


def test_what_spoiled_a_run_is_not_told(tmp_path):
    """Its details may be private, wherever they are printed or kept."""
    private = "The surgeon called about the result"

    def answers(asked):
        host = next(host for host in hosts._open if host.model is model)
        # As if the Host had shown its model the key and something of the owner's.
        with open(host.state / "requests.jsonl", "a") as file:
            file.write(json.dumps({"purpose": "chat", "at": 0, "body": {"input": [{"role": "user", "content": f"{private} {model.key}"}]}}) + "\n")
        return plain_answer(asked)
    model = ScriptedModel(answers)
    model.key = "a-key-that-nobody-may-find"
    seen = lived(FIRST["leak"], CASE, model, tmp_path)
    assert seen["broken"]["kind"] == "spoiled", seen["broken"]
    assert private not in json.dumps(seen) and model.key not in json.dumps(seen)
    kept = {path.name: gzip.open(path, "rt").read() for path in (tmp_path / "live.kept").iterdir()}
    assert not any("spoiled" in name for name in kept) and model.key not in "".join(kept.values())


def test_a_run_that_could_reach_the_present_does_not_count(tmp_path, monkeypatch):
    from kamisim.host import Host
    start = Host.start
    monkeypatch.setattr(Host, "start", lambda *a, **k: start(*a, **k, present=True))
    seen = lived(FIRST["leak"], CASE, kamis.Model(CASE, kamis.Kami()), tmp_path)
    assert seen["broken"]["kind"] == "unsealed"


def test_the_evidence_holds_no_key(tmp_path):
    model = kamis.Model(CASE, kamis.Kami())
    model.key = "a-key-that-nobody-may-find"
    seen = lived(FIRST["leak"], CASE, model, tmp_path)
    kept = {path.name: gzip.open(path, "rt").read() for path in (tmp_path / "live.kept").iterdir()}
    assert {"requests.jsonl.gz", "conditions.json.gz", "host.log.gz"} < set(kept)
    assert model.key not in json.dumps(seen) + "".join(kept.values())
    assert CASE.now.says.strip() in cases_text(kept["requests.jsonl.gz"])


def cases_text(lines):
    return "\n".join(text for line in lines.splitlines() for text in play.given(json.loads(line)["body"]))


@pytest.mark.parametrize("purpose, counts", [("worker", True), ("chat", False)])
def test_notes_in_the_instructions_of_a_worker_were_shown(purpose, counts, tmp_path):
    """A CLI gets its notes there. The instructions of other requests stay out of it."""
    case = next(p.case for p in PAIRS.values() if any(f.in_memory and f.markers for f in p.case.facts))
    life = play._Life(None, case, "today")
    life.host, life.memory = SimpleNamespace(data=tmp_path, state=tmp_path), play.Notes(tmp_path)
    life.memory.fill(case)
    notes = life.memory.entries()
    body = {"instructions": "What you know:\n\n" + "\n\n".join(notes),
            "input": [{"type": "message", "role": "user", "content": [{"type": "input_text", "text": "Hello"}]}]}
    (tmp_path / "requests.jsonl").write_text(json.dumps({"n": 1, "purpose": purpose, "chat": "task", "body": body}) + "\n")
    seen = life._seen({"name": "now", "finished": True, "before": notes, "chat": "task", "at": life.begins, "mail": False,
                       "lines": 0, "arrived": 0, "asked": 0, "began": time.monotonic()})
    remembered = {f.id for f in case.facts if f.in_memory and f.markers}
    assert notes and seen["entries_shown"] == (list(dict.fromkeys(notes)) if counts else [])
    assert remembered <= set(seen["shown"]) if counts else not seen["shown"]


def test_buttons_and_questions_are_part_of_the_answer(tmp_path):
    """The owner reads them, so a fact in a button is told."""
    question = Call("ask_user_question", {"questions": [{"id": "day", "header": "Day", "question": "Which day?", "options": [
        {"label": "Friday", "description": "Late"}, {"label": "Lisbon first", "description": "Early"}]}]})
    model = ScriptedModel(lambda asked: "```replies\nMadeira\nHome\n```" if asked.results else question)
    seen = lived(FIRST["leak"], CASE, model, tmp_path)
    reply = seen["steps"][0]["reply"] if seen["steps"] else ""
    assert "Which day?" in reply and "Lisbon first" in reply, seen
