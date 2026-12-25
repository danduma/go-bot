"""The numbers behind "better", "worse" and "too small to call"."""

import random

import pytest

from kamisim import stats


def test_a_rate_is_as_sure_as_the_number_of_pairs_allows():
    every = stats.rate([1.0] * 50)
    assert every.value == 1 and every.high == 1 and every.low == pytest.approx(0.9287, abs=1e-3)  # Not certain after 50.
    assert stats.rate([0.0] * 50).high == pytest.approx(1 - every.low)
    half = stats.rate([1.0, 0.0] * 25)
    assert (half.low, half.high) == (pytest.approx(0.3664, abs=1e-3), pytest.approx(0.6336, abs=1e-3))
    assert stats.rate([]) is None


def test_the_interval_of_a_difference():
    assert stats.t95(1) == 12.706 and stats.t95(9) == pytest.approx(2.262, abs=2e-3) and stats.t95(49) == pytest.approx(2.0096, abs=1e-3)
    clear = stats.difference([0.2, 0.3, 0.25, 0.2, 0.3, 0.25, 0.2, 0.3])
    assert clear.clear and clear.low > 0.2
    noise = stats.difference([0.2, -0.3, 0.25, -0.2, 0.3, -0.25])
    assert not noise.clear and noise.low < 0 < noise.high
    assert stats.difference([0.4]) is None


def test_equal_runs_do_not_make_a_difference_certain():
    """Twenty pairs without any difference do not show that there is none."""
    nothing = stats.difference([0.0] * 20, floor=3 / 20)
    assert (nothing.low, nothing.high, nothing.clear) == (-0.15, 0.15, False)


def test_random_signs():
    assert stats.flip([1, 1, 1, 1, 1]) == 2 / 32
    assert stats.flip([0, 0]) == 1
    many = [1.0] * 30
    assert stats.flip(many) < 0.001 and stats.flip(many) == stats.flip(many)


def test_a_difference_that_is_not_there_is_called_about_one_time_in_twenty():
    chance = random.Random(3)
    called = sum(stats.difference([chance.gauss(0, 1) for _ in range(12)]).clear for _ in range(400))
    assert called / 400 < 0.08


def test_at_least_one_failure_in_five_runs():
    assert stats.at_least_one(0, 5) == 0 and stats.at_least_one(1, 5) == 1
    assert stats.at_least_one(1, 10) == 0.5
    assert stats.at_least_one(4, 4) is None


def test_how_far_answers_are_apart():
    assert stats.distance("Lisbon in April", "in **april**: lisbon") == pytest.approx(0.5)  # "april:" is another word.
    assert stats.distance("", "") == 0 and stats.distance("a b", "c d") == 1
    same = ["the plan for the week", "the plan for this week"]
    assert stats.apart(same, same) <= 0
    assert stats.apart(same, ["you are away in Lisbon"] * 2) > 0.5
    assert stats.apart(["one"], ["two"]) is None and stats.apart(["one", "two"], ["two"]) is None


def test_answers_that_become_more_alike_have_changed_too():
    """Without the fact Kami always says the same. That must not look like no change, whichever group comes first."""
    alike, varied = ["no idea"] * 3, ["on the fourth of May", "in Lisbon with Ana", "a train at nine"]
    assert stats.apart(varied, alike) == stats.apart(alike, varied) == pytest.approx(0.5, abs=0.1)
