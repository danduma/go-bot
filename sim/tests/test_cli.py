"""Models that are programs of this computer: who pays, who answers, and how Kami's tools work with them."""

import json
import os
import sys
import threading
import time

import pytest

from kamisim import cases, cli, judge
from kamisim import host as hosts
from kamisim.__main__ import main
from kamisim.cli import CLIModel, Spent, Unavailable, complete
from kamisim.host import Host, HostError
from kamisim.report import WHY
from kamisim.run import Measurement, Runner, binary_of
from stand_in import Programs
from test_host import START

mac = pytest.mark.skipif(sys.platform != "darwin", reason="only a Mac confines a Host whose model is real")
BOTH = pytest.mark.parametrize("name", ["claude", "codex"])


@pytest.fixture
def programs(tmp_path, monkeypatch):
    return Programs(tmp_path / "programs", monkeypatch)


# ---- who pays

@BOTH
def test_only_a_subscription_is_used(programs, name):
    programs.says(name, key=True)
    with pytest.raises(Spent, match="subscription"):
        complete("Hello", cli=name)
    assert programs.calls(kind="limits") and not programs.calls()


@BOTH
def test_no_key_of_this_shell_reaches_a_program(programs, name, monkeypatch):
    for key in ("ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "OPENAI_API_KEY", "CODEX_API_KEY", "CLAUDE_CODE_USE_BEDROCK"):
        monkeypatch.setenv(key, "a-key")
    complete("Hello", cli=name)
    for call in programs.calls(name) + programs.calls(name, kind="limits"):
        assert "a-key" not in call["environment"].values()


@BOTH
def test_a_plan_that_is_used_up_is_not_asked(programs, name):
    programs.says(name, used=100)
    with pytest.raises(Spent, match="100%"):
        complete("Hello", cli=name)
    assert not programs.calls()


@BOTH
@pytest.mark.parametrize("used", [1, 96])
def test_credits_are_never_reached(programs, name, used):
    """No share of the plan is safe where credits can pay: one long answer, or several at once, can go beyond it."""
    programs.says(name, used=used, pays=True)
    for _ in range(2):
        with pytest.raises(Spent, match="credits"):
            complete("Hello", cli=name)
    assert not programs.calls()


@BOTH
def test_a_plan_without_credits_is_used_to_its_end(programs, name):
    programs.says(name, used=99)
    complete("Hello", cli=name)
    complete("Hello", cli=name)
    assert len(programs.calls()) == 2 and len(programs.calls(kind="limits")) == 1


@pytest.mark.parametrize("name, says", [
    ("claude", {"unknown": True}), ("claude", {"without": ["extra_usage"]}), ("claude", {"without": ["five_hour", "seven_day"]}),
    ("codex", {"unknown": True}), ("codex", {"without": ["credits"]}), ("codex", {"without": ["primary"]})])
def test_a_plan_that_cannot_be_seen_is_not_used_until_it_can(programs, name, says):
    programs.says(name, **says)
    with pytest.raises(Unavailable, match="how much") as error:
        complete("Hello", cli=name)
    assert not isinstance(error.value, Spent) and not programs.calls()
    programs.says(name, unknown=False, without=[])
    assert complete("Hello", cli=name) and len(programs.calls(name)) == 1


@pytest.mark.parametrize("says", [{"unknown": True}, {"pays": True}])
def test_codex_takes_over_where_claude_could_cost_money(programs, says):
    programs.says("claude", **says)
    assert complete("Say hello")
    assert [call["program"] for call in programs.calls()] == ["codex"]


def test_a_program_that_uses_credits_all_the_same_is_not_asked_again(programs):
    programs.says("claude", overage=True)
    assert complete("Hello", cli="claude")
    with pytest.raises(Spent, match="credits"):
        complete("Hello", cli="claude")
    assert len(programs.calls()) == 1


# ---- who answers

def test_codex_takes_over_when_claude_is_used_up(programs):
    assert complete("Say hello").endswith("Say hello")
    programs.says("claude", refused=True)
    assert complete("Say hello").endswith("Say hello") and complete("Say hello")
    assert [call["program"] for call in programs.calls()] == ["claude", "claude", "codex", "codex"]
    with pytest.raises(Spent):
        complete("Say hello", cli="claude:claude-opus-5-6")
    programs.says("codex", refused=True)
    with pytest.raises(Spent, match="claude.*codex"):
        complete("Say hello")


def test_the_programs_are_called_as_the_owner_wants(programs):
    complete("Hello", cli="claude")
    complete("Hello", cli="codex")
    one, two = (call["arguments"] for call in programs.calls())
    for arguments, model in ((one, "claude-opus-5-6"), (two, "gpt-6.1-sol")):
        assert (arguments[arguments.index("--model") + 1], arguments[arguments.index("--effort") + 1]) == (model, "medium")
    assert one[one.index("--tools") + 1] == "" and one[one.index("--setting-sources") + 1] == ""
    assert "--ignore-user-config" in two and two[two.index("--sandbox") + 1] == "read-only"
    for wrong in ("gpt", "", "claude:"):
        with pytest.raises(ValueError, match="claude, codex"):
            complete("Hello", cli=wrong)


def test_no_program_learns_the_real_date(programs):
    """A simulated day is another one, and both would tell it, or offer a clock."""
    complete("Hello", cli="claude")
    complete("Hello", cli="codex")
    one, two = programs.calls()
    assert one["environment"]["CLAUDE_CODE_DISABLE_CURRENT_DATE"] == one["environment"]["CLAUDE_CODE_DISABLE_ENVIRONMENT_INFO"] == "1"
    assert {"include_environment_context=false", "skills.include_instructions=false"} <= set(two["arguments"])
    model, = two["models"]
    assert (model["slug"], model["experimental_supported_tools"], model["tool_mode"], model["context_window"]) == ("gpt-6.1-sol", [], "direct", 500000)


def test_a_program_that_fails_or_hangs(programs, monkeypatch):
    programs.says("claude", fails=True)
    with pytest.raises(Unavailable, match="ended with 3: it fell over") as error:
        complete("Hello", cli="claude")
    assert not isinstance(error.value, Spent)
    programs.says("claude", fails=False, seconds=60)
    monkeypatch.setattr(cli.Program, "patience", 1.0)
    began = time.monotonic()
    with pytest.raises(Unavailable, match="did not answer"):
        complete("Hello", cli="claude")
    assert time.monotonic() - began < 10
    _gone(programs.calls()[-1]["pid"])


def _gone(pid):
    for _ in range(100):
        try:
            os.kill(pid, 0)
        except ProcessLookupError:
            return
        time.sleep(0.05)
    pytest.fail("the program still runs")


# ---- Kami's own turns

@mac
@BOTH
def test_kami_talks_and_uses_its_tools(programs, name):
    model = CLIModel(name)
    try:
        with Host.start(START, model) as host:
            chat = host.new_chat()
            assert host.say(chat, "The ferry leaves at nine.") == "You wrote: The ferry leaves at nine."
            assert host.say(chat, "look it up").startswith("Found: ")
            assert host.say(chat, "Thanks") == "You wrote: The ferry leaves at nine. / look it up / Thanks"
            requests = host.requests(purpose="chat")
            calls = [i for i in requests[-1]["body"]["input"] if i.get("type") == "function_call"]
            assert [c["name"] for c in calls] == ["session_search"] and json.loads(calls[0]["arguments"]) == {"query": "ferry"}
            assert host.conditions()["sealed"]
            # What Kami counts is one request, and not what the program asked for its form besides.
            usage = [e["data"]["usage"] for e in host.journal(chat) if (e.get("data") or {}).get("usage")]
            assert {(each["inputTokens"], each["cacheReadTokens"]) for each in usage if "inputTokens" in each} == {(120, 1000)}
    finally:
        model.close()
    asked = [call for call in programs.calls(name) if "session_search" in call["system"]]
    assert len(asked) == 4 and model.answered == {model.programs[0].name: len(programs.calls(name))}
    after = json.loads(asked[2]["prompt"])["conversation"]
    assert [entry["role"] for entry in after[-2:]] == ["assistant", "tool"] and after[-2]["calls"][0]["id"] == after[-1]["id"]
    names = asked[0]["schema"]["properties"]["calls"]["items"]["properties"]["name"]["enum"]
    assert set(names) == {t["name"] for t in requests[0]["body"]["tools"]}


@mac
def test_a_model_that_is_used_up_ends_the_turn_at_once(programs):
    programs.says("claude", refused=True)
    model = CLIModel("claude")
    try:
        with pytest.raises(HostError):
            with Host.start(START, model) as host:
                host.say(host.new_chat(), "Hello")
    finally:
        model.close()
    assert "limit" in model.spent and len(programs.calls()) == 1


def test_what_the_model_cannot_be_given_is_said():
    body = {"tools": [], "input": [
        {"role": "system", "content": "Be Kami."}, {"role": "developer", "content": [{"type": "input_text", "text": "Be brief."}]},
        {"role": "user", "content": [{"type": "input_text", "text": "See"}, {"type": "input_image", "image_url": "data:image/png;base64,AAAA"}]},
        {"type": "reasoning", "id": "r"}, {"role": "system", "content": "The goal has changed."},
    ]}
    system, prompt, schema = cli.as_text(body)
    assert system.endswith("Be Kami.\n\nBe brief.") and "AAAA" not in prompt and schema is None
    assert json.loads(prompt)["conversation"] == [{"role": "user", "text": f"See\n{cli.IMAGE}"}, {"role": "system", "text": "The goal has changed."}]


def test_closing_a_model_ends_its_programs(programs):
    programs.says("claude", seconds=60)
    model = CLIModel("claude")
    asking = threading.Thread(target=lambda: model._reply({"input": [{"role": "user", "content": "Hello"}]}))
    asking.start()
    while not programs.calls():
        time.sleep(0.05)
    model.close()
    asking.join(10)
    assert not asking.is_alive()
    _gone(programs.calls()[0]["pid"])


# ---- words while they are written

FORM = {"type": "object", "required": ["text", "calls"], "properties": {"text": {}, "calls": {}}}


@pytest.mark.parametrize("answer", [
    {"text": 'It costs 5\u202f€ — "yes" 😀\nand \\more.', "calls": []},
    {"calls": [{"name": "a", "arguments": '{"text": "no"}'}], "text": "Looking, one moment."},
    "Plain words, with no form at all."], ids=["escapes", "text comes last", "no form"])
def test_words_are_heard_as_they_are_written(programs, answer):
    programs.says("claude", answers=answer, pause=1)
    heard = []
    program, = cli.programs("claude")
    said = program.ask("Hello", "Be brief.", None if isinstance(answer, str) else FORM, lambda piece: heard.append((time.monotonic(), piece)))
    ended = time.monotonic()
    assert said.value == answer and (said.context, said.cached, said.tokens) == (1120, 1000, 2300)
    assert "".join(piece for _, piece in heard) == (answer if isinstance(answer, str) else answer["text"])
    assert len(heard) > 2
    if not (isinstance(answer, dict) and next(iter(answer)) == "calls"):  # There the pause comes before the text.
        assert ended - heard[0][0] > 0.9


def test_a_call_without_words_has_none(programs):
    programs.says("claude", answers={"text": "", "calls": [{"name": "a", "arguments": "{}"}]})
    program, = cli.programs("claude")
    assert program.ask("Hello", "", FORM, lambda piece: pytest.fail(piece)).value["calls"]


def test_a_program_that_is_heard_fails_hangs_and_stops_as_before(programs, monkeypatch):
    program, = cli.programs("claude")
    programs.says("claude", fails=True)
    with pytest.raises(Unavailable, match="ended with 3: it fell over"):
        program.ask("Hello", "", None, print)
    programs.says("claude", fails=False, seconds=60)
    monkeypatch.setattr(cli.Program, "patience", 1.0)
    with pytest.raises(Unavailable, match="did not answer") as error:
        program.ask("Hello" * 100_000, "", None, print)
    assert error.value.kind == "timeout"
    _gone(programs.calls()[-1]["pid"])
    monkeypatch.setattr(cli.Program, "patience", 60.0)
    failed = []

    def ask():
        try:
            program.ask("Hello", "", None, print)
        except Unavailable as error:
            failed.append(error.kind)
    asking = threading.Thread(target=ask)
    asking.start()
    while len(programs.calls()) < 3:
        time.sleep(0.05)
    program.stop()
    asking.join(10)
    assert failed == ["stopped"]
    _gone(programs.calls()[-1]["pid"])
    programs.says("claude", seconds=0, refused=True)
    with pytest.raises(Spent, match="limit"):
        cli.programs("claude")[0].ask("Hello", "", None, print)


def test_words_are_only_asked_for_when_somebody_hears_them(programs):
    complete("Hello", cli="claude")
    call, = programs.calls()
    assert "--include-partial-messages" not in call["arguments"] and not any("FINE_GRAINED" in name for name in call["environment"])


# ---- the commands

LEAK = next(p.id for p in cases.load_pairs() if p.family == "leak")


@mac
def test_a_measurement_with_a_program_needs_no_key(programs, tmp_path, capsys):
    arguments = ["score", "real", f"--cases={LEAK}", "--accounts=today", "--times=1", "--cli=claude:claude-opus-5-6"]
    assert main([*arguments, "--go"], tmp_path) == 2 and "--limit-tokens" in capsys.readouterr().err
    assert main([*arguments, "--limit-tokens=2000000"], tmp_path) == 0
    said = capsys.readouterr().out
    assert "claude:claude-opus-5-6" in said and "$" not in said and "Nothing was started" in said and not programs.calls()
    assert main([*arguments, "--limit-tokens=2000000", "--go"], tmp_path) == 0
    m = Measurement.open(tmp_path / "real")
    assert m.plan["model"] == {"name": "claude:claude-opus-5-6", "effort": "medium"} and not m.open_jobs()
    assert all(m.result(job)["broken"] is None and m.result(job)["sealed"] for job in m.jobs)
    for cli_name in ("auto", "gpt"):
        assert main(["score", "other", "--cli", cli_name, "--limit-tokens=1"], tmp_path) == 2
    for old in ("--model-address=https://model.example", "--key-variable=KEY", "--price-in=1"):
        with pytest.raises(SystemExit):
            main([*arguments, old], tmp_path)


@mac
def test_a_measurement_waits_for_the_quota(programs, tmp_path):
    """A run that the quota has cut off says nothing about Kami, whatever it had done by then."""
    plan = {"build": {"name": "a test", "binary": binary_of(hosts.build())}, "model": {"name": "claude"}, "cases": [LEAK], "times": {"today": 1}}
    m = Measurement(tmp_path / "quota", plan)
    m.begin(hosts.build())
    programs.says("claude", refused=True)

    def run():
        return Runner(m, lambda job: CLIModel("claude"), side_by_side=1, limit=10**9, waits=(0, 0), say=lambda text: None).run()

    assert "limit" in run() and len(programs.calls()) == 1
    assert len(m.open_jobs()) == 2 and [each["why"] for each in m.attempts()] == ["quota"] and WHY["quota"]
    programs.says("claude", refused=False)
    cli._known.clear()
    assert run() == "" and not m.open_jobs()


# ---- the judge

def test_the_judge_is_opus_and_then_sol(programs, tmp_path):
    assert [p.name for p in cli.programs("auto")] == ["claude:claude-opus-5-6", "codex:gpt-6.1-sol"]
    asked = []

    def ask(bench):
        asked.append(bench.name)
        bench.put([judge.item("It is Monday.", {"answer": "Yes."}, ["Is it?"])])

    assert judge.first_that_can(judge.benches("auto", tmp_path / "a", 10), ask).name == "claude:claude-opus-5-6"
    programs.says("claude", refused=True)
    chosen = judge.first_that_can(judge.benches("auto", tmp_path / "b", 10), ask)
    assert chosen.name == "codex:gpt-6.1-sol" and asked == ["claude:claude-opus-5-6", *["claude:claude-opus-5-6", "codex:gpt-6.1-sol"]]
    # The one that has answered goes on, and its answers are the ones that count.
    assert judge.benches("auto", tmp_path / "b", 10)[0].name == "codex:gpt-6.1-sol"


def test_the_limit_on_calls_holds_for_both_judges_together(programs, tmp_path):
    programs.says("claude", refused=True)
    items = [judge.item(f"Day {n}.", {"answer": "Yes."}, ["Is it?"]) for n in range(40)]
    with pytest.raises(judge.Enough, match="limit of 4 calls"):
        judge.first_that_can(judge.benches("auto", tmp_path, 4), lambda bench: bench.put(items))
    assert sum(bench.used for bench in judge.benches("auto", tmp_path, 4)) == 4
