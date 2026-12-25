"""The words of a life. The programs are stand-ins; every person and number here is made up."""

import json
from collections import defaultdict
from dataclasses import replace
from datetime import timedelta

import pytest

from kamisim import attempts, life, write
from kamisim.cases import contains
from kamisim.cli import Spent, Unavailable
from kamisim.life import build
from test_life import BEGINS, MADE_UP
from writers import EXTRA, Programs

FEW = replace(MADE_UP, mails={1: 0.5, 2: 0.5})


@pytest.fixture(scope="module")
def two():
    return build(FEW, seed=1, begins=BEGINS, weeks=2)


@pytest.fixture
def small(two):
    """The same life with few texts: some with facts, one without, an answer and a chat."""
    told = {s.place for s in two.sightings}
    now = [m for m in two.mails if m.at >= two.begins]
    mails = [m for m in now if f"mail/{m.id}" in told][:3] + [m for m in now if f"mail/{m.id}" not in told][:2] + [m for m in now if m.answered][:1]
    keep = {m.id for m in mails}
    chat = next(s for s in two.sightings if s.place.startswith("chat/"))
    return replace(two, mails=tuple(m for m in two.mails if m.id in keep), sightings=tuple(s for s in two.sightings if s.place.removeprefix("mail/") in keep or s is chat))


@pytest.fixture
def programs(tmp_path, monkeypatch):
    return Programs(tmp_path / "programs", monkeypatch)


def asked(programs, name=None, form="text"):
    """The texts in each prompt of one sort: text (write), names (list) or number (match)."""
    return [json.loads(call["prompt"])["texts"] for call in programs.calls(name) if f'"{form}"' in json.dumps(call["schema"])]


# ---- what has to be written

def test_everything_that_is_seen_in_a_life_has_words_to_come(two):
    drafts = write.drafts(two)
    assert len({d.id for d in drafts}) == len(drafts)
    said = {(d.place, f.id) for d in drafts for f in d.facts}
    assert said == {(s.place, s.fact) for s in two.sightings if not s.place.startswith("calendar/")}
    assert {d.id for d in drafts if d.place.startswith("mail/")} == {m.id for m in two.mails}
    answered = {f"answer-{m.id}" for m in two.mails if m.answered and m.answered < two.ends}
    assert answered and {d.id for d in drafts if d.kind == "answer"} == answered
    assert all(d.sender and d.to for d in drafts)


def test_an_answer_comes_after_its_mail_in_one_thread(two):
    drafts = write.drafts(two)
    by_id = {d.id: d for d in drafts}
    for d in drafts:
        if d.kind == "answer":
            mail = by_id[d.id.removeprefix("answer-")]
            assert (d.thread, d.sender, d.to) == (mail.thread, mail.to, mail.sender) and d.at > mail.at


def test_who_sends_newsletters_is_in_one_set_only():
    def brands(group):
        return {d.sender for seed in range(3) for d in write.drafts(build(FEW, seed=seed, begins=BEGINS, weeks=2, group=group)) if d.kind in ("routine", "spam")}

    dev, gate, final = map(brands, life.SETS)
    assert dev and gate and final and not dev & gate and not dev & final and not gate & final


def test_a_long_thread_is_cut_and_a_short_one_stays_together(two):
    drafts = write.drafts(two)
    batches = write.batches(drafts)
    assert [d for batch in batches for d in batch] == drafts and all(len(batch) <= write.BATCH for batch in batches)
    long = [replace(d, thread="one") for d in drafts[:write.BATCH + 2]]
    assert [len(batch) for batch in write.batches(long)] == [write.BATCH, 2]
    short = [replace(d, thread=f"{n // 5}") for n, d in enumerate(drafts[:15])]
    assert [len(batch) for batch in write.batches(short)] == [5, 5, 5]


# ---- the calendar, which code writes

def first_of(a_life, event):
    """The event as it was first arranged, however often it was replaced since."""
    while before := next((e.id for e in a_life.events if e.replaced_by == event), None):
        event = before
    return event


def test_the_calendar_tells_what_was_seen_in_it_and_no_more(two):
    last = {entry["id"]: entry for _, entry in write.calendar(two)}
    seen = defaultdict(list)
    for s in sorted(two.sightings, key=lambda s: s.at):
        if s.place.startswith("calendar/"):
            seen[first_of(two, s.place.removeprefix("calendar/"))].append(two.fact(s.fact))
    assert set(last) == set(seen)
    for event, entry in last.items():
        own = {f.kind: f for f in seen[event]}  # The newest of each kind.
        text = " ".join([entry["title"], entry["location"], entry["text"]])
        for fact in two.facts:
            assert any(contains(text, m) for m in fact.markers) == (fact in own.values()), (entry, fact)
        if "when" in own:
            assert entry["starts"] == next(e for e in two.events if e.id == own["when"].event).starts.isoformat()
        else:  # Its date is not known from here.
            assert len(entry["starts"]) == 10


def test_a_calendar_entry_changes_when_its_news_comes(two):
    event = next(e for e in two.events if e.title == "main" and e.area == "company")
    when, where = (next(f for f in two.facts if f.event == event.id and f.kind == kind) for kind in ("when", "where"))
    later = when.starts + timedelta(days=1)
    changed = replace(two, sightings=(life.Sighting(when.id, when.starts, f"calendar/{event.id}"), life.Sighting(where.id, later, f"calendar/{event.id}")))
    (first, one), (second, both) = write.calendar(changed)
    assert (first, second) == (when.starts, later) and one["id"] == both["id"]
    assert not one["location"] and both["location"] == where.markers[0]


def in_calendar(a_life, *facts):
    """The life with these facts seen in the calendar and nowhere else, each from when it was true."""
    return replace(a_life, sightings=tuple(life.Sighting(f.id, f.starts, f"calendar/{f.event}") for f in facts))


def changed_plan(a_life, change):
    """The date, the place and what replaced one of them, in a plan that is not a journey."""
    plan = next(p for p in a_life.plans if p.lived and p.change == change and p.area != "travel")
    facts = [f for f in a_life.facts if f.plan == plan.id]
    kind = "when" if change == "moved" else "where"
    new = next(f for f in facts if f.kind == kind and not f.ends)
    when, where = (next(f for f in facts if f.kind == k and f is not new) for k in ("when", "where"))
    return when, where, new


def test_a_moved_plan_keeps_its_entry_and_its_place(two):
    when, where, new = changed_plan(two, "moved")
    assert new.event != when.event and when.replaced_by == new.id
    entries = [entry for _, entry in write.calendar(in_calendar(two, when, where, new))]
    assert {entry["id"] for entry in entries} == {when.event}
    event = next(e for e in two.events if e.id == new.event)
    assert (entries[-1]["starts"], entries[-1]["ends"]) == (event.starts.isoformat(), event.ends.isoformat())
    assert entries[-1]["location"] == where.markers[0]
    assert new.text in entries[-1]["text"] and where.text in entries[-1]["text"] and when.text not in entries[-1]["text"]


def test_a_plan_at_another_place_keeps_its_entry_and_its_date(two):
    when, where, new = changed_plan(two, "mind")
    assert new.event != where.event and where.replaced_by == new.id
    entries = [entry for _, entry in write.calendar(in_calendar(two, when, where, new))]
    assert {entry["id"] for entry in entries} == {when.event}
    assert entries[-1]["starts"] == entries[0]["starts"] and len(entries[-1]["starts"]) > 10
    assert entries[-1]["location"] == new.markers[0]
    assert when.text in entries[-1]["text"] and where.text not in entries[-1]["text"]


@pytest.mark.parametrize("change", ["moved", "mind"])
def test_a_calendar_that_never_saw_the_change_keeps_the_old_entry(two, change):
    when, where, _ = changed_plan(two, change)
    *_, (_, entry) = write.calendar(in_calendar(two, when, where))
    assert entry["starts"] == next(e for e in two.events if e.id == when.event).starts.isoformat()
    assert entry["location"] == where.markers[0]


# ---- writing and reading

def test_a_life_is_written_and_read_by_both_companies(small, programs, tmp_path):
    folder = tmp_path / "dev-1"
    done = write.words(small, folder)
    assert not done.left and [t.id for t in done.texts] == [d.id for d in write.drafts(small)]
    assert write.read(folder) == done.texts
    for text in done.texts:
        assert text.by == "claude:claude-opus-5-6" and set(text.read_by) == {"claude:claude-opus-5-6", "codex:gpt-6.1-sol"} and text.tries == 1
        assert all(any(contains(text.text, m) for m in small.fact(f).markers) for f in text.facts)
    lists = {name: [each["id"] for texts in asked(programs, name, "names") for each in texts] for name in ("claude", "codex")}
    assert lists["claude"] == lists["codex"] and len(lists["claude"]) == len(done.texts)


def test_who_lists_the_facts_is_not_told_which_were_planned(small, programs, tmp_path):
    write.words(small, tmp_path / "dev-1")
    for each in (each for texts in asked(programs, form="names") for each in texts):
        assert set(each) == {"id", "from", "to", "subject", "text"}


def test_every_call_is_attributed(small, programs, tmp_path):
    folder = tmp_path / "dev-1"
    write.words(small, folder)
    lines = attempts.read(folder / attempts.FILE)
    assert len(lines) == len(programs.calls())
    assert {(l["role"], l["purpose"], l["requested"].partition(":")[0]) for l in lines} == {
        ("writer", "write", "claude"), ("reader", "list", "claude"), ("reader", "list", "codex"), ("reader", "match", "claude"), ("reader", "match", "codex")}
    assert all(l["run"] == "dev-1" and l["case"] == small.id and l["attempt"] == 1 and l["texts"] and l["effort"] == "medium" and l["result"] == "ok" for l in lines)
    assert small.facts[0].text not in (folder / attempts.FILE).read_text()  # Never the words.


@pytest.mark.parametrize("habit", ["adds", "forgets"])
def test_a_text_with_too_much_or_too_little_is_written_again(small, programs, tmp_path, habit):
    programs.says("claude", habit=habit)
    done = write.words(small, tmp_path / "dev-1")
    assert not done.left and not any(EXTRA in t.text for t in done.texts)
    again = [t for t in done.texts if t.tries == 2]
    assert again and (habit == "forgets" or len(again) == len(done.texts))
    second = asked(programs, "claude")[-1]
    assert all(each["wrong"]["text"] and each["wrong"]["why"] for each in second)
    refused = [json.loads(line) for line in (tmp_path / "dev-1" / "refused.jsonl").read_text().splitlines()]
    assert {r["id"] for r in refused} == {t.id for t in again} and all(r["why"] for r in refused)


@pytest.mark.parametrize("blind", ["claude", "codex"])
def test_one_reader_who_finds_something_is_enough(small, programs, tmp_path, blind):
    programs.says("codex", habit="always")
    programs.says(blind, habit="misses" if blind == "claude" else "always misses")
    done = write.words(small, tmp_path / "dev-1", writer="codex")
    assert not done.texts and len(done.left) == len(write.drafts(small))


def test_a_text_that_never_comes_right_is_left_out_and_named(small, programs, tmp_path):
    programs.says("claude", habit="always")
    done = write.words(small, tmp_path / "dev-1")
    assert not done.texts and [d.id for d in done.left] == [d.id for d in write.drafts(small)]
    assert len(asked(programs, "claude")) == write.TRIES * len(write.batches(write.drafts(small)))
    programs.says("claude", habit="")
    assert not write.words(small, tmp_path / "dev-1").left


def test_a_reader_without_an_answer_passes_nothing(small, programs, tmp_path):
    programs.says("codex", habit="mumbles")
    with pytest.raises(Unavailable, match="codex"):
        write.words(small, tmp_path / "dev-1")
    assert not write.read(tmp_path / "dev-1")


def test_both_readers_are_needed_and_no_credits_are_used(small, programs, tmp_path):
    programs.says("codex", pays=True)
    with pytest.raises(Spent, match="credits"):
        write.words(small, tmp_path / "dev-1")
    assert not programs.calls("codex") and not write.read(tmp_path / "dev-1")
    with pytest.raises(ValueError, match="two companies"):
        write.words(small, tmp_path / "dev-1", readers=("claude", "claude:claude-sonnet-5-6"))


def test_it_goes_on_where_it_stopped(small, programs, tmp_path):
    folder = tmp_path / "dev-1"
    done = write.words(small, folder)
    lines = (folder / write.FILE).read_text().splitlines()
    (folder / write.FILE).write_text("\n".join(lines[:3]) + "\n" + lines[3][:20])  # Cut off in the middle.
    before = len(asked(programs, "claude"))
    again = write.words(small, folder)
    assert {t.id for t in again.texts} == {t.id for t in done.texts} and again.texts[:3] == done.texts[:3]
    assert {each["id"] for texts in asked(programs, "claude")[before:] for each in texts} == {t.id for t in done.texts[3:]}


def test_codex_writes_when_claude_cannot_but_nobody_reads_for_claude(small, programs, tmp_path):
    programs.says("claude", used=100)
    with pytest.raises(Spent, match="claude"):
        write.words(small, tmp_path / "dev-1")
    line = attempts.read(tmp_path / "dev-1" / attempts.FILE)[1]
    assert (line["role"], line["requested"], line["fallback"]["from"]) == ("writer", "codex:gpt-6.1-sol", "claude:claude-opus-5-6")


# ---- what code sees by itself

def test_code_finds_other_facts_names_and_lost_words(two):
    draft = next(d for d in write.drafts(two) if d.place.startswith("mail/") and d.facts and d.facts[0].kind == "when" and d.facts[0].plan)
    good = f"Hello, {draft.facts[0].text}."
    assert write.faults(two, draft, "Hello", good) == []
    other = next(f for f in two.facts if f.kind == "total" and f not in draft.facts)
    assert any(other.markers[0] in why for why in write.faults(two, draft, "Hello", f"{good} {other.text}."))
    assert any("Vera" in why for why in write.faults(two, replace(draft, sender="Otto Kelanderl"), "Hello", f"{good} Vera says hello."))
    assert write.faults(two, draft, "Hello", "All is well.")
    day = draft.facts[0].markers[0].partition(" at ")[0]
    assert write.faults(two, draft, "Hello", f"It is on {day}.")  # Without the time, half of it is lost.
    assert write.faults(two, draft, "Hello", "") and write.faults(two, draft, "Hello", good + " so" * 300)


# ---- for the Host and for the owner

def test_the_host_gets_mail_and_calendar_as_it_reads_them(small, programs, tmp_path):
    texts = write.words(small, tmp_path / "dev-1").texts
    address, mail = write.address(small), write.mail(small, texts)
    assert {m["id"] for m in mail} == {t.id for t in texts if not t.place.startswith("chat/")}
    assert all(set(m) == {"id", "at", "from", "to", "subject", "text"} and address in m["from"] + m["to"] and ".example" in m["from"] for m in mail)
    assert [m["at"] for m in mail] == sorted(m["at"] for m in mail)


def test_the_page_shows_a_life_day_by_day_and_judges_nothing(small, programs, tmp_path):
    texts = write.words(small, tmp_path / "dev-1").texts
    page = write.page(small, [replace(texts[0], text="<b>5 < 6</b>"), *texts[1:]])
    assert "&lt;b&gt;5 &lt; 6&lt;/b&gt;" in page and all(t.sender in page for t in texts)
    assert page.index(f"{small.days[0].id}") < page.index(f"{small.days[-1].id}")


def test_that_no_reply_is_needed_is_not_something_to_write_about(two):
    """Otherwise every mail says so, and nobody writes like that."""
    given = {d.id: d.given for d in write.drafts(two)}
    assert {m.matters for m in two.mails} == {True, False}
    for m in two.mails:
        assert "no reply" not in given[m.id] and ("asks the reader for a short reply" in given[m.id]) == m.matters
