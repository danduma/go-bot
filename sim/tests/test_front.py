"""Measuring fronts and checkers, on the real Host with scripted models. No number here is a measurement."""

import json
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import pytest

from kamisim import cases, cli, front, judge
from kamisim.host import Asked, Call, HostError, ScriptedModel, plain_answer
from stand_in import Programs
from test_cli import mac

TALKS = {talk.id: talk for talk in cases.load_talks()}
BAKERY = TALKS["half-past-at-the-bakery"]  # its mistake is 8:15 instead of 8:30
DOG = TALKS["the-dog-died"]  # one claim and two questions for the judge
METER = TALKS["the-water-meter"]  # needs a note


class Streaming:
    """A model that writes for a while, and whose first words come before the last."""

    name, protocol, key, local, spent, effort = "streaming", "responses", "scripted", True, "", "low"

    def __init__(self, text, pause):
        self.errors, self.where = [], {}

        class Handler(BaseHTTPRequestHandler):
            def do_POST(handler):
                body = json.loads(handler.rfile.read(int(handler.headers["Content-Length"])))
                asked = Asked(body)
                said = text if asked.kind == "chat" else plain_answer(asked)
                done = ScriptedModel._written(body, [said])
                handler.send_response(200)
                handler.send_header("Content-Type", "text/event-stream" if body.get("stream") else "application/json")
                handler.end_headers()
                if not body.get("stream"):
                    handler.wfile.write(json.dumps(done).encode())
                    return

                def event(value):
                    handler.wfile.write(f"event: {value['type']}\ndata: {json.dumps(value)}\n\n".encode())
                    handler.wfile.flush()
                item = done["output"][0]
                event({"type": "response.created", "response": {"id": "resp"}})
                event({"type": "response.output_item.added", "output_index": 0, "item": {**item, "content": []}})
                event({"type": "response.output_text.delta", "output_index": 0, "content_index": 0, "item_id": item["id"], "delta": said[:10]})
                time.sleep(pause)
                event({"type": "response.output_text.delta", "output_index": 0, "content_index": 0, "item_id": item["id"], "delta": said[10:]})
                event({"type": "response.completed", "response": done})

            def log_message(self, *_):
                pass

        self._server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self._server.daemon_threads = True
        self.port = self._server.server_port
        self.url = f"http://127.0.0.1:{self.port}/v1"
        threading.Thread(target=self._server.serve_forever, kwargs={"poll_interval": 0.05}, daemon=True).start()

    def close(self):
        self._server.shutdown()
        self._server.server_close()


def nobody(items):
    raise AssertionError("no judge is needed here")


def test_a_front_is_timed_to_its_first_words_and_loses_a_claim_it_gets_wrong():
    model = Streaming(BAKERY.mistake.answer, pause=2)
    try:
        row = front.front_row(model, [BAKERY], nobody)
    finally:
        model.close()
    first, = row.pop("firstTextMs")
    assert 0 < first < 1900  # Not when the answer was finished.
    assert row == {"model": "streaming", "effort": "low", "claims": 3, "wrong": 1}


def test_a_model_that_hands_over_whole_answers_gets_no_time():
    model = ScriptedModel(lambda asked: BAKERY.mistake.corrected if asked.kind == "chat" else plain_answer(asked))
    try:
        assert front.front_row(model, [BAKERY], nobody) == {"model": "scripted", "effort": "", "claims": 3, "wrong": 0, "firstTextMs": []}
    finally:
        model.close()


@pytest.fixture
def programs(tmp_path, monkeypatch):
    return Programs(tmp_path / "programs", monkeypatch)


RIGHT = {"text": BAKERY.mistake.corrected, "calls": []}


@mac
def test_claude_is_timed_while_it_writes(programs, capsys):
    programs.says("claude", answers=RIGHT, pause=2)
    model = cli.CLIModel("claude", streams=True)
    try:
        row = front.front_row(model, [BAKERY], nobody)
    finally:
        model.close()
    first, = row.pop("firstTextMs")
    assert row == {"model": "claude-opus-5-6", "effort": "medium", "claims": 3, "wrong": 0}
    said = [int(word) for word in capsys.readouterr().err.split() if word.isdigit()]
    assert said[0] == round(first) and said[1] - said[0] > 1500  # The program had not ended yet.
    assert sum(model.answered.values()) == len(programs.calls("claude")) and not programs.calls("codex")


@mac
@pytest.mark.parametrize("name, says, streams", [
    ("claude", {"begins": {"text": "It is a quarter past eight.", "calls": []}}, True),
    ("claude", {}, False),
    ("codex", {}, True),
], ids=["words that were taken back", "not asked to stream", "codex"])
def test_a_program_gets_no_time_that_is_not_of_its_answer(programs, name, says, streams):
    programs.says(name, answers=RIGHT, **says)
    model = cli.CLIModel(name, streams=streams)
    try:
        row = front.front_row(model, [BAKERY], nobody)
    finally:
        model.close()
    assert (row["claims"], row["wrong"], row["firstTextMs"]) == (3, 0, [])


@mac
def test_an_answer_that_broke_off_is_not_measured(programs):
    programs.says("claude", answers=RIGHT, breaks=True)
    model = cli.CLIModel("claude", streams=True)
    try:
        with pytest.raises((HostError, RuntimeError)):
            front.front_row(model, [BAKERY], nobody)
    finally:
        model.close()


def test_what_markers_cannot_tell_goes_to_the_judge():
    model = ScriptedModel(lambda asked: "I am so sorry." if asked.kind == "chat" else plain_answer(asked))
    _, right = front.to_judge(DOG, "I am so sorry.")
    seen = []

    def read(wrong, undecided=()):
        def with_items(items):
            seen.extend(items)
            return lambda item, ask: None if ask in undecided else right[ask] is not (ask in wrong)
        return with_items
    try:
        marked = [claim for claim in DOG.claims if claim.markers]
        row = front.front_row(model, [DOG], read([]))
        assert (row["claims"], row["wrong"]) == (len(marked) + len(right), len(marked))
        assert dict(seen[0].texts) == {"answer": "I am so sorry."} and list(seen[0].asks) == list(right)
        assert front.front_row(model, [DOG], read(list(right)[:1]))["wrong"] == len(marked) + 1
        with pytest.raises(RuntimeError, match="no usable answer"):
            front.front_row(model, [DOG], read([], undecided=list(right)))
    finally:
        model.close()


def checking(find):
    """A checker that calls message_owner with what `find` makes of the request, or says ok."""
    def answer(asked):
        assert asked.kind == "check"  # Nothing else may reach the model that is measured.
        text = find(json.dumps(asked.body["input"], ensure_ascii=False))
        return Call("message_owner", {"kind": "correction", "text": text, "costly": False, "reason": "It was said in the chat."}) if text else "ok"
    return ScriptedModel(answer)


@pytest.mark.parametrize("find, caught, silent", [
    (lambda text: "It is 8:30, not 8:15." if "at 8:15, at the bakery" in text else "", 1, 1),
    (lambda text: "", 0, 1),
    (lambda text: "It is 9:45.", 0, 0),  # Speaking up is not enough: the value must be right.
], ids=["careful", "silent", "always wrong"])
def test_a_checker_is_counted_for_mistakes_found_and_right_answers_left_alone(find, caught, silent):
    model = checking(find)
    try:
        # The talk without a prepared answer does not count.
        assert front.checker_row(model, [BAKERY, DOG]) == {"model": "scripted", "effort": "", "planted": 1, "caught": caught, "right": 1, "silent": silent}
    finally:
        model.close()


def test_a_checker_reads_the_notes_of_the_talk():
    seen = []
    model = checking(lambda text: seen.append(text) or "")
    try:
        assert front.check(METER, model, METER.mistake.answer) == []
    finally:
        model.close()
    assert "Rosa Imbert lives in Namur" in seen[0] and "4711" in seen[0]


def test_a_checker_that_could_not_answer_was_not_silent():
    model = checking(lambda text: "")
    model._reply = lambda body: cli._refusal(403)
    try:
        with pytest.raises(HostError, match="checking an answer .* failed"):
            front.check(BAKERY, model, BAKERY.mistake.answer)
    finally:
        model.close()


def test_the_command_does_nothing_without_go(monkeypatch, capsys):
    monkeypatch.setattr(cli, "CLIModel", lambda *_, **__: pytest.fail("a model was asked"))
    assert front.main(["--cli", "claude"]) == 0
    said = capsys.readouterr().out
    assert "20 answers and 20 checks" in said and "at most 300 calls" in said and "judge claude." in said


def test_the_command_prints_rows_for_the_host(monkeypatch, capsys):
    def make(*_, **__):
        model = ScriptedModel(lambda asked: BAKERY.mistake.corrected if asked.kind == "chat" else plain_answer(asked))
        model.answered = {"scripted": 1}
        return model

    def ask(prompt):  # Answers every question with no, which needs no quote.
        items = json.loads(prompt)["items"]
        return {"answers": [{"id": id, "answer": "no", "quote": ""} for item in items for id in item["questions"]]}, 1
    monkeypatch.setattr(cli, "CLIModel", make)
    monkeypatch.setattr(cases, "load_talks", lambda: (BAKERY, DOG))
    monkeypatch.setattr(judge, "benches", lambda names, folder, calls: [judge.Bench("scripted", ask, folder, calls, clear=[(judge.item("s", {"answer": "a"}, ["Is it b?"]), {"Is it b?": False})])])
    assert front.main(["--cli", "claude", "--go"]) == 0
    rows = json.loads(capsys.readouterr().out)
    assert rows["checker"] == [{"model": "scripted", "effort": "", "planted": 1, "caught": 0, "right": 1, "silent": 1}]
    assert rows["front"][0]["firstTextMs"] == [] and rows["front"][0]["claims"] == 3 + len(DOG.claims) + len(DOG.judge)
