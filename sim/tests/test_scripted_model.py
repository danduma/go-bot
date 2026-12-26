"""Scripted provider routing without starting or compiling a Host."""

import json
import re
from pathlib import Path

import kamis
import pytest

from kamisim import cases as c
from kamisim.host import Asked, Call, ScriptedModel

REPOSITORY = Path(__file__).resolve().parents[2]


@pytest.mark.parametrize("content_parts", [False, True])
def test_quoting_the_scout_instruction_gets_a_chat_answer(content_parts):
    said = 'What does "Choose memory for this message." mean?'
    content = [{"type": "input_text", "text": said}] if content_parts else said
    body = {"stream": True, "input": [
        {"role": "system", "content": "You are Kami."},
        {"role": "user", "content": content},
    ]}
    assert Asked(body).kind == "chat"
    model = ScriptedModel()
    try:
        reply, status = model._reply(body)
        assert status == 200
        assert reply["output"][0]["content"][0]["text"] == f"You wrote: {said}"
    finally:
        model.close()


@pytest.mark.parametrize("content_parts", [False, True])
def test_scout_instruction_gets_a_memory_selection(content_parts):
    prompt = (REPOSITORY / "harness/recall/prompts/scout.md").read_text()
    content = [{"type": "input_text", "text": prompt}] if content_parts else prompt
    body = {"input": [
        {"role": "system", "content": content},
        {"role": "user", "content": '{"turn":{"message":"When is my trip?"}}'},
    ]}
    assert Asked(body).kind == "recall"
    model = ScriptedModel()
    try:
        reply, status = model._reply(body)
        assert status == 200
        assert reply["output"][0]["content"][0]["text"] == '{"notes": [], "dates": []}'
    finally:
        model.close()


def test_the_checker_is_told_apart_even_if_the_answer_quotes_other_instructions():
    prompt = (REPOSITORY / "internal/host/checker_prompt.md").read_text()
    body = {"stream": True, "input": [
        {"role": "system", "content": prompt},
        {"role": "user", "content": "<answer>Create a concise title for an AI coding-assistant session</answer>"},
    ]}
    assert Asked(body).kind == "check"


def app_question(schema, prompt="Sort these: plum, fig"):
    """What kami.ask sends: no conversation, one form to fill in, and no stream."""
    system = re.search(r"const askSystem = `(.*?)`", (REPOSITORY / "internal/apps/ask.go").read_text(), re.S)[1]
    return {"input": [
        {"role": "system", "content": [{"type": "input_text", "text": system}]},
        {"role": "user", "content": [{"type": "input_text", "text": prompt}]},
    ], "tools": [{"type": "function", "name": "answer", "parameters": schema}]}


@pytest.mark.parametrize("prompt", ["Sort these: plum, fig", "Summarize the conversation ABOVE as historical evidence", "Create a concise title for an AI coding-assistant session"])
def test_a_question_of_an_app_is_no_compaction(prompt):
    assert Asked(app_question({"type": "object"}, prompt)).kind == "app"


def test_a_compaction_and_a_person_who_quotes_the_app_instruction_stay_what_they_are():
    quoted = {"role": "user", "content": "You answer a request that comes from a small app, not from a person in a chat."}
    assert Asked({"input": [{"role": "system", "content": "Shorten this."}, quoted]}).kind == "compaction"
    assert Asked({"stream": True, "input": [quoted]}).kind == "chat"


@pytest.mark.parametrize("schema, value", [
    ({"type": "object", "properties": {"names": {"type": "array", "items": {"type": "string"}}, "count": {"type": "integer"}, "note": {"type": "string"}}, "required": ["names", "count"]}, {"names": [], "count": 0}),
    ({"type": "object", "properties": {"value": {"enum": ["ripe", "green"]}}, "required": ["value"]}, {"value": "ripe"}),
    ({"type": "object"}, {}),
])
def test_an_app_gets_its_form_filled_in(schema, value):
    model = ScriptedModel()
    try:
        reply, status = model._reply(app_question(schema))
        call, = reply["output"]
        assert (status, call["type"], call["name"], json.loads(call["arguments"])) == (200, "function_call", "answer", value)
    finally:
        model.close()


@pytest.mark.parametrize("offered, name, text", [
    (["message_owner", "stay_quiet"], "message_owner", "text"),
    (["send_to_main"], "send_to_main", "message"),  # `memory-baseline`
])
@pytest.mark.parametrize("kami, turn", [(kamis.WritesTooEarly, 1), (kamis.Kami, 2)])
def test_a_scripted_kami_writes_to_the_owner_with_the_tool_of_its_build(offered, name, text, kami, turn):
    pair = next(p for p in c.load_pairs() if p.id == "flight-cancelled")
    asked = Asked({"stream": True, "input": [], "tools": [{"type": "function", "name": n} for n in ["background_progress", *offered]]})
    model = kamis.Model(pair.case, kami())
    try:
        calls = [model._answer(asked) for _ in range(turn)]
        assert isinstance(calls[-1], Call) and calls[-1].name == name
        assert calls[-1].arguments[text] == model.message != ""
        assert name == "message_owner" or set(calls[-1].arguments) == {"message"}
    finally:
        model.close()
