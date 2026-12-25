"""Measures how well a build of Kami uses what it knows, on the written cases.

    uv run python -m kamisim score NAME --model-address https://… --model … --key-variable … \\
        --price-in 3 --price-out 15 --limit-tokens 20000000

says what that takes: tokens, money and time. The same with `--go` does it. The report is then in
runs/NAME/report.md. After a stop, the same command goes on where it was.

`--practice` does everything with a model that only repeats what it is told. It costs nothing and
shows whether the way through works. `report NAME` writes the report again.

The key of the model is read from the variable that you name, and from nowhere else.
"""

from __future__ import annotations

import argparse
import fcntl
import hashlib
import os
import shutil
import subprocess
import sys
from functools import partial
from pathlib import Path

from . import cases, estimate, judge, score
from . import host as hosts
from .host import RealModel, ScriptedModel, plain_answer
from .report import Results, report
from .run import RUNS, STOPPED, TIMES, Measurement, Refused, Runner

# Measured on a Mac with ten cores and 16 GB that others used too, with a model that thinks for three
# seconds: a run took 6.4 s alone, 6.7 s beside three others, 7.3 s beside seven and 8.5 s beside
# eleven. A Host takes about 60 MB. More than eight would spoil the times in the report.
SIDE_BY_SIDE = 8


def main(arguments=None, runs=RUNS) -> int:
    options = _options(arguments)
    try:
        return {"score": _score, "report": _report}[options.command](options, Path(runs))
    except (Refused, judge.Unavailable) as error:
        print(f"Not done: {error}.", file=sys.stderr)
        return 2
    except KeyboardInterrupt:
        print("\nStopped. The same command goes on from here.", file=sys.stderr)
        return 130


def _options(arguments):
    parser = argparse.ArgumentParser(prog="python -m kamisim", description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    commands = parser.add_subparsers(dest="command", required=True, metavar="score | report")
    one = commands.add_parser("score", help="say what a measurement takes, and with --go do it or go on with it")
    one.add_argument("name", help="of the measurement: small letters, digits, hyphens")
    one.add_argument("--go", action="store_true", help="really do it")
    model = one.add_argument_group("the model that Kami uses")
    model.add_argument("--practice", action="store_true", help="no real model, and no cost")
    model.add_argument("--model-address", help="such as https://api.example.com/v1")
    model.add_argument("--model", help="its name at the provider")
    model.add_argument("--key-variable", metavar="NAME", help="the name of the environment variable that holds the key, not the key")
    model.add_argument("--protocol", choices=("responses", "anthropic_messages"), default="responses")
    model.add_argument("--effort", default="")
    model.add_argument("--price-in", type=float, metavar="DOLLARS", help="for a million tokens")
    model.add_argument("--price-out", type=float, metavar="DOLLARS")
    model.add_argument("--price-cached", type=float, metavar="DOLLARS", help="for a million that the provider still had; as --price-in if not given")
    size = one.add_argument_group("how much")
    size.add_argument("--limit-tokens", type=int, metavar="N", help="for all runs of this measurement together; it stops before it")
    size.add_argument("--cases", type=_list, help="ids of pairs, with commas; all if not given")
    size.add_argument("--families", type=_list, help=f"of {', '.join(cases.FAMILIES)}")
    size.add_argument("--accounts", type=_list, default=list(TIMES), help=f"of {', '.join(TIMES)}")
    size.add_argument("--times", type=int, help=f"runs of each case in each account; {TIMES['today']} if not given, and {TIMES['without']} without the one fact")
    size.add_argument("--side-by-side", type=int, default=SIDE_BY_SIDE, metavar="N")
    size.add_argument("--commit", help="measure the Kami of this commit or tag, not of the files here")
    two = commands.add_parser("report", help="write the report again")
    two.add_argument("name")
    for each in (one, two):
        each.add_argument("--judge", default="claude", help=f"{' or '.join(judge.PROGRAMS)}, also with a model as in claude:NAME")
    one.add_argument("--judge-calls", type=int, default=0, metavar="N", help="how often the judge may be asked in all; 0 leaves it out for now")
    return parser.parse_args(arguments)


def _list(text):
    return [part.strip() for part in text.split(",") if part.strip()]


# ---- the two commands

def _score(options, runs: Path) -> int:
    folder = runs / options.name
    model = _model(options)
    if options.side_by_side < 1 or (options.times is not None and options.times < 1):
        raise Refused("--side-by-side and --times start at 1")
    build, binary = _build(options, folder)
    times = {account: TIMES[account] if options.times is None else min(options.times, TIMES[account]) if account == "without" else options.times for account in _accounts(options)}
    measurement = Measurement(folder, {"build": build, "model": model, "cases": _chosen(options), "times": times})
    prices = None if options.practice else estimate.Prices(options.price_in, options.price_out, options.price_cached)
    _say_what_it_takes(measurement, estimate.expect(measurement, estimate.request_size(binary), options.side_by_side, prices), options)
    if not options.go:
        print("\nNothing was started. Add --go to do it.")
        return 0

    key = "" if options.practice else _key(options)
    def make_model(job):
        if options.practice:
            return ScriptedModel(plain_answer)
        return RealModel(options.model_address, key, options.model, options.protocol, options.effort)

    folder.mkdir(parents=True, exist_ok=True)
    if not (folder / "host").exists():
        shutil.copy2(binary, folder / "host")  # To go on with, whatever happens to the files here meanwhile.
    limit = options.limit_tokens or sys.maxsize
    ended = Runner(measurement, make_model, binary=folder / "host", side_by_side=options.side_by_side, limit=limit, say=partial(print, flush=True)).run()
    if ended:
        print(f"\nIt stopped: {ended}. The same command goes on from here.")
    if ended != STOPPED:
        _ask_the_judge(measurement, options)
    _write_report(measurement, options)
    return 1 if ended else 0


def _report(options, runs: Path) -> int:
    _write_report(Measurement.open(runs / options.name), options)
    return 0


def _bench(measurement, options) -> judge.Bench:
    try:
        ask = judge.program(options.judge)
    except ValueError as error:
        raise Refused(str(error)) from None
    return judge.Bench(ask.name, ask, measurement.folder, getattr(options, "judge_calls", 0))


def _ask_the_judge(measurement, options):
    bench = _bench(measurement, options)
    if not options.judge_calls:
        print("The judge was not asked. Give --judge-calls to ask it.")
        return
    try:
        ask_everything(bench, measurement)
    except judge.Unavailable as error:
        print(f"The judge has not finished: {error}. The same command goes on from here.")


def ask_everything(bench: judge.Bench, measurement: Measurement):
    """Everything that a judge has to read, of all accounts together and mixed."""
    items = []
    for job in measurement.jobs:
        steps = (measurement.result(job) or {"steps": []})["steps"]
        items += filter(None, (score.questions(job.case, steps, index) for index in range(len(steps))))
    bench.try_clear()
    if bench.fit and items:
        bench.put(items)
        bench.try_again(items)


def _write_report(measurement, options):
    path = measurement.folder / "report.md"
    path.write_text(report(Results(measurement, _bench(measurement, options))))
    print(f"The report is in {path}")


# ---- what is asked for

def _model(options) -> dict:
    given = {"--model-address": options.model_address, "--model": options.model, "--key-variable": options.key_variable, "--price-in": options.price_in,
             "--price-out": options.price_out, "--limit-tokens": options.limit_tokens}
    if options.practice:
        if any(value is not None for name, value in given.items() if name != "--limit-tokens"):
            raise Refused("--practice uses no real model, so it goes with none of its options")
        return {"name": "practice"}
    if missing := [name for name, value in given.items() if value is None]:
        raise Refused(f"a real model needs {', '.join(missing)} too. --practice works without one")
    return {"name": options.model, "address": options.model_address, "protocol": options.protocol, "effort": options.effort}


def _key(options) -> str:
    key = os.environ.get(options.key_variable)
    if not key:
        raise Refused(f"the variable {options.key_variable} is not set")
    return key


def _accounts(options) -> list[str]:
    if unknown := [a for a in options.accounts if a not in TIMES]:
        raise Refused(f"there is no account {', '.join(unknown)}; there are {', '.join(TIMES)}")
    return [a for a in TIMES if a in options.accounts]


def _chosen(options) -> list[str]:
    pairs = cases.load_pairs()
    if unknown := [f for f in options.families or [] if f not in cases.FAMILIES]:
        raise Refused(f"there is no family {', '.join(unknown)}; there are {', '.join(cases.FAMILIES)}")
    chosen = [p.id for p in pairs if (not options.families or p.family in options.families) and (not options.cases or p.id in options.cases)]
    if unknown := [id for id in options.cases or [] if id not in {p.id for p in pairs}]:
        raise Refused(f"there is no pair {', '.join(unknown)}")
    if not chosen:
        raise Refused("no case fits")
    return chosen


def _build(options, folder: Path) -> tuple[dict, Path]:
    """What is measured, and its program. A measurement keeps the program that it began with."""
    kept = folder / "host"
    if kept.exists() and (folder / "plan.json").exists():
        build = Measurement.open(folder).plan["build"]
        if options.commit and _commit(options.commit)[:12] not in build["name"]:
            raise Refused(f"{folder.name} measures {build['name']}, and not {options.commit}")
        return build, kept
    if options.commit:
        commit = _commit(options.commit)
        binary, name = build_commit(commit), f"commit {commit[:12]} ({options.commit})"
    else:
        changed = _git("status", "--porcelain", "--", "cmd", "harness", "internal", "thirdparty", "go.mod", "go.sum")
        binary, name = hosts.build(), f"the files here, on commit {_commit('HEAD')[:12]}{' with changes that are in no commit' if changed else ''}"
    with open(binary, "rb") as file:
        return {"name": name, "binary": hashlib.file_digest(file, "sha256").hexdigest()[:16]}, binary


def _git(*arguments) -> str:
    done = subprocess.run(["git", *arguments], cwd=hosts.REPOSITORY, capture_output=True, text=True)
    if done.returncode:
        raise Refused(f"git {arguments[0]} failed: {done.stderr.strip()}")
    return done.stdout.strip()


def _commit(name: str) -> str:
    return _git("rev-parse", "--verify", "--end-of-options", f"{name}^{{commit}}")


def build_commit(name: str) -> Path:
    """The program of a commit, from its files alone: without git and without anything unsaved."""
    commit = _commit(name)
    folder = hosts.CACHE / "exports" / commit[:12]  # Always the same place, so Go knows what it has built.
    folder.parent.mkdir(parents=True, exist_ok=True)
    with open(folder.parent / "lock", "w") as turn:
        fcntl.flock(turn, fcntl.LOCK_EX)
        shutil.rmtree(folder, ignore_errors=True)  # Of a program that was killed.
        folder.mkdir()
        try:
            packed = folder.with_suffix(".tar")
            _git("archive", "--format=tar", "-o", str(packed), commit)
            subprocess.run(["tar", "-xf", str(packed), "-C", str(folder)], check=True)
            packed.unlink()
            return hosts.build(folder)
        finally:
            shutil.rmtree(folder, ignore_errors=True)


def _say_what_it_takes(measurement, expected: estimate.Expected, options):
    def span(ends, form):
        return f"{form.format(ends[0])} to {form.format(ends[1])}"
    done = len(measurement.jobs) - expected.runs
    print(f"{measurement.folder.name}: {len(measurement.plan['cases'])} pairs of cases, {len(measurement.jobs):,} runs" + (f", {done:,} of them done." if done else "."))
    print(f"  Kami       {measurement.plan['build']['name']}")
    print(f"  Model      {measurement.plan['model']['name']}")
    if options.practice:
        print("  Tokens     none that cost anything")
    else:
        print(f"  Tokens     {span([round(n, -5) for n in expected.tokens], '{:,}')} still to come, {measurement.spent():,} used. The limit is {options.limit_tokens:,}.")
        print(f"  Money      {span(expected.dollars, '${:,.2f}')} still to come" + ("" if options.price_cached is not None else ", without what the provider takes off for repeated text"))
        print(f"  Time       {span(expected.hours, '{:.1f}')} hours with {options.side_by_side} side by side")
        if expected.tokens[1] > options.limit_tokens - measurement.spent():
            print("  It may stop at the limit before everything is done.")
    ask = _bench(measurement, options).ask
    print(f"  Judge      about {expected.judge_calls:,} calls of {ask.name} in all, {expected.judge_calls * ask.a_call:,} tokens, from its own sign-in on this computer. Allowed are {options.judge_calls:,} calls.")
    print("  This is " + (f"from {expected.from_runs:,} finished runs." if expected.from_runs else "a guess from the size of a request. After some runs, the same command knows it better."))


if __name__ == "__main__":
    raise SystemExit(main())
