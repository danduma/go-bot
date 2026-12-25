"""Scripted provider routing without starting or compiling a Host."""

from pathlib import Path

import pytest

from kamisim.host import Asked, ScriptedModel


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
    prompt = (Path(__file__).resolve().parents[2] / "harness/recall/prompts/scout.md").read_text()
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
