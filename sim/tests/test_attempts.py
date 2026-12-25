"""The record of every call to a real model: who was asked for what, who answered, and why another one was."""

import json
import sys

import pytest

from kamisim import attempts, cases, cli, compare, judge, user
from kamisim import host as hosts
from kamisim.__main__ import main
from kamisim.cli import CLIModel, Spent, Unavailable, complete
from kamisim.host import Host
from kamisim.run import Measurement, Runner, binary_of
from kamisim.user import Goal, Life, Owner, Phraser, live
from stand_in import Programs
from test_compare import Kami, days, known  # noqa: F401 - `days` and `known` are fixtures
from test_host import START

mac = pytest.mark.skipif(sys.platform != "darwin", reason="only a Mac confines a Host whose model is real")
CLAUDE, CODEX = "claude:claude-opus-5-6", "codex:gpt-6.1-sol"
LEAK = next(p.id for p in cases.load_pairs() if p.family == "leak")


@pytest.fixture
def programs(tmp_path, monkeypatch):
    return Programs(tmp_path / "programs", monkeypatch)


@pytest.fixture
def file(tmp_path):
    return tmp_path / "run" / attempts.FILE


def test_a_call_says_what_was_asked_and_what_the_program_reports(programs, file):
    programs.says("claude", model="claude-opus-5-6-20261101")
    with attempts.about(file=file, role="user", run="one", turn=3):
        complete("Hello, secret-word", cli="claude")
        complete("Hello, secret-word", cli="codex")
    one, two = attempts.read(file)
    assert (one["role"], one["run"], one["case"], one["turn"]) == ("user", "one", None, 3)
    assert (one["requested"], one["reported"], one["effort"]) == (CLAUDE, "claude-opus-5-6-20261101", "medium")
    assert (one["result"], one["called"], one["fallback"]) == ("ok", True, None) and one["seconds"] > 0 and one["at"]
    assert one["tokens"] == {"context": 1120, "cached": 1000, "out": 60, "total": 2300}
    # codex does not say which model answered, and that is not made up.
    assert (two["requested"], two["reported"]) == (CODEX, None) and two["tokens"]["total"] == 1150
    assert "secret-word" not in file.read_text()


def test_a_call_that_belongs_to_no_run_is_not_recorded(programs, tmp_path):
    complete("Hello", cli="claude")
    assert not list(tmp_path.rglob(attempts.FILE))


def test_who_takes_over_says_for_whom_and_why(programs, file):
    programs.says("claude", refused=True)
    with attempts.about(file=file, role="user"):
        complete("Hello")
        complete("Hello")
    first, second, known, third = attempts.read(file)
    assert (first["result"], first["called"], first["tokens"]) == ("quota", True, None)
    assert (second["result"], second["fallback"]) == ("ok", {"from": CLAUDE, "why": "quota"})
    # The second time it is known already, and claude is not started.
    assert (known["result"], known["called"], known["seconds"]) == ("quota", False, None)
    assert third["fallback"] == {"from": CLAUDE, "why": "quota"}


@pytest.mark.parametrize("says, result", [
    ({"fails": True}, "failed"), ({"key": True}, "no_subscription"), ({"used": 100}, "quota"), ({"unknown": True}, "unknown"), ({"seconds": 60}, "timeout"), ({"answers": "  "}, "no_answer")])
def test_what_went_wrong_has_a_name_and_no_words_of_the_program(programs, file, monkeypatch, says, result):
    programs.says("claude", **says)
    if result == "timeout":
        monkeypatch.setattr(cli.Program, "patience", 1.0)
    with attempts.about(file=file, role="user"), pytest.raises(Unavailable):
        complete("Hello", cli="claude")
    line, = attempts.read(file)
    assert (line["result"], line["reported"] is None) == (result, result != "no_answer")
    assert "fell over" not in file.read_text()


def test_a_program_that_is_not_there(programs, file, monkeypatch):
    monkeypatch.setenv("PATH", "/nowhere")
    with attempts.about(file=file), pytest.raises(Unavailable):
        complete("Hello", cli="claude")
    assert attempts.read(file)[0]["result"] == "missing"


def test_the_reason_stays_with_a_plan_that_is_known_to_be_no_use(programs, file):
    programs.says("claude", key=True)
    with attempts.about(file=file):
        for _ in range(2):
            with pytest.raises(Spent):
                complete("Hello", cli="claude")
    assert [line["result"] for line in attempts.read(file)] == ["no_subscription"] * 2


def test_the_owner_who_is_worded_by_another_program(programs, file):
    programs.says("claude", refused=True)
    programs.says("codex", answers="something else")  # Without the facts, so it is asked again.
    owner = Owner(user.SAMPLE)
    with attempts.about(file=file, role="user"):
        Phraser("auto")(owner, owner.next(None))
    lines = attempts.read(file)
    assert [(each["requested"], each["attempt"]) for each in lines] == [(CLAUDE, 1), (CODEX, 1), (CLAUDE, 2), (CODEX, 2)]
    assert lines[1]["fallback"] == {"from": CLAUDE, "why": "quota"}


def test_the_judge_and_the_one_who_takes_over(programs, tmp_path):
    programs.says("claude", refused=True)
    item = judge.item("It is Monday.", {"answer": "secret-word"}, ["Is it?"])
    with attempts.about(run="smoke~1"):
        judge.first_that_can(judge.benches("auto", tmp_path / "m", 10), lambda bench: bench.put([item]))
    one, two = attempts.read(tmp_path / "m" / attempts.FILE)
    assert [(each["role"], each["requested"], each["result"], each["round"], each["call"], each["run"]) for each in (one, two)] == [
        ("judge", CLAUDE, "quota", "real", 1, "smoke~1"), ("judge", CODEX, "ok", "real", 1, "smoke~1")]
    assert (one["fallback"], two["fallback"]) == (None, {"from": CLAUDE, "why": "quota"})
    assert "secret-word" not in (tmp_path / "m" / attempts.FILE).read_text()


def test_a_model_can_be_kept_to_a_number_of_calls(programs, file):
    model = CLIModel("claude", calls=2)
    model.where |= {"file": file, "turn": 5}
    try:
        body = {"stream": True, "input": [{"role": "user", "content": "Hello"}]}
        assert [model._reply(body)[1] for _ in range(3)] == [200, 200, 403]
    finally:
        model.close()
    assert "limit of 2 calls" in model.spent and len(programs.calls()) == 2
    assert [(each["role"], each["purpose"], each["turn"]) for each in attempts.read(file)] == [("kami", "chat", 5)] * 2


@mac
def test_a_measurement_records_kami_by_run_case_and_step(programs, tmp_path):
    plan = {"build": {"name": "a test", "binary": binary_of(hosts.build())}, "model": {"name": "claude"}, "cases": [LEAK], "times": {"today": 1}}
    m = Measurement(tmp_path / "real", plan)
    m.begin(hosts.build())
    assert Runner(m, lambda job: CLIModel("claude"), side_by_side=2, limit=10**9, say=lambda text: None).run() == ""
    lines = attempts.read(m.folder / attempts.FILE)
    assert len(lines) == len(programs.calls()) and {each["role"] for each in lines} == {"kami"}
    assert {(each["run"], each["case"]) for each in lines} == {(job.id, job.case.id) for job in m.jobs}
    steps = {job.id: {name for name, _ in job.case.named_steps} for job in m.jobs}
    assert all(each["turn"] in steps[each["run"]] for each in lines)


@mac
def test_a_comparison_tells_each_model_where_it_is(known):  # noqa: F811
    folder, made = known.fresh(), []

    def make():
        made.append(Kami())
        return made[-1]

    compare.run(folder, "short", known.inbox, hosts.build(), make, "muse", times=1, tokens=10, say=lambda _: None)
    assert made[0].where == {"file": folder.path / "runs" / "short" / attempts.FILE, "run": "muse~1", "case": "muse"}


@mac
def test_the_exercise_command_goes_through_the_host_and_asks_the_judge(programs, tmp_path, capsys):
    arguments = ["exercise", "smoke", "--host", str(hosts.build())]
    assert main(arguments, tmp_path) == 0
    assert "Nothing was started" in capsys.readouterr().out and not programs.calls() and not list(tmp_path.glob("smoke*"))
    assert main([*arguments, "--go"], tmp_path) == 0
    said = capsys.readouterr().out
    folder = tmp_path / "smoke~1"
    talk = json.loads((folder / "talk.json").read_text())
    lines = attempts.read(folder / attempts.FILE)
    assert talk["broken"] is None and {each["role"] for each in lines} == {"user", "kami", "judge"}
    assert len(lines) == len(programs.calls()) and {each["run"] for each in lines} == {"smoke~1"}
    # A turn is the place of the owner's message in the talk.
    turns = {each["turn"] for each in lines if each["role"] == "user"}
    assert turns and all(talk["turns"][turn]["who"] == "owner" for turn in turns)
    assert {each["turn"] for each in lines if each["role"] == "kami"} <= turns
    assert {each["case"] for each in lines if each["role"] != "judge"} <= {goal.id for goal in user.SAMPLE.goals}
    assert talk["judged"] and all(each["answer"] in (True, False, None) for each in talk["judged"])
    assert "claude-opus-5-6" in said and str(folder) in said
    # Again is another run, and both can be compared.
    assert main([*arguments, "--go", "--owner=codex"], tmp_path) == 0 and (tmp_path / "smoke~2" / "talk.json").exists()
    capsys.readouterr()
    assert main(["models", "smoke"], tmp_path) == 0
    table = capsys.readouterr().out
    assert "gpt-6.1-sol (requested)" in table and "judge" in table
    assert main(["models", "nothing"], tmp_path) == 2


@mac
def test_what_kami_does_after_a_tapped_option_belongs_to_that_message(programs, file):
    programs.says("codex", answers="choose a hotel")  # The owner's words, for all that it does not tap.
    life = Life((user.SAMPLE.fact("budget"),), (Goal("trip", "Find a hotel"), Goal("cost", "Find a cheaper one")))
    model = CLIModel("claude")
    model.where |= {"file": file, "run": "one"}
    try:
        with Host.start(START, model, binary=hosts.build()) as host:
            talk = live(host, Owner(life), Phraser("codex"))
    finally:
        model.close()
    assert talk.broken is None and talk.finished
    said = [(place, turn) for place, turn in enumerate(talk.turns) if turn.who == "owner"]
    assert [(place, turn.kind, turn.text, turn.goal) for place, turn in said] == [
        (0, "ask", "choose a hotel", "trip"), (2, "tell", "900 euros", "trip"), (4, "ask", "choose a hotel", "cost"), (6, "again", "900 euros", "cost")]
    lines = attempts.read(file)
    # Each message, the tapped ones too, has one answer of Kami, under its own place and goal.
    assert [(each["turn"], each["case"]) for each in lines if each.get("purpose") == "chat"] == [(place, turn.goal) for place, turn in said]
    assert [(each["turn"], each["case"]) for each in lines if each["role"] == "user"] == [(0, "trip"), (4, "cost")]


@mac
def test_an_exercise_that_no_plan_pays_for_is_kept_and_not_done(programs, tmp_path, capsys):
    for name in ("claude", "codex"):
        programs.says(name, refused=True)
    assert main(["exercise", "smoke", "--host", str(hosts.build()), "--go"], tmp_path) == 1
    assert "limit" in json.loads((tmp_path / "smoke~1" / "talk.json").read_text())["broken"]
    assert {each["result"] for each in attempts.read(tmp_path / "smoke~1" / attempts.FILE)} == {"quota"}


def test_the_table_counts_by_role_and_model():
    line = {"role": "kami", "requested": CLAUDE, "reported": None, "effort": "medium", "fallback": None, "called": True, "result": "ok", "seconds": 2.0, "tokens": {"total": 10}}
    rows = attempts.summary([line, line | {"seconds": 4.0}, line | {"result": "quota", "called": False, "seconds": None, "tokens": None}])
    assert rows == [{"role": "kami", "requested": CLAUDE, "reported": None, "effort": "medium", "attempts": 3, "called": 2, "ok": 2, "fallbacks": 0, "wrong": {"quota": 1}, "seconds": 3.0, "tokens": 20}]


def test_a_line_that_was_cut_off_does_not_hide_the_others(file):
    with attempts.about(file=file):
        attempts.note(result="ok")
    with open(file, "a") as broken:
        broken.write('{"result": "o')
    assert [line["result"] for line in attempts.read(file)] == ["ok"]
