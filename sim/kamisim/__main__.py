"""Measures how well a build of Kami uses what it knows, on the written cases.

    uv run python -m kamisim score NAME --cli claude:claude-opus-5-6 --limit-tokens 20000000

says what that takes: tokens and time. The same with `--go` does it. The report is then in
runs/NAME/report.md. After a stop, the same command goes on where it was.

`--practice` does everything with a model that only repeats what it is told. It costs nothing and
shows whether the way through works. `report NAME` writes the report again.

Kami's model and the judge are the `claude` and `codex` programs of this computer, on the owner's
subscriptions (cli.py). There is no way to use a key or to pay for a call. When a plan is used up,
the measurement stops and goes on later.

    uv run python -m kamisim exercise smoke --go

is the small trial of all three roles: a simulated owner with a made-up life talks with Kami on a real
Host, and the judge is asked once about the answers. The talk and the record of every model call are
then in runs/smoke~1/, the next time in runs/smoke~2/. `models NAME` compares the models of all
runs of that name, also of a measurement.
"""

from __future__ import annotations

import argparse
import fcntl
import json
import re
import shutil
import subprocess
import sys
from functools import partial
from pathlib import Path

from . import attempts, cases, cli, estimate, judge, score, user
from . import host as hosts
from .host import ScriptedModel, plain_answer
from .play import Limits
from .report import Results, report
from .run import RUNS, STOPPED, TIMES, Measurement, Refused, Runner, binary_of

# Measured on a Mac with ten cores and 16 GB that others used too, with a model that thinks for three
# seconds: a run took 6.4 s alone, 6.7 s beside three others, 7.3 s beside seven and 8.5 s beside
# eleven. A Host takes about 60 MB. More than eight would spoil the times in the report.
SIDE_BY_SIDE = 8
# Each `claude` or `codex` that answers takes a few hundred MB more.
PROGRAMS_SIDE_BY_SIDE = 2
# A program takes longer to answer than a provider, and a mail can need fifteen answers.
PATIENCE = 1800.0

# The exercise is to stay small. The calls to the judge are for one question list, and leave room for
# a program that fails.
TURNS = 2
KAMI_CALLS = 20
EXERCISE_JUDGE_CALLS = 4


def main(arguments=None, runs=RUNS) -> int:
    options = _options(arguments)
    try:
        return {"score": _score, "report": _report, "exercise": _exercise, "models": _models}[options.command](options, Path(runs))
    except (Refused, judge.Unavailable) as error:
        print(f"Not done: {error}.", file=sys.stderr)
        return 2
    except KeyboardInterrupt:
        print("\nStopped. The same command goes on from here.", file=sys.stderr)
        return 130


def _options(arguments):
    parser = argparse.ArgumentParser(prog="python -m kamisim", description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    commands = parser.add_subparsers(dest="command", required=True, metavar="score | report | exercise | models")
    one = commands.add_parser("score", help="say what a measurement takes, and with --go do it or go on with it")
    one.add_argument("name", help="of the measurement: small letters, digits, hyphens")
    one.add_argument("--go", action="store_true", help="really do it")
    model = one.add_argument_group("the model that Kami uses")
    model.add_argument("--practice", action="store_true", help="no real model, and no cost")
    model.add_argument("--cli", metavar="PROGRAM:MODEL", help="claude:claude-opus-5-6 or codex:gpt-6.1-sol, on the subscription that this computer is signed in with")
    model.add_argument("--effort", default=cli.EFFORT, help=f"{cli.EFFORT} if not given")
    size = one.add_argument_group("how much")
    size.add_argument("--limit-tokens", type=int, metavar="N", help="for all runs of this measurement together; it stops before it")
    size.add_argument("--cases", type=_list, help="ids of pairs, with commas; all if not given")
    size.add_argument("--families", type=_list, help=f"of {', '.join(cases.FAMILIES)}")
    size.add_argument("--accounts", type=_list, default=list(TIMES), help=f"of {', '.join(TIMES)}")
    size.add_argument("--times", type=int, help=f"runs of each case in each account; {TIMES['today']} if not given, and {TIMES['without']} without the one fact")
    size.add_argument("--side-by-side", type=int, metavar="N", help=f"{PROGRAMS_SIDE_BY_SIDE} if not given, and {SIDE_BY_SIDE} with --practice")
    size.add_argument("--commit", help="measure the Kami of this commit or tag, not of the files here")
    two = commands.add_parser("report", help="write the report again")
    two.add_argument("name")
    three = commands.add_parser("exercise", help="say what a short talk with a simulated owner takes, and with --go have it")
    three.add_argument("name", help="of the exercise: small letters, digits, hyphens")
    three.add_argument("--go", action="store_true", help="really do it")
    for role, about in {"owner": "words what the simulated owner says", "kami": "is Kami's model"}.items():
        three.add_argument(f"--{role}", default="auto", metavar="PROGRAM", help=f"{about}: {' or '.join(cli.PROGRAMS)}, also with a model; if not given, claude, and codex when claude cannot")
    three.add_argument("--turns", type=int, default=TURNS, help=f"messages of the owner; {TURNS} if not given")
    three.add_argument("--seed", type=int, default=0, help="another one is another talk")
    three.add_argument("--host", type=Path, metavar="FILE", help="a simulated Host that is built already; if not given, the files here are built")
    four = commands.add_parser("models", help="compare the models that were asked, by role")
    four.add_argument("name", help="of a measurement or an exercise")
    for each in (one, two, three):
        each.add_argument("--judge", default="auto", help=f"{' or '.join(cli.PROGRAMS)}, also with a model as in claude:NAME; if not given, claude, and codex when claude cannot")
    one.add_argument("--judge-calls", type=int, default=0, metavar="N", help="how often the judge may be asked in all; 0 leaves it out for now")
    options = parser.parse_args(arguments)
    if options.command == "score" and options.side_by_side is None:
        options.side_by_side = SIDE_BY_SIDE if options.practice else PROGRAMS_SIDE_BY_SIDE
    return options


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
    _say_what_it_takes(measurement, estimate.expect(measurement, estimate.request_size(binary), options.side_by_side), options)
    if not options.go:
        print("\nNothing was started. Add --go to do it.")
        return 0

    def make_model(job):
        return ScriptedModel(plain_answer) if options.practice else cli.CLIModel(options.cli, options.effort)

    with measurement.alone():
        measurement.begin(binary)
        limit = sys.maxsize if options.limit_tokens is None else options.limit_tokens
        limits = Limits() if options.practice else Limits(patience=PATIENCE)
        ended = Runner(measurement, make_model, side_by_side=options.side_by_side, limit=limit, limits=limits, say=partial(print, flush=True)).run()
        if ended:
            print(f"\nIt stopped: {ended}. The same command goes on from here.")
        if ended != STOPPED:
            _ask_the_judge(measurement, options)
        _write_report(measurement, options)
    return 1 if ended else 0


def _report(options, runs: Path) -> int:
    _write_report(Measurement.open(runs / options.name), options)
    return 0


def _exercise(options, runs: Path) -> int:
    if not re.fullmatch(r"[a-z0-9][a-z0-9-]{0,39}", options.name) or options.turns < 1:
        raise Refused("a name is made of small letters, digits and hyphens, and --turns starts at 1")
    try:
        asked = {role: " or ".join(program.name for program in cli.programs(getattr(options, role))) for role in ("owner", "kami", "judge")}
    except ValueError as error:
        raise Refused(str(error)) from None
    print(f"{options.name}: a talk of {options.turns} messages from a made-up owner. It uses the subscription, and never a key or credits.")
    # The owner's words are tried twice. A question of Kami's can need some more.
    print(f"  Owner      {asked['owner']}, about {2 * options.turns} calls at most\n  Kami       {asked['kami']}, {KAMI_CALLS} calls at most\n  Judge      {asked['judge']}, 1 call, and {EXERCISE_JUDGE_CALLS} at most if a program fails")
    if not options.go:
        print("\nNothing was started. Add --go to do it.")
        return 0
    folder = next(path for n in range(1, 10_000) if not (path := runs / f"{options.name}~{n}").exists())
    folder.mkdir(parents=True)
    talk = user.exercise(options.owner, options.kami, seed=options.seed, turns=options.turns, binary=options.host, folder=folder, calls=KAMI_CALLS)
    saved = folder / "talk.json"
    _save(saved, talk.record() | {"judged": []})  # Before the judge, who can fail too.
    failed = f"The talk broke off: {talk.broken}" if talk.broken else ""
    items = _to_judge(talk)
    try:
        if items:
            with attempts.about(run=folder.name):
                bench = judge.first_that_can(judge.benches(options.judge, folder, EXERCISE_JUDGE_CALLS), lambda bench: bench.put(items))
            _save(saved, talk.record() | {"judged": [{"judge": bench.name, "ask": ask, "answer": answer.yes, "quote": answer.quote, "why": answer.why} for each in items for ask, answer in bench.answers(each).items()]})
        else:
            failed = failed or "Kami answered nothing, so there was nothing to ask the judge"
    except judge.Unavailable as error:
        failed = "; ".join(filter(None, [failed, f"The judge did not answer: {error}"]))
    if (folder / attempts.FILE).exists():
        print(f"\n{attempts.table(attempts.read(folder / attempts.FILE))}")
    print(f"\nThe talk is in {saved}, and every call to a model in {folder / attempts.FILE}")
    if failed:
        print(f"Not done: {failed}.", file=sys.stderr)
    return 1 if failed else 0


def _save(path: Path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=1))


def _to_judge(talk: user.Talk) -> list[judge.Item]:
    """Kami's replies, each with the message before it. As many as fit in one call.

    This tries the judge out. It has not read the clear texts, so its answers are no score."""
    pairs = [(one, two) for one, two in zip(talk.turns, talk.turns[1:]) if one.who == "owner" and two.kind == "reply" and two.text]
    return [judge.item(f"The owner of an assistant wrote to it:\n{one.text}", {"answer": two.text}, [score.ANSWERS]) for one, two in pairs][:judge.BATCH]


def _models(options, runs: Path) -> int:
    files = [path for folder in (options.name, f"{options.name}~*") for path in sorted(runs.glob(f"{folder}/{attempts.FILE}"))]
    if not files:
        raise Refused(f"there is no record of model calls of {options.name}")
    print(attempts.table([line for path in files for line in attempts.read(path)]))
    return 0


def _benches(measurement, options) -> list[judge.Bench]:
    """The judges, and first the one whose answers count."""
    try:
        return judge.benches(options.judge, measurement.folder, getattr(options, "judge_calls", 0))
    except ValueError as error:
        raise Refused(str(error)) from None


def _ask_the_judge(measurement, options):
    if not options.judge_calls:
        print("The judge was not asked. Give --judge-calls to ask it.")
        return
    try:
        judge.first_that_can(_benches(measurement, options), partial(ask_everything, measurement=measurement))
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
    path.write_text(report(Results(measurement, _benches(measurement, options)[0])))
    print(f"The report is in {path}")


# ---- what is asked for

def _model(options) -> dict:
    if options.practice:
        if options.cli:
            raise Refused("--practice uses no real model, so it does not go with --cli")
        return {"name": "practice"}
    if missing := [name for name, value in {"--cli": options.cli, "--limit-tokens": options.limit_tokens}.items() if value is None]:
        raise Refused(f"a real model needs {', '.join(missing)} too. --practice works without one")
    return one_model(options.cli, options.effort)


def one_model(name: str, effort: str) -> dict:
    """The model of a measurement. It is the same to the end, so none takes over from another."""
    try:
        program, *others = cli.programs(name, effort)
    except ValueError as error:
        raise Refused(str(error)) from None
    if others:
        raise Refused("a measurement is of one model, so --cli names one program")
    return {"name": program.name, "effort": effort}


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
    if (folder / "plan.json").exists():
        begun = Measurement.open(folder)
        begun.check()
        build, kept = begun.plan["build"], begun.host
        if options.commit and _commit(options.commit)[:12] not in build["name"]:
            raise Refused(f"{folder.name} measures {build['name']}, and not {options.commit}")
        return build, kept
    if options.commit:
        commit = _commit(options.commit)
        binary, name = build_commit(commit), f"commit {commit[:12]} ({options.commit})"
    else:
        changed = _git("status", "--porcelain", "--", "cmd", "harness", "internal", "thirdparty", "go.mod", "go.sum")
        binary, name = hosts.build(), f"the files here, on commit {_commit('HEAD')[:12]}{' with changes that are in no commit' if changed else ''}"
    return {"name": name, "binary": binary_of(binary)}, binary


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
        print("  Money      none. It uses the subscription, and stops when that is used up")
        print(f"  Time       {span(expected.hours, '{:.1f}')} hours with {options.side_by_side} side by side")
        if expected.tokens[1] > options.limit_tokens - measurement.spent():
            print("  It may stop at the limit before everything is done.")
    ask = _benches(measurement, options)[0].ask
    print(f"  Judge      about {expected.judge_calls:,} calls of {ask.name} in all, {expected.judge_calls * ask.a_call:,} tokens, from its own sign-in on this computer. Allowed are {options.judge_calls:,} calls.")
    print("  This is " + (f"from {expected.from_runs:,} finished runs." if expected.from_runs else "a guess from the size of a request. After some runs, the same command knows it better."))


if __name__ == "__main__":
    raise SystemExit(main())
