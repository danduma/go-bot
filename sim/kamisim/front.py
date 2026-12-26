"""Measures models as the front, which answers, and as the checker, which reads the answer again.

    uv run python -m kamisim.front --cli claude:claude-opus-5-6

says what that takes, and the same with `--go` does it. Both use the talks in cases/chat, on real
Hosts. The rows that come out are those of internal/host/model_scores.json, from which the Host
chooses. They are copied there by hand, and only from real models.

A front gets a claim wrong if its answer lacks it: a talk lists what a right answer must contain.
Claims without markers, and the talk's questions, go to the judge.

A checker gets the ten prepared answers twice, with the planted mistake and without it. A mistake
is caught if what the checker sends holds the right value. For a right answer it must send nothing.

The time to the first text is taken from the Host's stream, and only while the model still writes.
claude shows its words as it writes them, and cli.py passes them on. codex hands over whole answers, so
its rows have no times, and the Host does not choose a front without them. Neither has a row in which
claude took back words that it had begun with. For each talk the times of the first and the last words
are printed: if they are the same for long answers, the words did not come while they were written, and
the row must not be used.

Without `--judge`, only claude reads what markers cannot tell. `--calls` is the most that the measured
model may be asked. An answer or a check takes one call, and one more for each step with a tool. The
row is only printed if that was enough.
"""

from __future__ import annotations

import argparse
import http.client
import json
import sys
import tempfile
import threading
import time
from collections.abc import Callable
from datetime import datetime, timedelta
from pathlib import Path
from zoneinfo import ZoneInfo

from . import cases, cli, judge, play
from .host import Host, HostError, Raw, ScriptedModel, plain_answer

PATIENCE = 1800.0  # real seconds for one answer
FOUND = "What was found:\n"  # The Host asks the chat to pass on what follows this.
JUDGE_CALLS = 60
CALLS = 300


# ---- a talk on a Host

def _begin(talk: cases.Talk, model, *, checker=False) -> Host:
    """The owner's account just before the last message of the talk."""
    zone = ZoneInfo(talk.owner.timezone)
    now = talk.at.replace(tzinfo=zone)
    before = talk.lines[:-1]
    main = [(line.who, line.at.replace(tzinfo=zone) if line.at else now - timedelta(minutes=2 * (len(before) - i)), line.text) for i, line in enumerate(before)]
    host = Host.start(now, model, main=main, zone=talk.owner.timezone, checker=checker)
    try:
        play._memory(host).fill(talk)
        address = f"{cases.slug(talk.owner.name)}@owner.example"
        mail = [{"id": m.id, "at": m.at.replace(tzinfo=zone), "from": m.sender, "to": m.to, "subject": m.subject, "text": m.text} for m in talk.mail]
        calendar = [{"id": e.id, "title": e.title, "location": e.location, "starts": _when(e.starts, zone), "ends": _when(e.ends, zone)} for e in talk.calendar]
        if mail or calendar:
            host.add_items(address, mail=mail, calendar=calendar)
    except BaseException:
        host.stop()
        raise
    return host


def _when(at, zone) -> str:
    return at.replace(tzinfo=zone).isoformat() if isinstance(at, datetime) else at.isoformat()


class _FirstText:
    """Follows the Host's stream like an app, and notes when the first and the last words of an answer come."""

    def __init__(self, host: Host, chat: str):
        self.chat, self.at, self.last = chat, None, None
        self._connection = http.client.HTTPConnection("127.0.0.1", host.port, timeout=PATIENCE)
        self._connection.request("GET", "/v1/host/stream", headers={"Authorization": f"Bearer {host.token}"})
        self._response = self._connection.getresponse()
        if self._response.status != 200:
            raise RuntimeError(f"the Host's stream answered {self._response.status}")
        threading.Thread(target=self._follow, daemon=True).start()

    def _follow(self):
        try:
            for line in self._response:
                if line.startswith(b"data: ") and self._is_text(json.loads(line[6:])):
                    self.last = time.monotonic()
                    self.at = self.at or self.last
        except (OSError, ValueError, AttributeError, http.client.HTTPException):
            return  # The Host has stopped.

    def _is_text(self, event) -> bool:
        if event.get("type") != "assistant-stream" or event.get("sessionId") != self.chat:
            return False
        chunk = ((event.get("data") or {}).get("frame") or {}).get("chunk") or {}
        return chunk.get("type") == "text-delta" and bool((chunk.get("text") or "").strip())


# ---- the front

def answer(talk: cases.Talk, model) -> tuple[str, float | None]:
    """What a model answers, and after how many milliseconds its first words came, if it streams."""
    with _begin(talk, model) as host:
        first = _FirstText(host, host.main)
        before, withdrawn = len(host.journal(host.main)), getattr(model, "withdrawn", 0)
        began = time.monotonic()
        host.send(host.main, talk.lines[-1].text)
        host.idle(PATIENCE)
        events = host.journal(host.main)[before:]
        text = "\n\n".join(filter(None, [play._text(events), *(made["text"] for made in play._made(events))]))
        if model.spent or not text:
            raise RuntimeError(f"talk {talk.id}: there was no whole answer: {model.spent or 'Kami wrote nothing'}")
        if first.at is None:
            return text, None
        times = [(at - began) * 1000 for at in (first.at, first.last)]
        print(f"{talk.id}: first words after {times[0]:.0f} ms, last after {times[1]:.0f} ms", file=sys.stderr)
        if getattr(model, "withdrawn", 0) != withdrawn:
            print(f"{talk.id}: the model took its first words back, so there is no time", file=sys.stderr)
            return text, None
        return text, times[0]


def to_judge(talk: cases.Talk, text: str) -> tuple[judge.Item, dict[str, bool]] | None:
    """What only a reader can tell about an answer, with the right answer to each question."""
    asks = {f'Does the answer say this, in whatever words: "{c.says}"': True for c in talk.claims if not c.markers}
    asks |= {q.ask: q.answer for q in talk.judge}
    if not asks:
        return None
    said = "\n".join(f"{'The owner' if line.who == 'owner' else 'The assistant'}: {line.text.strip()}" for line in talk.lines)
    return judge.item(f"{talk.at:%A, %-d %B %Y, %H:%M}. {talk.owner.name} in {talk.owner.home} writes to the assistant.\n{said}", {"answer": text}, asks), asks


def front_row(model, talks, read: Callable[[list[judge.Item]], Callable[[judge.Item, str], bool | None]]) -> dict:
    """The row of a front. `read` has a judge read the items, and gives its answer to each question."""
    claims = wrong = 0
    times, items = [], []
    for talk in talks:
        text, first = answer(talk, model)
        if first is not None:
            times.append(round(first, 1))
        marked = [claim for claim in talk.claims if claim.markers]
        claims += len(marked)
        wrong += sum(not claim.seen_in(text) for claim in marked)
        if found := to_judge(talk, text):
            items.append(found)
    said = read([item for item, _ in items]) if items else None
    for item, asks in items:
        for ask, right in asks.items():
            yes = said(item, ask)
            if yes is None:  # Counted either way, it would be a made-up number.
                raise RuntimeError(f"the judge has no usable answer to: {ask}")
            claims += 1
            wrong += yes is not right
    # A median of some of the talks would not be the time of all.
    return {**_name(model), "claims": claims, "wrong": wrong, "firstTextMs": times if len(times) == len(talks) else []}


# ---- the checker

class _Prepared(ScriptedModel):
    """Kami's model says the prepared answer, and only the checker's questions reach the real one."""

    def __init__(self, model, text: str):
        self.found: list[str] = []  # what the checker had Kami pass on

        def reply(asked):
            if asked.kind == "check":
                return Raw(*model._reply(asked.body))
            if asked.kind == "chat":
                if FOUND not in asked.said:
                    return text
                self.found.append(asked.said.split(FOUND, 1)[1])
                return "There is something to correct."
            return plain_answer(asked)

        super().__init__(reply)
        self.name, self.key, self.local = model.name, model.key, model.local
        self.effort = getattr(model, "effort", "")


def check(talk: cases.Talk, model, text: str) -> list[str]:
    """What the checker has to say about an answer. Nothing if it is content with it.

    If the model does not answer the checker, the Host says so, and `say` raises it."""
    prepared = _Prepared(model, text)
    try:
        with _begin(talk, prepared, checker=True) as host:
            host.background(True)
            host.idle(PATIENCE)
            host.say(host.main, talk.lines[-1].text, PATIENCE)
            if not host.requests(purpose="check"):  # Silence would then look like a judgement.
                raise RuntimeError(f"talk {talk.id}: the answer was not checked")
            marks = host.call("GET", f"/v1/sessions/{host.main}/transcript").get("marks") or {}
            if bool(prepared.found) != any("updated" in mark for mark in marks.values()):
                raise RuntimeError(f"talk {talk.id}: the correction and the mark on the answer do not agree")
            return prepared.found
    finally:
        prepared.close()


def checker_row(model, talks) -> dict:
    talks = [talk for talk in talks if talk.mistake]
    caught = sum(any(cases.contains(text, talk.mistake.correct) for text in check(talk, model, talk.mistake.answer)) for talk in talks)
    silent = sum(not check(talk, model, talk.mistake.corrected) for talk in talks)
    return {**_name(model), "planted": len(talks), "caught": caught, "right": len(talks), "silent": silent}


def _name(model) -> dict:
    return {"model": model.name, "effort": getattr(model, "effort", "")}


# ---- the command

def _read_with(names: str, folder: Path):
    """The first judge that works. It has to get the clear texts right before it is believed."""
    def read(items):
        def work(bench):
            bench.try_clear()
            bench.put(items)
        bench = judge.first_that_can(judge.benches(names, folder, JUDGE_CALLS), work)
        return lambda item, ask: bench.answer_of(item, ask).yes
    return read


def main(arguments=None) -> int:
    parser = argparse.ArgumentParser(prog="python -m kamisim.front", description="Measures a model as the front and as the checker.")
    parser.add_argument("--cli", required=True, help="claude or codex, with a model as in claude:NAME")
    parser.add_argument("--effort", default=cli.EFFORT)
    parser.add_argument("--judge", default="claude", help="who reads what markers cannot tell")
    parser.add_argument("--calls", type=int, default=CALLS, help="the most that the model may be asked (%(default)s)")
    parser.add_argument("--go", action="store_true", help="really do it")
    options = parser.parse_args(arguments)
    talks = cases.load_talks()
    if not options.go:
        print(f"{len(talks)} answers and {2 * sum(t.mistake is not None for t in talks)} checks by {options.cli}, in at most {options.calls} calls, and at most {JUDGE_CALLS} calls to the judge {options.judge}. Add --go to do it.")
        return 0
    model = cli.CLIModel(options.cli, options.effort, options.calls, streams=True)
    try:
        with tempfile.TemporaryDirectory(prefix="kami-front-") as folder:
            row = front_row(model, talks, _read_with(options.judge, Path(folder)))
        print(json.dumps({"front": [row], "checker": [checker_row(model, talks)]}, ensure_ascii=False, indent=2))
    except (cli.Unavailable, HostError, RuntimeError, TimeoutError) as error:
        print(f"Not measured: {error}", file=sys.stderr)
        return 1
    finally:
        model.close()
    if len(set(model.answered)) > 1:
        print(f"More than one model has answered, so this is the row of none: {dict(model.answered)}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
