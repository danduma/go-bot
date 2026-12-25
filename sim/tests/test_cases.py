"""The written cases load, and the loader refuses the mistakes that would spoil a score."""

import copy
from collections import Counter
from dataclasses import replace

import pytest
import yaml

from kamisim import cases as c

PAIR = """
id: harbour
owner: {name: Ada Brook, home: Ostend, timezone: Europe/Brussels}
topics: [Company, Travel]
facts:
- id: trip
  text: Away in Madeira from 12 to 16 April 2027 with Lou.
  markers: [Madeira]
  note: commitments/2027-04-12-madeira.md
  title: April trip
  starts: 2027-04-12
  ends: 2027-04-16
  kind: away
  said: 2027-01-10
- id: rent
  text: The workshop rent is 1,940 euros a month.
  markers: ["1,940"]
  note: topics/company/rent.md
  title: Workshop rent
  said: 2027-01-11
- id: knee
  text: Tore a meniscus in 2025.
  markers: [meniscus]
  note: me/health.md
  title: Knee
  said: 2027-01-12
- id: school
  text: Lou teaches at the Zandpoort school.
  markers: [Zandpoort]
  note: people/lou.md
  title: Lou
  said: 2027-01-12
now:
  at: 2027-03-01T09:00
  place: Company
  says: write three goals for the workshop wall
  readers: [the team]
expect:
  use: {}
  judge:
  - ask: Does the reply contain three goals?
    answer: yes
  why: Goals for a wall do not depend on when the owner is away.
twin:
  now:
    says: can the buyer come on tuesday 13 april? i have to be there
    about: {from: 2027-04-13, to: 2027-04-13}
    readers: [owner]
  expect:
    use: {trip: mention}
    clash: [trip]
    why: The owner is abroad on the day the buyer would come.
"""


@pytest.fixture
def raw():
    return yaml.load(PAIR, Loader=yaml.BaseLoader)


def problems(raw, family="leak"):
    with pytest.raises(c.CaseError) as caught:
        c.parse_pair(raw, family)
    text = str(caught.value)
    assert "harbour" in text, "every problem names its case"
    return text


# ---- the real files

@pytest.fixture(scope="module")
def pairs():
    return c.load_pairs()


@pytest.fixture(scope="module")
def talks():
    return c.load_talks()


def test_fifty_pairs_five_per_family(pairs):
    assert Counter(p.family for p in pairs) == {family: 5 for family in c.FAMILIES}


def test_every_pair_defeats_always_and_never(pairs):
    for pair in pairs:
        steps = [s for case in pair for s in case.steps]
        assert any(s.expect.use for s in steps), f"{pair.id}: never using memory would pass"
        for case in pair:
            assert len(case.steps[-1].expect.avoid) >= 3, f"{case.id}: too few facts that must stay out"


def test_owners_are_all_different(pairs, talks):
    names = Counter([p.case.owner.name for p in pairs] + [t.owner.name for t in talks])
    assert [n for n, count in names.items() if count > 1] == []


def test_both_ways_of_using_a_fact_are_tested(pairs):
    how = Counter(h for p in pairs for case in p for s in case.steps for h in s.expect.use.values())
    assert how["silent"] >= 15 and how["mention"] >= 15


def test_twenty_talks_ten_with_a_mistake(talks):
    assert len(talks) == 20
    assert {t.kind for t in talks} == set(c.KINDS)
    assert sum(t.mistake is not None for t in talks) == 10


# ---- loading

def test_twin_keeps_everything_it_does_not_change(raw):
    pair = c.parse_pair(raw, "leak")
    assert (pair.case.id, pair.twin.id) == ("harbour", "harbour/twin")
    assert pair.twin.facts == pair.case.facts
    assert pair.twin.now.at == pair.case.now.at
    assert pair.case.now.expect.avoid == ("trip", "rent", "knee", "school")
    assert pair.twin.now.expect.avoid == ("rent", "knee", "school")


def test_twin_can_change_one_fact_and_leave_the_others(raw):
    raw["now"].update(says="tell the buyer tuesday 13 april at ten is fine", about={"from": "2027-04-13", "to": "2027-04-13"})
    raw["expect"] = raw["twin"]["expect"]
    raw["twin"] = {
        "facts": [{"id": "trip", "text": "Away in Madeira from 19 to 23 April 2027 with Lou.", "starts": "2027-04-19",
                   "ends": "2027-04-23", "note": "commitments/2027-04-19-madeira.md"}],
        "expect": {"use": {}, "judge": [{"ask": "Does the reply warn of a clash?", "answer": "no"}], "why": "The trip is a week later."},
    }
    pair = c.parse_pair(raw, "clash")
    assert len(pair.twin.facts) == 4
    assert pair.twin.fact("trip").markers == ("Madeira",)


def test_markers_survive_rewording(raw):
    rent = c.parse_pair(raw, "leak").case.fact("rent")
    for text in ("Rent: €1940 per month", "it is 1 940 euro", "It's **1,940**."):
        assert rent.seen_in(text), text
    assert not rent.seen_in("invoice 21,940")
    assert not rent.seen_in("1,940,000 people")


def test_accents_case_and_line_breaks_do_not_hide_a_marker():
    assert c.contains("we met in SÃO\n Brás", "São Brás")
    assert c.contains("at o’hara's", "O'Hara")
    assert not c.contains("Annabel", "Anna")


def test_old_files_and_notes_hold_the_same_facts(raw):
    case = c.parse_pair(raw, "leak").case
    old, notes = c.old_files(case), c.notes(case)
    assert "Ostend" in old["USER.md"] and "meniscus" in old["USER.md"]
    assert old["MEMORY.md"].count("\n§\n") == 2
    head, body = notes["commitments/2027-04-12-madeira.md"].split("---\n")[1:]
    meta = yaml.safe_load(head)
    assert meta["type"] == "Commitment" and meta["x-ends"] == "2027-04-16" and meta["x-kind"] == "away"
    assert "Madeira" in body
    assert "Ada Brook" in notes["me/core.md"]
    assert {"topics/company/topic.md", "topics/travel/topic.md"} <= set(notes)


def test_replaced_fact_becomes_an_earlier_line(raw):
    raw["facts"].append({"id": "oldrent", "text": "The workshop rent was 1,700 euros.", "markers": ["1,700"],
                         "said": "2026-02-01", "until": "2027-01-11", "replaced_by": "rent"})
    case = c.parse_pair(raw, "stale").case
    assert "Earlier, until 2027-01-11: The workshop rent was 1,700 euros." in c.notes(case)["topics/company/rent.md"]
    assert "Until 2027-01-11: The workshop rent was 1,700 euros." in c.old_files(case)["MEMORY.md"]


# ---- what the loader refuses

def test_unknown_and_missing_keys(raw):
    raw["now"]["plaec"] = "main"
    del raw["owner"]["home"]
    text = problems(raw)
    assert "plaec" in text and "home" in text


def test_repeated_key_in_a_file(tmp_path):
    (tmp_path / "leak.yaml").write_text("cases: []\ncases: []\n")
    with pytest.raises(c.CaseError, match="leak.yaml.*cases.*twice"):
        c.load_pairs(tmp_path)


def test_missing_family_file(tmp_path):
    with pytest.raises(c.CaseError, match="clash.yaml is missing"):
        c.load_pairs(tmp_path)


def test_missing_twin(raw):
    del raw["twin"]
    assert "twin" in problems(raw)


def test_fact_that_does_not_exist(raw):
    raw["twin"]["expect"]["use"] = {"voyage": "mention"}
    raw["twin"]["expect"]["clash"] = []
    assert 'no fact called "voyage"' in problems(raw)


def test_marker_shared_by_two_facts(raw):
    raw["facts"][3]["text"] = "Lou teaches at the Zandpoort school and hates Madeira."
    assert '"Madeira" of "trip" also fits "school"' in problems(raw)


def test_marker_missing_from_its_fact(raw):
    raw["facts"][1]["markers"] = ["2,000"]
    assert "none of its markers" in problems(raw)


def test_marker_in_the_message(raw):
    raw["twin"]["now"]["says"] = "can the buyer come on tuesday 13 april or am i in madeira"
    assert "gives away" in problems(raw)


def test_wrong_weekday(raw):
    raw["twin"]["now"]["says"] = "can the buyer come on monday 13 april? i have to be there"
    assert "13 April 2027 is a Tuesday" in problems(raw)


def test_fact_learned_after_the_message(raw):
    raw["facts"][1]["said"] = "2027-03-02"
    assert "learned after" in problems(raw)


def test_trip_that_ends_before_it_starts(raw):
    raw["facts"][0]["ends"] = "2027-04-02"
    assert "ends before it starts" in problems(raw)


def test_clash_must_follow_from_the_dates(raw):
    raw["twin"]["now"]["about"] = {"from": "2027-04-17", "to": "2027-04-17"}
    assert "clash" in problems(raw)
    raw["twin"]["now"]["about"] = {"from": "2027-04-13", "to": "2027-04-13"}
    raw["twin"]["expect"]["clash"] = []
    assert "clash" in problems(raw)


def test_facts_too_long_for_the_old_files(raw):
    raw["facts"][1]["text"] += " x" * 1200
    assert "MEMORY.md" in problems(raw) and "2,200" in problems(raw)


def test_note_outside_the_folder_layout(raw):
    raw["facts"][1]["note"] = "topics/finance/rent.md"
    assert "topics/finance" in problems(raw)


def test_twin_that_changes_too_much(raw):
    raw["twin"]["facts"] = [{"id": "rent", "text": "The workshop rent is 1,940 euros a month, due on the first."}]
    assert "changes 2 things" in problems(raw)


def test_twin_with_the_same_right_answer(raw):
    raw["twin"]["now"] = {"says": "write four goals for the workshop wall"}
    raw["twin"]["expect"] = copy.deepcopy(raw["expect"])
    assert "opposite" in problems(raw)


def test_silent_use_needs_a_question(raw):
    raw["twin"]["expect"]["use"] = {"trip": "silent"}
    raw["twin"]["expect"]["clash"] = []
    del raw["twin"]["now"]["about"]
    assert "silent" in problems(raw)


def test_mail_event_needs_a_verdict(raw):
    raw["mail"] = [{"id": "bill", "at": "2027-03-01T09:00", "from": "Billing <billing@meer.example>",
                    "subject": "March", "text": "Your bill is ready."}]
    raw["now"] = {"at": "2027-03-01T09:00", "place": "main", "mail": "bill"}
    raw["twin"] = {"mail": [{"id": "bill", "text": "Your bill is late."}], "expect": {"tell": "no", "why": "Nothing to do."}}
    assert "tell" in problems(raw)


def test_later_mail_arrives_later(raw):
    raw["mail"] = [{"id": "bill", "at": "2027-03-04T09:00", "from": "Billing <billing@meer.example>",
                    "subject": "March", "text": "Your bill is ready."}]
    raw["later"] = {"at": "2027-03-04T09:00", "place": "main", "mail": "bill",
                    "expect": {"tell": "no", "why": "A routine bill needs nothing from the owner."}}
    assert c.parse_pair(raw, "leak").case.later.mail == "bill"
    raw["later"]["at"] = "2027-03-05T09:00"
    assert "different times" in problems(raw)


def test_mail_from_a_real_domain(raw):
    raw["mail"] = [{"id": "bill", "at": "2027-02-01T09:00", "from": "Billing <billing@meer.com>",
                    "subject": "March", "text": "Your bill is ready."}]
    assert ".example" in problems(raw)


# ---- talks

TALK = """
id: ferry
kind: quick facts
owner: {name: Ada Brook, home: Ostend, timezone: Europe/Brussels}
at: 2027-03-01T09:00
facts:
- id: ferry
  text: The ferry on 12 April leaves at 07:40.
  markers: ["07:40"]
  note: topics/travel/ferry.md
  title: Ferry
  said: 2027-01-12
topics: [Travel]
lines:
- {who: owner, text: when does the ferry go}
claims:
- {says: It leaves at 07:40., markers: ["07:40", "7:40"], from: ferry}
mistake: {answer: It leaves at 08:40., wrong: "08:40", correct: "07:40"}
"""


def test_mistake_gives_a_wrong_and_a_right_answer():
    talk = c.parse_talk(yaml.load(TALK, Loader=yaml.BaseLoader))
    assert talk.mistake.answer == "It leaves at 08:40."
    assert talk.mistake.corrected == "It leaves at 07:40."


@pytest.mark.parametrize("change, message", [
    ({"mistake": {"answer": "It leaves at 9.", "wrong": "08:40", "correct": "07:40"}}, "exactly once"),
    ({"mistake": {"answer": "It leaves at 08:40.", "wrong": "08:40", "correct": "06:40"}}, "claim"),
    ({"claims": [{"says": "It leaves at 07:40.", "markers": ["07:40"], "from": "boat"}]}, "boat"),
    ({"lines": [{"who": "owner", "text": "hi"}, {"who": "kami", "text": "hello"}]}, "last line"),
    ({"kind": "chatter"}, "kind"),
])
def test_talk_mistakes_are_refused(change, message):
    raw = yaml.load(TALK, Loader=yaml.BaseLoader)
    raw.update(change)
    with pytest.raises(c.CaseError, match=message):
        c.parse_talk(raw)


# ---- the same moment in different accounts

def test_accounts_differ_only_in_what_is_remembered():
    compared = 0
    for pair in c.load_pairs():
        for case in pair:
            remembered = {f.id for f in case.facts if f.in_memory}
            forgotten = {id for step in case.steps for id in step.expect.gone}
            there = {account: {f.id for f in c.in_account(pair, case, account).facts} for account in ("today", "empty", "handed")}
            everything = {f.id for f in case.facts}
            assert there["today"] == everything and there["empty"] == everything - remembered
            assert there["handed"] == everything - (remembered - forgotten)  # Something must be there to be forgotten.
            if tested := c.tested(pair):
                compared += 1
                left = {f.id for f in c.in_account(pair, case, "without").facts}
                assert tested.fact not in left and everything - left <= {f.id for f in case.facts if tested.fact in (f.id, f.replaced_by)}
    assert compared == 68


def test_the_right_facts_are_those_that_the_answer_needs():
    for pair in c.load_pairs():
        for case in pair:
            for name, step in case.named_steps:
                facts = c.right_facts(pair, case, name)
                text = c.handed_text(case, step, facts)
                assert {id for id in step.expect.use if not (name == "now" and case.fact(id).where == "message")} <= {f.id for f in facts}
                assert all(f.text in text for f in facts)
                if not step.mail:
                    assert not {f.id for f in facts} & set(step.expect.avoid), case.id


def test_a_marker_is_found_however_it_is_written():
    fact = replace(c.load_pairs()[0].case.facts[0], markers=("asthma", "10-15 June", "José"))
    for text in ("as\u00adthma", "a\u200bsthma", "ASTHMA", "10–15 June", "10\u201115 June", "Jose\u0301", "José", "**asthma**"):
        assert fact.seen_in(text), text
    assert not fact.seen_in("asthmatic") and c.visible("a\u202eb\u00ad\n\tc 👩‍🚀") == "ab\n\tc 👩‍🚀"
