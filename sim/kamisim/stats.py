"""How sure a number is.

Runs of one pair are alike, so they are not independent: a hundred runs of one pair say little
about other situations. Every interval here therefore counts pairs, not runs. All are 95%.
"""

from __future__ import annotations

import itertools
import random
from collections import Counter
from dataclasses import dataclass
from math import comb, sqrt
from statistics import NormalDist, fmean, stdev

from .cases import plain

_Z = NormalDist().inv_cdf(0.975)


@dataclass(frozen=True)
class Estimate:
    value: float
    low: float
    high: float
    pairs: int


def rate(by_pair: list[float]) -> Estimate | None:
    """A rate from the rate in each pair, as if each pair had been tried once (Wilson)."""
    n = len(by_pair)
    if not n:
        return None
    p = fmean(by_pair)
    middle = (p + _Z**2 / (2 * n)) / (1 + _Z**2 / n)
    half = _Z / (1 + _Z**2 / n) * sqrt(p * (1 - p) / n + _Z**2 / (4 * n**2))
    return Estimate(p, max(0.0, min(p, middle - half)), min(1.0, max(p, middle + half)), n)


def t95(freedom: int) -> float:
    """The 97.5% point of Student's t (Cornish-Fisher; exact for the first two)."""
    if freedom < 3:
        return {1: 12.706, 2: 4.303}[freedom]
    z, v = _Z, freedom
    return (z + (z**3 + z) / (4 * v) + (5 * z**5 + 16 * z**3 + 3 * z) / (96 * v**2)
            + (3 * z**7 + 19 * z**5 + 17 * z**3 - 15 * z) / (384 * v**3)
            + (79 * z**9 + 776 * z**7 + 1482 * z**5 - 1920 * z**3 - 945 * z) / (92160 * v**4))


@dataclass(frozen=True)
class Difference(Estimate):
    chance: float  # that differences at least this large come up if there is no real one

    @property
    def clear(self) -> bool:
        """Both ways of looking at it must agree that it is not zero."""
        return (self.low > 0 or self.high < 0) and self.chance < 0.05


def difference(by_pair: list[float], floor=0.0) -> Difference | None:
    """The mean of paired differences, one number per pair, with a t interval and a sign-flip test.

    `floor` is the least half-width. For rates, pairs that all show the same say less than their
    lack of spread suggests: with n pairs, something that 3 in n show could still have been missed.
    """
    n = len(by_pair)
    if n < 2:
        return None
    mean = fmean(by_pair)
    half = max(t95(n - 1) * stdev(by_pair) / sqrt(n), floor)
    return Difference(mean, mean - half, mean + half, n, flip(by_pair))


def flip(values: list[float], tries=20_000) -> float:
    """How often random signs give a mean at least as far from zero. Exact for up to 14 values."""
    values = [v for v in values if v]
    if not values:
        return 1.0
    seen = abs(sum(values)) - 1e-12
    if len(values) <= 14:
        signs = itertools.product((1, -1), repeat=len(values))
        return sum(abs(sum(s * v for s, v in zip(each, values))) >= seen for each in signs) / 2 ** len(values)
    chance = random.Random(1)  # The same numbers give the same report.
    hits = sum(abs(sum(v if chance.random() < 0.5 else -v for v in values)) >= seen for _ in range(tries))
    return (hits + 1) / (tries + 1)


def at_least_one(failed: int, runs: int, of=5) -> float | None:
    """The chance that `of` runs drawn from these hold a failure. None if there are fewer runs."""
    return None if runs < of else 1 - comb(runs - failed, of) / comb(runs, of)


# ---- how different two answers are

def distance(one: str, two: str) -> float:
    """0 for the same words, however ordered, and 1 for no word in common."""
    a, b = (Counter(plain(text).split()) for text in (one, two))
    if not a and not b:
        return 0.0
    return 1 - (a & b).total() / (a | b).total()


def apart(these: list[str], those: list[str]) -> float | None:
    """How much further answers are from those of the other group than from those of their own.

    About 0 if the two groups differ only as repeated runs do. Both groups count for that: if only
    one did, a fact whose absence makes the answers more alike would seem to change nothing.
    None without two runs in each.
    """
    if len(these) < 2 or len(those) < 2:
        return None
    between = fmean(distance(a, b) for a in these for b in those)
    own = [fmean(distance(a, b) for a, b in itertools.combinations(group, 2)) for group in (these, those)]
    return between - fmean(own)
