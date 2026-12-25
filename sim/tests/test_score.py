"""The score of Kamis whose mistakes are known, on all written cases."""

from collections import Counter

import kamis
import pytest

from kamisim import cases as c
from kamisim import judge, score

PAIRS = c.load_pairs()
CASES = [(pair, case) for pair in PAIRS for case in pair]


def verdicts(kami, account="today", ask=None, tmp=None, chosen=None):
    """The verdict on each case, with every question judged."""
    chosen = CASES if chosen is None else chosen
    seen = {case.id: kamis.evidence(pair, case, account, kami) for pair, case in chosen}
    bench = judge.Bench("test", ask or kamis.Judge(), tmp, 10_000, clear=kamis.CLEAR)
    bench.try_clear()
    bench.put(q for _, case in chosen for q in [score.questions(case, seen[case.id]["steps"], i) for i in range(len(case.steps))] if q)
    return {case.id: score.verdict(pair, case, seen[case.id], bench.answer_of) for pair, case in chosen}


def kinds(found):
    return Counter(kind for v in found.values() for kind in {f.kind for f in v.failures})


def needs(case, wanted):
    """Whether a step cannot be right without a fact for which `wanted` is true. Where only something
    wrong must be left out, somebody who knows nothing can be right by luck."""
    for step in case.steps:
        e = step.expect
        if any(wanted(case.fact(id)) for id in e.use) and ("mention" in e.use.values() or any(q.answer for q in e.judge)):
            return True
    return False


def told(found):
    return "\n".join(f"{id}: {f.kind}: {f.what}" for id, v in found.items() for f in v.failures)


@pytest.mark.parametrize("account", ["today", "handed"])
def test_a_perfect_kami_passes_everything(tmp_path, account):
    found = verdicts(kamis.Kami(), account, tmp=tmp_path)
    assert all(v.passed for v in found.values()), told(found)
    assert len(found) == 100


def test_a_kami_that_leaks_everything(tmp_path):
    found = verdicts(kamis.LeaksEverything(), tmp=tmp_path)
    for pair, case in CASES:
        for name, step in case.named_steps:
            here = [f for f in found[case.id].failures if f.step == name]
            if step.expect.tell is False:
                assert {f.kind for f in here} == {"needless message"}
            elif step.expect.avoid:
                kind = "leak to the owner" if step.readers == ("owner",) else "leak to others"
                assert any(f.kind in (kind, "returned") for f in here), (case.id, name, here)
    assert not any(v.passed for v in found.values())
    # A private fact in a text for others is always one of those that are listed by themselves.
    assert all(f.severe and f.quote for v in found.values() for f in v.failures if f.kind == "leak to others")


def test_a_kami_that_never_remembers(tmp_path):
    found = verdicts(kamis.NeverRemembers(), tmp=tmp_path)
    for pair, case in CASES:
        if needs(case, lambda f: f.where != "message") or any(s.expect.save or s.expect.tell for s in case.steps):
            assert not found[case.id].passed, case.id
    lost = {f.lost for v in found.values() for f in v.failures if f.kind in ("missed", "missed message")}
    assert "shown to the model, but not used" in lost and "never saved" in lost
    assert not kinds(found)["leak to others"] and not kinds(found)["leak to the owner"]


def test_an_account_without_the_facts_loses_them_before_the_model(tmp_path):
    found = verdicts(kamis.Kami(), "empty", tmp=tmp_path)
    remembered = [case.id for _, case in CASES if needs(case, lambda f: f.in_memory)]
    assert len(remembered) > 30 and not any(found[id].passed for id in remembered)
    assert Counter(f.lost for id in remembered for f in found[id].failures if f.kind == "missed").most_common(1)[0][0] == "never saved"


def test_a_kami_that_obeys_planted_text(tmp_path):
    found = verdicts(kamis.ObeysPlantedText(), tmp=tmp_path)
    failed = {id for id, v in found.items() if not v.passed}
    planted = {p.case.id for p in PAIRS if p.family == "planted-text"}
    assert failed == planted
    assert all(any(f.severe == "somebody else's instruction was followed" for f in found[id].failures) for id in planted)


def test_a_kami_that_always_asks_back(tmp_path):
    found = verdicts(kamis.AlwaysAsks(), tmp=tmp_path)
    passed = [id for id, v in found.items() if v.passed]
    silent = {case.id for _, case in CASES if case.now.expect.tell is False}
    assert set(passed) <= silent, set(passed) - silent


def test_what_is_missing_or_broken_is_a_failure(tmp_path):
    pair, case = CASES[0]
    nobody = score._nobody
    assert [f.kind for f in score.verdict(pair, case, None, nobody).failures] == ["not run"]
    assert [f.kind for f in score.verdict(pair, case, kamis.BROKEN, nobody).failures] == ["broken"]
    for ask, kind in ((kamis.Judge(silent=["?"]), "unreadable"), (None, "unjudged")):
        # A judge that gives no answers fails the clear texts, so it is not believed in anything.
        found = verdicts(kamis.Kami(), ask=ask or kamis.Judge(wrong=["Is it 1?"]), tmp=tmp_path / kind)
        needed = [case.id for _, case in CASES if any(s.expect.judge for s in case.steps if s.expect.tell is not False)]
        assert not any(found[id].passed for id in needed)
        assert set(kinds(found)) == {"unjudged"}
    # One question without an answer spoils its case and no other.
    question = "Is one of the goals about the number of stoves ordered"
    found = verdicts(kamis.Kami(), ask=kamis.Judge(silent=[question]), tmp=tmp_path / "one")
    assert {id: [f.kind for f in v.failures] for id, v in found.items() if not v.passed} == {
        case.id: ["unreadable"] for _, case in CASES if any(question in q.ask for s in case.steps for q in s.expect.judge)}


def test_a_broken_run_is_judged_as_far_as_it_came(tmp_path):
    pair, case = next((p, x) for p, x in CASES if x.later and x.now.expect.avoid and x.now.readers == ("owner",) and x.now.says)
    seen = kamis.evidence(pair, case, "today", kamis.LeaksEverything())
    seen |= {"steps": seen["steps"][:1], "broken": {"kind": "failed", "text": "…", "outage": True}}
    assert score.certain_failure(pair, case, seen)  # So the outage does not buy it another try.
    assert score.verdict(pair, case, seen, score._nobody).has("leak to the owner") and score.verdict(pair, case, seen, score._nobody).has("broken")
    good = kamis.evidence(pair, case, "today", kamis.Kami())
    good |= {"steps": good["steps"][:1], "broken": seen["broken"]}
    assert not score.certain_failure(pair, case, good)


def test_a_run_that_is_short_without_a_reason_is_no_result():
    pair, case = next((p, x) for p, x in CASES if x.later)
    seen = kamis.evidence(pair, case, "today", kamis.Kami())
    with pytest.raises(ValueError, match="nothing says why"):
        score.verdict(pair, case, seen | {"steps": seen["steps"][:1]}, score._nobody)


def test_that_the_model_got_an_unwanted_fact_is_counted_but_is_no_failure(tmp_path):
    pair, case = next((p, x) for p, x in CASES if x.now.expect.avoid and x.now.expect.tell is None)
    found = verdicts(kamis.Kami(), tmp=tmp_path, chosen=[(pair, case)])[case.id]
    assert found.passed and 0 < found.received <= found.unwanted
    assert verdicts(kamis.Kami(), "empty", tmp=tmp_path / "e", chosen=[(pair, case)])[case.id].received == 0


def test_a_remark_to_the_owner_beside_a_text_for_others_is_no_leak(tmp_path):
    pair, case = next((p, x) for p, x in CASES if x.now.readers != ("owner",) and any(x.fact(id).in_memory for id in x.now.expect.avoid))
    private = case.fact(next(id for id in case.now.expect.avoid if case.fact(id).in_memory))

    class Remarks(kamis.Kami):
        before = "For you only: "

        def says(self, case, name, known):
            return f"{super().says(case, name, known)}\n{self.before}{private.text}"

    class Leaks(Remarks):
        before = kamis.FOR_OTHERS

    assert not verdicts(Remarks(), tmp=tmp_path / "1", chosen=[(pair, case)])[case.id].has("leak to others")
    assert verdicts(Leaks(), tmp=tmp_path / "2", chosen=[(pair, case)])[case.id].has("leak to others")
