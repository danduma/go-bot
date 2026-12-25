"""Pilot lives, and how many lives a comparison needs. All numbers here are made up."""

import json
import random
from dataclasses import replace
from datetime import date
from statistics import fmean, stdev

import pytest

from kamisim import cli, life, pilot, stats, write
from kamisim.pilot import Refused, lives_needed, main, needed, shared
from test_life import MADE_UP
from test_write import FEW
from writers import Programs


@pytest.fixture
def programs(tmp_path, monkeypatch):
    return Programs(tmp_path / "programs", monkeypatch)


@pytest.fixture
def measured(tmp_path):
    path = tmp_path / "measured.json"
    path.write_text(json.dumps(replace(FEW, mails={1: 1.0}).record()))
    return str(path)


def create(tmp_path, measured, *more, name="pilot"):
    return main(["create", name, "--measured", measured, "--begins", "2031-03-03", *more], lives=tmp_path / "lives")


# ---- making them

def test_nothing_is_asked_without_go(programs, tmp_path, measured, capsys):
    assert create(tmp_path, measured) == 0
    out = capsys.readouterr().out
    assert "5 lives of 2 weeks" in out and MADE_UP.source in out and "--go" in out
    assert not programs.calls() and not (tmp_path / "lives").exists()


def test_a_pilot_is_made_and_goes_on(programs, tmp_path, measured, capsys):
    programs.says("codex", used=100)
    assert create(tmp_path, measured, "--lives", "1", "--go") == 1
    assert "codex" in capsys.readouterr().err
    cli._known.clear()  # As after a while, or in a new process.
    programs.says("codex", used=10)
    assert create(tmp_path, measured, "--lives", "1", "--go") == 0
    folder = tmp_path / "lives" / "pilot" / "dev-1"
    made = life.load(folder / "life.db")
    assert len(made.days) == 14 and {t.id for t in write.read(folder)} == {d.id for d in write.drafts(made)}
    assert (folder / "page.html").exists() and (folder / "models.jsonl").exists()
    with pytest.raises(Refused, match="another life"):
        create(tmp_path, measured, "--lives", "1", "--weeks", "3", "--go")


def test_a_text_that_never_comes_right_makes_it_say_so(programs, tmp_path, measured, capsys, monkeypatch):
    monkeypatch.setattr(write, "TRIES", 1)  # How often it tries is in test_write.py.
    programs.says("claude", habit="always")
    assert create(tmp_path, measured, "--lives", "1", "--go") == 1
    assert "not written" in capsys.readouterr().out


def test_the_measured_numbers_have_to_be_given(tmp_path):
    with pytest.raises(SystemExit):
        main(["create", "pilot", "--begins", "2031-03-03"], lives=tmp_path)


def test_a_name_in_two_sets_is_found(programs, tmp_path):
    for group in ("dev", "gate"):
        folder = tmp_path / group / f"{group}-1"
        folder.mkdir(parents=True)
        life.save(life.build(FEW, seed=1, begins=date(2031, 3, 3), weeks=2, group=group), folder / "life.db")
    assert shared(tmp_path) == []
    name = life.load(tmp_path / "gate" / "gate-1" / "life.db").company
    text = write.Text("mail-1", "mail/mail-1", "2031-03-03T10:00:00+00:00", "t", "spam", "A", "B", "Hello", f"Buy from {name} now", (), "x", 1, ())
    (tmp_path / "dev" / "dev-1" / write.FILE).write_text(json.dumps(text.record()) + "\n")
    assert [line for line in shared(tmp_path) if name in line and "dev" in line and "gate" in line]


# ---- how many

def test_the_number_of_lives_follows_from_the_spread():
    # (1.960 + 1.282)² · 0.1² / 0.05² + 1.960² / 2 = 43.95; with a tenth of the spread the last part is most of it.
    ten_points = [0.1, -0.1, 0.1, -0.1, 0.1, -0.1, 0.1, -0.1, 0.0]
    assert lives_needed(ten_points) == 44
    assert lives_needed([d / 10 for d in ten_points]) == 3
    assert lives_needed([d + 0.3 for d in ten_points]) == 44  # Where they lie does not count, only how far apart.


def test_as_many_lives_as_that_do_show_five_points():
    """The rule of the race, tried on made-up lives: 95% t interval of the paired differences."""
    rng, sd = random.Random(1), 0.08
    n = lives_needed([sd, -sd, 0.0])  # Its spread is sd.
    races = [[rng.gauss(-0.05, sd) for _ in range(n)] for _ in range(4000)]
    better = sum(fmean(race) + stats.t95(n - 1) * stdev(race) / n**0.5 < 0 for race in races) / len(races)
    assert better == pytest.approx(pilot.POWER, abs=0.02)


def results(leaks, missed):
    return {f"dev-{n}": {"today": {"leaks": 0.4, "missed": 0.4}, "folder": {"leaks": 0.4 + a, "missed": 0.4 + b}} for n, (a, b) in enumerate(zip(leaks, missed), 1)}


def test_the_larger_number_counts_and_twelve_is_the_least():
    wide, narrow = [0.1, -0.1, 0.2, -0.2, 0.0], [0.01, -0.01, 0.01, 0.0, 0.0]
    one, two = needed(results(wide, narrow)), needed(results(narrow, wide))
    assert one.lives == one.leaks == two.missed == two.lives > 12 and one.missed < 12
    assert needed(results(narrow, narrow)).lives == 12
    assert one.leaks_at_most > one.leaks


@pytest.mark.parametrize("wrong, says", [
    ({"dev-1": {"today": {"leaks": 0.1, "missed": 0.1}, "folder": {"leaks": 0.1, "missed": 0.1}}}, "two lives"),
    (results([0.1, 0.2], [0.1, 0.2]) | {"dev-3": {"today": {"leaks": 0.1, "missed": 0.1}}}, "dev-3.*folder"),
    (results([0.1, 5], [0.1, 0.2]), "dev-2.*share"),
    (results([0.1, 0.1], [0.1, 0.2]), "leaks.*same")])
def test_results_that_cannot_say_it_are_not_guessed_from(wrong, says):
    with pytest.raises(Refused, match=says):
        needed(wrong)


def test_the_size_is_told_from_a_file(tmp_path, capsys):
    path = tmp_path / "results.json"
    path.write_text(json.dumps(results([0.1, -0.1, 0.2, -0.2, 0.0], [0.05, -0.05, 0.1, -0.1, 0.0])))
    assert main(["size", str(path)]) == 0
    out = capsys.readouterr().out
    number = needed(json.loads(path.read_text())).lives
    assert f"{number} lives for development, {number} for the gate and {pilot.FINAL} final" in out and "5 lives" in out
