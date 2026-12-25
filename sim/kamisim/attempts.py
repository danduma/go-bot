"""Which model was asked for what, one line for each call, so that models can be compared.

    with about(file=folder / FILE, role="user", run="smoke~1", turn=3):
        ...                                   # Every program that is asked in here adds a line.
    summary(read(folder / FILE))              # by role and model

The file lies beside the results of its run. A line has the names, numbers and reasons below, and
never a prompt, an answer or what a program complained about.

    role       kami, user or judge
    run        of a measurement, a comparison or an exercise
    case       the written case, the goal of a made-up life, or the real moment or days
    turn       the step of a case; in an exercise, the place of the owner's message in talk.json
    requested  the program and the model that it was told to use
    reported   the model that the program says has answered; null if it does not say. codex never does
    fallback   for whom it was asked instead, and what was wrong there; null if it was the first choice
    called     whether the program was started for it, or known before to be no use
    result     ok, no_answer (nothing that can be used), quota (used up, or credits could pay),
               unknown (it does not say how much is used), no_subscription, timeout, missing,
               stopped or failed; else the name of an error
    seconds    of the program, from start to end
    tokens     null if it got no answer

Kami's lines also have a `purpose` (chat, title, …), the owner's an `attempt`, and the judge's an
`attempt` and the `round` and `call` by which its own file knows them. A call of the judge is about
several runs at once, so in a measurement it names none.
"""

from __future__ import annotations

import json
import threading
from collections import Counter
from contextlib import contextmanager
from contextvars import ContextVar
from datetime import datetime, timezone
from pathlib import Path
from statistics import median

FILE = "models.jsonl"

_about: ContextVar[dict] = ContextVar("about", default={})
_writing = threading.Lock()


@contextmanager
def about(**known):
    """What is known of the calls in this block. A new thread begins without it."""
    before = _about.set(_about.get() | known)
    try:
        yield
    finally:
        _about.reset(before)


def why(error: BaseException) -> str:
    return getattr(error, "kind", type(error).__name__)


def instead_of(name: str, error: BaseException) -> dict:
    """For `about(fallback=…)`."""
    return {"from": name, "why": why(error)}


def note(**attempt):
    """Adds a line, if this belongs to a run that keeps them."""
    known = dict(_about.get())
    if not (file := known.pop("file", None)):
        return
    line = {"at": datetime.now(timezone.utc).isoformat(timespec="seconds"), **dict.fromkeys(("role", "run", "case", "turn", "fallback")), **known, **attempt}
    with _writing:
        Path(file).parent.mkdir(parents=True, exist_ok=True)
        with open(file, "a") as lines:
            lines.write(json.dumps(line, ensure_ascii=False) + "\n")


def read(file: Path) -> list[dict]:
    found = []
    for line in Path(file).read_text().splitlines():
        try:
            found.append(json.loads(line))
        except ValueError:
            pass  # Cut off when the computer or the program was stopped.
    return found


def summary(lines: list[dict]) -> list[dict]:
    """One row for each role and model. `seconds` is the middle one of the calls that got an answer."""
    groups: dict[tuple, list[dict]] = {}
    for line in lines:
        groups.setdefault((line["role"] or "", line["requested"], line["reported"] or "", line["effort"]), []).append(line)
    rows = []
    for (role, requested, reported, effort), each in sorted(groups.items()):
        good = [line for line in each if line["result"] == "ok"]
        rows.append({"role": role, "requested": requested, "reported": reported or None, "effort": effort,
                     "attempts": len(each), "called": sum(line["called"] for line in each), "ok": len(good), "fallbacks": sum(bool(line["fallback"]) for line in each),
                     "wrong": dict(Counter(line["result"] for line in each if line["result"] != "ok")),
                     "seconds": median(line["seconds"] for line in good) if good else None, "tokens": sum((line["tokens"] or {}).get("total", 0) for line in each)})
    return rows


def table(lines: list[dict]) -> str:
    rows = [("role", "model", "effort", "called", "ok", "instead", "seconds", "tokens", "what went wrong")]
    for row in summary(lines):
        rows.append((row["role"], row["reported"] or f"{row['requested'].partition(':')[2]} (requested)", row["effort"], str(row["called"]), str(row["ok"]), str(row["fallbacks"]),
                     "" if row["seconds"] is None else f"{row['seconds']:.1f}", f"{row['tokens']:,}", ", ".join(f"{name} {count}" for name, count in row["wrong"].items())))
    widths = [max(map(len, column)) for column in zip(*rows)]
    return "\n".join("  ".join(cell.ljust(width) for cell, width in zip(row, widths)).rstrip() for row in rows)
