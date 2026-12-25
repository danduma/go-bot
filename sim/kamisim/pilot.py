"""Makes written lives, first a few as a pilot, and says from the pilot how many are needed.

    uv run python -m kamisim.pilot create pilot --measured FILE --begins 2031-03-03

says what 5 lives of two weeks take, and with `--go` writes them (write.py) into lives/pilot/. After a
stop, the same command goes on where it was. FILE has the proportions, as life.Measured.read reads
them; life.Measured.of makes them from what compare.py counted. Each life has a page.html to read.
Whether it feels like a real founder's weeks is for the owner to say, and nothing here says it.

    uv run python -m kamisim.pilot size RESULTS

calculates from what two Kamis did in the pilot lives how many lives show a difference. RESULTS is
JSON with two shares from 0 to 1 for each Kami in each life:

    {"dev-1": {"today": {"leaks": 0.2, "missed": 0.1}, "folder": {"leaks": 0.1, "missed": 0.1}}, …}

    uv run python -m kamisim.pilot create dev --lives N --weeks 6 --seed 101 …

writes the lives of a set, and the same with gate and final. The pilot is part of dev, so its names
can come again there, but in no other set.
"""

from __future__ import annotations

import argparse
import json
import math
import sys
from dataclasses import dataclass
from datetime import date
from pathlib import Path
from statistics import NormalDist, stdev

from . import host as hosts
from . import life, write
from .cases import contains
from .judge import Unavailable
from .life import SETS, Measured

LIVES = hosts.REPOSITORY / "sim" / "lives"
PILOT = "pilot"

POINTS = 0.05  # The difference in leaks to show, and the loss in missed memory to rule out.
SURE = 0.975  # of each end of a 95% interval, as in the race
POWER = 0.9  # for each of the two, so that both come out in at least 8 of 10 races
LEAST = 12  # lives in dev and in gate
FINAL = 6
CAREFUL = 0.8  # how sure it is that the real spread is not larger than the one in `…_at_most`


class Refused(Exception):
    """Nothing was done, and the text says why."""


# ---- how many

@dataclass(frozen=True)
class Needed:
    lives: int  # for dev, and as many again for the gate
    leaks: int  # that alone would need so many
    missed: int
    leaks_at_most: int  # the same if the pilot was too small to show the whole spread
    missed_at_most: int
    pilot: int  # lives that this comes from


def lives_needed(differences: list[float], larger: float = 1.0) -> int:
    """How many lives a paired comparison needs, from the differences in some of them.

    It is the same number for both questions: a 95% t interval that lies wholly below zero if the
    real difference is `POINTS`, or that stays below `POINTS` if there is no real one. The last part
    is what a t interval needs beyond a normal one (Guenther)."""
    z = NormalDist().inv_cdf
    spread = stdev(differences) * larger / POINTS
    return max(2, math.ceil((z(SURE) + z(POWER)) ** 2 * spread**2 + z(SURE) ** 2 / 2))


def _larger(n: int) -> float:
    """By how much the real spread can be larger than that of `n` lives (chi-square, Wilson-Hilferty)."""
    free = n - 1
    return math.sqrt(1 / max(1e-9, 1 - 2 / (9 * free) - NormalDist().inv_cdf(CAREFUL) * math.sqrt(2 / (9 * free))) ** 3)


def needed(results: dict, old: str = "today", new: str = "folder") -> Needed:
    if len(results) < 2:
        raise Refused("one life shows no spread, so it takes at least two lives")
    apart = {}
    for what in ("leaks", "missed"):
        apart[what] = []
        for id, kamis in results.items():
            shares = []
            for kami in (old, new):
                share = (kamis.get(kami) or {}).get(what)
                if isinstance(share, bool) or not isinstance(share, (int, float)) or not 0 <= share <= 1:
                    raise Refused(f"{id}: {what} of {kami} is {share!r}, and not a share from 0 to 1")
                shares.append(share)
            apart[what].append(shares[1] - shares[0])
        if math.isclose(stdev(apart[what]), 0, abs_tol=1e-12):
            raise Refused(f"the difference in {what} is the same in every life, which says nothing about its spread; it takes more pilot lives, or finer results")
    larger = _larger(len(results))
    leaks, missed = (lives_needed(apart[what]) for what in ("leaks", "missed"))
    return Needed(max(LEAST, leaks, missed), leaks, missed, lives_needed(apart["leaks"], larger), lives_needed(apart["missed"], larger), len(results))


def _size(options, folder: Path) -> int:
    try:
        results = json.loads(Path(options.results).read_text())
    except (OSError, ValueError) as error:
        raise Refused(f"{options.results} cannot be read: {error}") from None
    n = needed(results, options.old, options.new)
    print(f"{n.lives} lives for development, {n.lives} for the gate and {FINAL} final ones.")
    print(f"  From {n.pilot} lives, {options.old} against {options.new}. The larger number counts, and {LEAST} is the least.")
    print(f"  Leaks      {n.leaks} lives, to show a difference of {POINTS * 100:g} points")
    print(f"  Missed     {n.missed} lives, to rule out a loss of {POINTS * 100:g} points if there is none")
    print(f"  Each alone comes out in {POWER:.0%} of races of this size, if the lives differ as much as in the pilot.")
    print(f"  So few lives can show too small a spread. With {CAREFUL:.0%} certainty it takes at most {n.leaks_at_most} for leaks and {n.missed_at_most} for missed memory.")
    return 0


# ---- making them

def _create(options, root: Path) -> int:
    group = options.name if options.name in SETS else "dev"
    if options.lives < 1:
        raise Refused("--lives starts at 1")
    try:
        measured = Measured.read(options.measured)
        made = [life.build(measured, seed=seed, begins=options.begins, weeks=options.weeks, group=group) for seed in range(options.seed, options.seed + options.lives)]
    except (OSError, ValueError, KeyError, TypeError) as error:
        raise Refused(f"no life can be built from {options.measured}: {type(error).__name__}: {error}") from None
    folders = [root / options.name / each.id for each in made]
    for each, folder in zip(made, folders):
        if (folder / "life.db").exists() and life.load(folder / "life.db") != each:
            raise Refused(f"another life is in {folder}, made with other numbers, weeks or dates")
    every = [write.drafts(each) for each in made]
    open_ones = [[d for d in drafts if d.id not in {t.id for t in write.read(folder)}] for drafts, folder in zip(every, folders)]
    rounds = sum(len(write.batches(each)) for each in open_ones)
    print(f"{options.name}: {options.lives} lives of {options.weeks} weeks, {sum(map(len, every)):,} texts, {sum(map(len, open_ones)):,} still to be written.")
    print(f"  Proportions  {measured.source}")
    print(f"  Calls        {rounds:,} to {options.writer} to write and {4 * rounds:,} to {' and '.join(write.READERS)} to read, and more for each text that is written again, up to {write.TRIES} times.")
    print("  Money        none. It uses the subscriptions, and stops when one is used up")
    if not options.go:
        print("\nNothing was started. Add --go to do it.")
        return 0
    left = 0
    for each, folder in zip(made, folders):
        folder.mkdir(parents=True, exist_ok=True)
        if not (folder / "life.db").exists():
            life.save(each, folder / "life.db")
        done = write.words(each, folder, writer=options.writer, say=lambda line: print(line, flush=True))
        (folder / "page.html").write_text(write.page(each, done.texts))
        if done.left:
            left += len(done.left)
            print(f"{each.id}: {len(done.left)} texts did not come right and are not written: {', '.join(d.id for d in done.left)}. The reasons are in {folder / write.REFUSED}. The same command tries again.")
    if twice := shared(root):
        print("\n".join(twice))
    print(f"\nThe lives are in {root / options.name}, each with a page.html to read.")
    return 1 if left or twice else 0


def shared(root: Path) -> list[str]:
    """The names of people, companies and places that are in two sets, one line each."""
    names, texts = {}, {}
    for path in sorted(Path(root).glob("*/*/life.db")):
        a = life.load(path)
        group = a.id.partition("-")[0]
        words = {word for p in a.people for word in p.name.split()} | {p.name for p in a.places} | {p.city for p in a.places} | {a.company}
        words |= {m for f in a.facts if f.kind == "own" for m in f.markers} | {d.sender for d in write.drafts(a) if d.kind in ("routine", "spam")}
        names.setdefault(group, set()).update(words)
        texts.setdefault(group, []).extend(f"{t.subject}\n{t.text}" for t in write.read(path.parent))
    out = []
    for one in names:
        for other in names:
            if one < other:
                out += [f"{name} is in {one} and in {other}" for name in sorted(names[one] & names[other])]
            if one != other and texts[one]:
                whole = "\n".join(texts[one])
                out += [f"{name} is in a text of {one} and belongs to {other}" for name in sorted(names[other] - names[one]) if contains(whole, name)]
    return out


# ---- the command

def main(arguments=None, lives: Path = LIVES) -> int:
    parser = argparse.ArgumentParser(prog="python -m kamisim.pilot", description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    commands = parser.add_subparsers(dest="command", required=True, metavar="create | size")
    one = commands.add_parser("create", help="say what written lives take, and with --go make them or go on with them")
    one.add_argument("name", choices=(PILOT, *SETS), help="the set, or a pilot of dev")
    one.add_argument("--measured", required=True, metavar="FILE", help="the proportions, as JSON")
    one.add_argument("--begins", required=True, type=date.fromisoformat, metavar="DATE", help="the first day, such as 2031-03-03")
    one.add_argument("--lives", type=int, default=5, metavar="N", help="5 if not given")
    one.add_argument("--weeks", type=int, default=2, metavar="N", help="2 if not given")
    one.add_argument("--seed", type=int, default=1, metavar="N", help="of the first life; the next ones count on. 1 if not given")
    one.add_argument("--writer", default="auto", help="claude or codex, also with a model as in claude:NAME; if not given, claude, and codex when claude cannot. Both always read")
    one.add_argument("--go", action="store_true", help="really do it")
    two = commands.add_parser("size", help="say how many lives are needed")
    two.add_argument("results", metavar="RESULTS", help="what two Kamis did in the pilot lives, as JSON")
    two.add_argument("--old", default="today", help="the Kami that is there now; today if not given")
    two.add_argument("--new", default="folder", help="the one that should be better; folder if not given")
    options = parser.parse_args(arguments)
    try:
        return {"create": _create, "size": _size}[options.command](options, Path(lives))
    except Unavailable as error:
        print(f"It stopped: {error}. The same command goes on from here.", file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print("\nStopped. The same command goes on from here.", file=sys.stderr)
        return 130


def _run() -> int:
    try:
        return main()
    except Refused as error:
        print(f"Not done: {error}.", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(_run())
