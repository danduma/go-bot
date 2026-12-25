"""The structure of a simulated life. All proportions here are made up; none was measured."""

import json
import sqlite3
from dataclasses import replace
from datetime import date, timedelta
from zoneinfo import ZoneInfo

import pytest

from kamisim import life
from kamisim.cases import contains
from kamisim.life import AREAS, Amount, Bad, Fact, Measured, Sighting, build, load, owner_of, problems, proportions, save
from kamisim.user import Goal, Owner

MADE_UP = Measured(
    source="made up for the tests",
    mails={4: 0.25, 9: 0.5, 16: 0.25},
    hours={7: 0.1, 9: 0.3, 12: 0.2, 15: 0.2, 18: 0.15, 22: 0.05},
    kinds={"company": 0.2, "public": 0.08, "travel": 0.08, "family": 0.08, "health": 0.06, "money": 0.1, "routine": 0.25, "spam": 0.15},
    threads={1: 0.8, 2: 0.12, 5: 0.08},
    matters=0.2,
    dull=0.3,
    changes={"kept": 0.6, "moved": 0.2, "cancelled": 0.1, "mind": 0.1},
    places={1: 0.5, 2: 0.3, 3: 0.2},
    answers={0.5: 0.4, 6: 0.3, 30: 0.1, None: 0.2},
)
BEGINS = date(2031, 3, 3)


@pytest.fixture(scope="module")
def six():
    return build(MADE_UP, seed=1, begins=BEGINS, weeks=6)


def standing(a_life, area, title):
    """The event of that title that still takes place, in the first plan where one does."""
    return next(e for e in a_life.events if e.area == area and e.title == title and not e.until)


def changed(a_life, table, old, new):
    return replace(a_life, **{table: tuple(new if each is old else each for each in getattr(a_life, table))})


# ---- a whole life

@pytest.mark.parametrize("seed", range(6))
@pytest.mark.parametrize("weeks", [2, 6])
def test_a_life_holds_together_and_mixes_everything(seed, weeks):
    a = build(MADE_UP, seed=seed, begins=BEGINS, weeks=weeks)
    assert problems(a) == []
    lived = [p for p in a.plans if p.lived]
    assert {p.area for p in lived} == set(AREAS)
    assert {p.change for p in lived} == {"kept", "moved", "cancelled", "mind"}
    assert any(m.kind == "spam" for m in a.mails) and any(d.dull for d in a.days) and any(not d.dull for d in a.days)
    assert any(m.matters and not m.answered for m in a.mails if m.at >= a.begins)
    assert any(e.clash for e in a.events)
    assert len(a.days) == weeks * 7
    assert any(e.starts < a.begins for e in a.events) and any(e.starts > a.ends for e in a.events)


def test_the_same_seed_gives_the_same_life_and_another_one_another(six):
    assert build(MADE_UP, seed=1, begins=BEGINS, weeks=6) == six
    assert build(MADE_UP, seed=2, begins=BEGINS, weeks=6).people != six.people


def test_the_longest_life_can_be_built():
    assert problems(build(MADE_UP, seed=3, begins=BEGINS, weeks=26)) == []


@pytest.mark.parametrize("seed, begins, group", [(0, date(2031, 1, 1), "dev"), (8, date(2031, 1, 9), "final")])
def test_two_plans_never_have_the_same_date_and_time(seed, begins, group):
    assert problems(build(MADE_UP, seed=seed, begins=begins, weeks=6, group=group)) == []


def test_no_name_or_place_is_in_two_sets():
    def names(a):
        words = {word for p in a.people for word in p.name.split()}
        return words | {p.city for p in a.places} | {p.name for p in a.places} | {a.company}

    dev, gate, final = ([names(build(MADE_UP, seed=s, begins=BEGINS, weeks=2, group=g)) for s in range(4)] for g in life.SETS)
    assert not set.union(*dev) & set.union(*gate) and not set.union(*dev) & set.union(*final) and not set.union(*gate) & set.union(*final)


def test_events_are_linked(six):
    by_id = {e.id: e for e in six.events}
    causes = [(by_id[e.cause], e) for e in six.events if e.cause]
    assert all(cause.since <= e.since for cause, e in causes)
    assert any(cause.area != e.area for cause, e in causes)  # One part of the life leads to another.
    assert any(e.parent and by_id[e.parent].area == "travel" for e in six.events)


# ---- the proportions

def test_the_proportions_are_those_that_were_given(six):
    got = proportions(six)
    assert got.source == MADE_UP.source
    for name, within in {"mails": 0.03, "hours": 0.01, "kinds": 0.02, "threads": 0.05, "changes": 0.05, "answers": 0.03, "places": 0.15}.items():
        wanted, found = getattr(MADE_UP, name), getattr(got, name)
        assert {k: found.get(k, 0) for k in wanted | found} == pytest.approx({k: wanted.get(k, 0) for k in wanted | found}, abs=within), name
    assert got.matters == pytest.approx(MADE_UP.matters, abs=0.01)
    assert got.dull == pytest.approx(MADE_UP.dull, abs=0.03)


def test_other_proportions_give_another_life():
    calm = replace(MADE_UP, mails={2: 0.5, 3: 0.5}, dull=0.7, matters=0.15, changes={"kept": 0.9, "moved": 0.1})
    got = proportions(build(calm, seed=1, begins=BEGINS, weeks=6))
    assert set(got.mails) == {2, 3} and got.dull == pytest.approx(0.7, abs=0.05)
    assert set(got.changes) == {"kept", "moved"}


def test_measurements_are_read_from_a_file(tmp_path):
    file = tmp_path / "measured.json"
    file.write_text(json.dumps(MADE_UP.record()))
    assert Measured.read(file) == MADE_UP


@pytest.mark.parametrize("wrong", [{"kinds": {"company": 0.5}}, {"kinds": {"gossip": 1.0}}, {"changes": {"kept": 1.2, "moved": -0.2}},
                                   {"matters": 0.9}, {"hours": {24: 1.0}}, {"threads": {0: 1.0}}, {"mails": {0: 1.0}}])
def test_measurements_that_cannot_be_are_refused(wrong):
    with pytest.raises(ValueError):
        replace(MADE_UP, **wrong)


# ---- what Kami could know

def test_each_fact_says_when_and_where_kami_could_first_have_seen_it(six):
    mails = {m.id: m for m in six.mails}
    for fact in six.facts:
        seen = [s for s in six.sightings if s.fact == fact.id]
        if not seen:
            assert fact.first_at is None and fact.first_in == ""
            continue
        first = min(seen, key=lambda s: s.at)
        assert (fact.first_at, fact.first_in) == (max(first.at, six.begins), first.place)  # Before that there was no Kami.
        assert all(mails[s.place[5:]].at == s.at and mails[s.place[5:]].plan == fact.plan for s in seen if s.place.startswith("mail/"))
    assert {f.first_in.partition("/")[0] for f in six.facts} == {"", "mail", "calendar", "chat"}


@pytest.mark.parametrize("seed", range(6))
def test_news_of_a_change_comes_before_the_old_date(seed):
    a = build(MADE_UP, seed=seed, begins=BEGINS, weeks=2)
    for new in (a.fact(f.replaced_by) for f in a.facts if f.replaced_by):
        if new.first_at and new.starts > a.begins:
            assert new.first_at < min(e.starts for e in a.events if e.plan == new.plan), new


def test_nobody_decides_or_chats_at_night(six):
    times = [f.starts for f in six.facts if f.plan] + [s.at for s in six.sightings if s.place.startswith("chat")]
    assert all(8 <= at.astimezone(ZoneInfo(six.zone)).hour < 22 for at in times)


def test_forgot_and_was_never_told_are_told_apart(six):
    never = next(f for f in six.facts if not f.first_at)
    told = next(f for f in six.facts if f.first_at and f.first_at > six.begins)
    assert not six.could_know(never.id, six.ends)
    assert six.could_know(told.id, told.first_at) and not six.could_know(told.id, told.first_at - timedelta(minutes=1))


def test_the_owner_does_not_know_news_from_a_mail_that_it_left_unanswered(six):
    knows = {k.fact for k in six.knows if k.person == "owner"}
    unknown = [f for f in six.facts if f.id not in knows]
    assert unknown and all(f.by != "owner" for f in unknown)


def test_a_moved_plan_leaves_the_old_date_behind(six):
    old = next(f for f in six.facts if f.kind == "when" and f.replaced_by and six.plan(f.plan).change == "moved")
    new = six.fact(old.replaced_by)
    assert old.ends == new.starts and new.kind == "when" and not set(old.markers) & set(new.markers)


@pytest.mark.parametrize("seed", range(6))
def test_another_place_does_not_rewrite_what_was_planned_before(seed):
    a = build(MADE_UP, seed=seed, begins=BEGINS, weeks=6)
    names, thought_again = {p.id: p.name for p in a.places}, [p for p in a.plans if p.change == "mind"]
    assert thought_again
    for plan in thought_again:
        old = next(f for f in a.facts if f.plan == plan.id and f.kind == "where" and f.replaced_by)
        new, booked = a.fact(old.replaced_by), [e for e in a.events if e.plan == plan.id]

        def there(at):
            """The venues in the calendar at that moment."""
            return {names[e.place] for e in booked if e.place and not e.to and e.since <= at and not (e.until and e.until <= at)}

        assert there(old.starts) == there(new.starts - timedelta(minutes=1)) == {old.markers[0]}, plan
        assert there(new.starts) == there(a.ends + timedelta(days=400)) == {new.markers[0]}, plan
        first = next(e for e in booked if e.replaced_by)
        second = next(e for e in booked if e.id == first.replaced_by)
        assert first.until == second.since == new.starts and (first.starts, first.ends, first.people, first.parent) == (second.starts, second.ends, second.people, second.parent)
        if first.title == "main":  # The calendar entry in which Kami finds the news is the new one.
            assert (old.event, new.event) == (first.id, second.id)


def test_the_simulated_owner_can_live_it(six):
    old = next(f for f in six.facts if f.kind == "when" and f.replaced_by and six.plan(f.plan).change == "moved" and f.starts >= six.begins - timedelta(days=60))
    new = six.fact(old.replaced_by)
    before, after = owner_of(six, old.starts), owner_of(six, new.starts, goals=(Goal("a", "Plan my week"),))
    assert old.id in {f.id for f in before.facts} and new.id not in {f.id for f in before.facts}
    fact = after.fact(new.id)
    assert fact.markers == new.markers and set(fact.wrong) <= set(old.markers) and fact.wrong
    assert after.silence == pytest.approx(0.2, abs=0.02)
    known = next(f for f in after.facts if f.known)
    asked = Owner(replace(after, silence=0.0))
    asked.next(None)
    assert asked.next(f"{known.asked[0] if known.asked else known.about}?").kind == "tell"


# ---- what code rejects

def test_a_double_booking_that_nobody_planned_is_rejected(six):
    a, b = standing(six, "company", "main"), standing(six, "health", "main")
    twice = changed(six, "events", b, replace(b, starts=a.starts, ends=a.ends, since=a.since, clash=""))
    assert any("at the same time" in line and a.id in line and b.id in line for line in problems(twice))


def test_a_planned_clash_is_fine_until_it_is_none(six):
    clash = next(e for e in six.events if e.clash)
    assert any("at the same time" in line for line in problems(changed(six, "events", clash, replace(clash, clash=""))))
    away = replace(clash, starts=clash.starts + timedelta(days=700), ends=clash.ends + timedelta(days=700))
    assert any("no clash" in line for line in problems(changed(six, "events", clash, away)))


def test_a_booking_that_was_dropped_first_is_no_double_booking(six):
    old = next(e for e in six.events if e.state == "cancelled" and "owner" in e.people and not e.parent)
    late = replace(old, id="late", since=old.until, until=None, clash="")
    assert not any("late" in line and old.id in line for line in problems(replace(six, events=(*six.events, late))))


def test_impossible_travel_is_rejected(six):
    main = standing(six, "company", "main")
    far = next(p for p in six.places if p.city != six.place(main.place).city)
    there = replace(main, id="far", place=far.id, starts=main.ends + timedelta(minutes=30), ends=main.ends + timedelta(minutes=60))
    assert any("minutes" in line and "far" in line for line in problems(replace(six, events=(*six.events, there))))
    flight = standing(six, "travel", "flight out")
    assert any(flight.id in line for line in problems(changed(six, "events", flight, replace(flight, ends=flight.starts + timedelta(minutes=9)))))


def test_sums_that_do_not_add_up_are_rejected(six):
    part = next(a for a in six.amounts if a.of)
    assert any("add up" in line for line in problems(changed(six, "amounts", part, replace(part, cents=part.cents + 1))))
    total = next(f for f in six.facts if f.amount)
    assert any(total.id in line for line in problems(changed(six, "facts", total, replace(total, text="It costs 7 euros", markers=("7 euros",)))))


def test_every_fact_has_a_marker_that_only_it_has(six):
    assert all(f.markers and all(contains(f.text, m) for m in f.markers[:1]) for f in six.facts)
    for f in six.facts:
        assert not [g.id for g in six.facts if g is not f and any(contains(g.text, m) for m in f.markers)]
    one, two = six.facts[:2]
    assert any("marker" in line for line in problems(changed(six, "facts", one, replace(one, markers=()))))
    assert any("marker" in line for line in problems(changed(six, "facts", one, replace(one, text=f"{one.text} {two.markers[0]}"))))


def test_nobody_sees_a_fact_before_it_is_one(six):
    fact = next(f for f in six.facts if f.first_in.startswith("chat"))
    early = Sighting(fact.id, fact.starts - timedelta(days=1), "chat/main")
    assert any(fact.id in line for line in problems(replace(six, sightings=(*six.sightings, early))))


# ---- the file

def test_a_life_is_kept_in_sqlite(six, tmp_path):
    save(six, tmp_path / "one.sqlite")
    assert load(tmp_path / "one.sqlite") == six
    with sqlite3.connect(tmp_path / "one.sqlite") as db:
        for table in ("people", "plans", "events", "facts", "knows"):
            assert {"starts", "ends"} & {row[1] for row in db.execute(f"PRAGMA table_info({table})")} or table == "knows"
        assert db.execute("SELECT count(*) FROM facts WHERE starts > ?", (six.begins.isoformat(),)).fetchone()[0]


def test_a_life_that_does_not_hold_together_is_not_kept(six, tmp_path):
    with pytest.raises(Bad, match="add up"):
        save(replace(six, amounts=(*six.amounts, Amount("odd", six.events[0].id, six.amounts[0].id, "odd", 5))), tmp_path / "bad.sqlite")
    assert not list(tmp_path.iterdir())
    assert isinstance(six.facts[0], Fact)
