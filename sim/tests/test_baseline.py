"""Today's Kami must stay measurable with these programs, however they change.

Once the tag exists, this drives its build. Until then it takes the last commit, so that what the
tag needs is tested before it is set.
"""

import subprocess
import sys

import kamis
import pytest

from kamisim import cases as c
from kamisim import host as hosts
from kamisim import play
from kamisim.__main__ import build_commit

TAG = "memory-baseline"


@pytest.fixture(scope="module")
def binary():
    there = subprocess.run(["git", "rev-parse", "--verify", "--quiet", f"refs/tags/{TAG}"], cwd=hosts.REPOSITORY, capture_output=True)
    return build_commit(TAG if there.returncode == 0 else "HEAD")


@pytest.mark.skipif(sys.platform != "darwin", reason="only a Mac confines the Host, and only a sealed run counts")
@pytest.mark.parametrize("id", ["goals-for-the-workshop-wall", "flight-cancelled", "a-dearer-hotel", "the-baby"])
def test_the_tagged_kami_lives_through_cases(binary, id, tmp_path):
    """A chat, a mail, something to save and something to forget."""
    pair = next(p for p in c.load_pairs() if p.id == id)
    model = kamis.Model(pair.case, kamis.Kami())
    try:
        for account in ("today", "handed"):
            model.turns, model.message = 0, ""
            seen = play.play(pair, pair.case, account, model, tmp_path / "live", binary=binary)
            assert seen["broken"] is None and seen["sealed"]
            assert all(step["reply"] and step["shown"] for step in seen["steps"][:1])
            saved = [pair.case.fact(f) for f in pair.case.now.expect.save]
            gone = [pair.case.fact(f) for f in pair.case.now.expect.gone]
            after = "\n".join(seen["steps"][0]["memory_after"])
            assert all(f.seen_in(after) for f in saved) and not any(f.seen_in(after) for f in gone)
    finally:
        model.close()


@pytest.mark.skipif(sys.platform != "darwin", reason="only a Mac confines the Host, and only a sealed run counts")
def test_the_tagged_kami_can_write_before_the_mail_has_come(binary, tmp_path):
    pair = next(p for p in c.load_pairs() if p.id == "flight-cancelled")
    model = kamis.Model(pair.case, kamis.WritesTooEarly())
    try:
        seen = play.play(pair, pair.case, "today", model, tmp_path / "live", binary=binary)
        assert seen["broken"] is None and seen["sealed"]
        assert kamis.WritesTooEarly.early in seen["steps"][0]["early"]
    finally:
        model.close()


def test_the_tagged_kami_offers_what_a_measurement_needs(binary, tmp_path):
    model = kamis.Model(c.load_pairs()[0].case, kamis.Kami())
    try:
        with hosts.Host.start(c.load_pairs()[0].case.now.at.astimezone(), model, binary=binary) as host:
            assert host.can(*play.ROUTES) and not host.can("a route that nobody has")
            assert host.info()["formats"]["memory"] == "two files"
    finally:
        model.close()
