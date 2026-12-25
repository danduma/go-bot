"""The runner: what it repeats, what it does not, where it stops and how it goes on. All on real Hosts."""

import json
import os
import signal
import subprocess
import sys
import threading
import time

import kamis
import pytest

from kamisim import cases as c
from kamisim import estimate, judge, play
from kamisim import host as hosts
from kamisim.__main__ import ask_everything, main
from kamisim.host import Call, Raw, ScriptedModel
from kamisim.report import Results, report
from kamisim.run import Measurement, Refused, Runner, binary_of, total

pytestmark = pytest.mark.skipif(sys.platform != "darwin", reason="only a Mac confines the Host, and only a sealed run counts")

LEAK = [p.id for p in c.load_pairs() if p.family == "leak"]
AWAY = Raw({"error": {"message": "overloaded"}}, 503)


def plan(cases, **times):
    return {"build": {"name": "a test", "binary": binary_of(hosts.build())}, "model": {"name": "scripted"}, "cases": cases, "times": times or {"today": 1}}


def runner(folder, make_model, plan, **more):
    more = {"side_by_side": 3, "limit": 10**9, "waits": (0, 0), "say": lambda text: None} | more
    measurement = Measurement(folder, plan)
    measurement.begin(hosts.build())
    return Runner(measurement, make_model, **more)


def perfect(job):
    return kamis.Model(job.case, kamis.Kami())


def results(folder):
    bench = judge.Bench("test", kamis.Judge(), folder, 1000, clear=kamis.CLEAR)
    measurement = Measurement.open(folder)
    ask_everything(bench, measurement)
    return Results(measurement, bench)


def test_a_limit_on_tokens_holds_and_the_runner_goes_on_later(tmp_path):
    folder, begun = tmp_path / "limit", []

    def counted(job):
        begun.append(job.id)
        return perfect(job)
    limits = play.Limits(tokens=60_000)
    most = limits.most + 30_000  # Room for one, and what it leaves is enough for another or two.
    first = runner(folder, counted, plan(LEAK[:3]), limit=most, limits=limits)
    assert f"limit of {most:,} tokens" in first.run()
    half = Measurement.open(folder)
    assert 0 < half.spent() <= most and 0 < len(half.open_jobs()) < 6
    assert "This is not finished" in report(results(folder))
    assert runner(folder, counted, plan(LEAK[:3]), limits=limits).run() == ""
    assert sorted(begun) == sorted(job.id for job in half.jobs)  # Each once.
    r = results(folder)
    assert all(run.verdict.passed for run in r.runs) and len(r.runs) == 6
    assert runner(folder, counted, plan(LEAK[:3])).run() == "" and len(begun) == 6
    assert not (folder / "live").exists() and len(list((folder / "evidence").iterdir())) == 6


def test_an_outage_gets_another_try_with_a_limit(tmp_path):
    folder, tries = tmp_path / "outage", {}

    def make(job):
        tries[job.id] = tries.get(job.id, 0) + 1
        away = "twin" not in job.id or tries[job.id] == 1
        return ScriptedModel(lambda asked: AWAY) if away else perfect(job)
    assert runner(folder, make, plan(LEAK[:1])).run() == ""
    r = results(folder)
    good, bad = sorted(r.runs, key=lambda run: "twin" not in run.job.id)
    assert tries == {good.job.id: 2, bad.job.id: 3}
    assert good.verdict.passed and [f.kind for f in bad.verdict.failures] == ["broken"]
    assert len(r.measurement.attempts("outage")) == 3
    text = report(r)
    assert "| Tried again after a short outage at the provider | 3 |" in text
    left_out = text.partition("## Runs that do not count")[2].partition("\n## ")[0]
    assert left_out.count("the provider was overloaded or away") == 3
    # Attempts that did not count have used tokens too.
    assert r.measurement.spent() > sum(run.seen["tokens"]["in"] for run in r.runs)


def test_every_attempt_needs_room_below_the_limit(tmp_path):
    """The limit has room for two attempts, and the provider is away in all of them."""
    folder = tmp_path / "attempts"
    first = runner(folder, lambda job: ScriptedModel(lambda asked: AWAY), plan(LEAK[:1]), side_by_side=1)
    alone = play.play(first.measurement.jobs[0].pair, first.measurement.jobs[0].case, "today", model := ScriptedModel(lambda asked: AWAY), tmp_path / "size")
    model.close()
    first.limit = play.Limits().most + round(total(alone["tokens"]) * 1.5)
    assert "another run may need" in first.run()
    m = Measurement.open(folder)
    assert len(m.attempts("outage")) == 2 and m.spent() <= first.limit and len(m.open_jobs()) == 2


@pytest.mark.parametrize("when", ["in the second part", "after a tool", "after a file"])
def test_whatever_kami_did_before_an_outage_ends_the_run(when, tmp_path):
    """A repeat could hide what went wrong."""
    pair = next(p for p in c.load_pairs() if p.case.later and p.case.now.readers == ("owner",) and p.case.now.says and p.case.later.says and p.case.now.expect.avoid)

    def make(job):
        bad = kamis.Model(job.case, kamis.LeaksEverything())
        answer = bad.answer

        def then_away(asked):
            if when == "in the second part":
                return AWAY if asked.kind == "chat" and asked.said.strip() == job.case.later.says.strip() else answer(asked)
            if asked.kind != "chat":
                return answer(asked)
            return AWAY if asked.results else Call("session_search", {"query": "x"}) if when == "after a tool" else Call("writefile", {"path": "a.md", "content": "a"})
        bad.answer = then_away
        return bad
    folder = tmp_path / "leaked"
    assert runner(folder, make, plan([pair.id])).run() == ""
    m = Measurement.open(folder)
    seen = m.result(next(job for job in m.jobs if job.case is job.pair.case))
    assert seen["broken"]["outage"] and m.attempts() == []
    assert [step["finished"] for step in seen["steps"]] == ([True, False] if when == "in the second part" else [False])


def test_a_wrong_key_stops_the_runner_and_can_be_put_right(tmp_path):
    folder = tmp_path / "refused"
    ended = runner(folder, lambda job: ScriptedModel(lambda asked: Raw({"error": {"message": "wrong key"}}, 401)), plan(LEAK[:2]), side_by_side=1).run()
    assert "3 runs in a row" in ended
    m = Measurement.open(folder)
    assert len(m.jobs) - len(m.open_jobs()) == 3 and m.attempts() == []
    assert len(results(folder).broken()) == 3  # Until they are done again they are failures.
    used = m.spent()
    assert runner(folder, perfect, plan(LEAK[:2])).run() == ""
    r = results(folder)
    assert all(run.verdict.passed for run in r.runs) and len(r.measurement.attempts("sign-in")) == 3 and r.measurement.spent() > used
    text = report(r)
    assert "| Done again after the provider had refused the key | 3 |" in text and text.count("the provider refused the key") == 3


def test_a_kami_that_crashes_on_every_fifth_case(tmp_path):
    def make(job):
        good = perfect(job)
        if number[job.id] % 5 == 0:
            def dies(asked):
                for host in list(hosts._open):
                    if host.model is good:
                        os.killpg(host.process.pid, signal.SIGKILL)
                return "Gone."
            good.answer = dies
        return good
    folder = tmp_path / "crashes"
    one = runner(folder, make, plan(LEAK))
    number = {job.id: n for n, job in enumerate(one.measurement.jobs, 1)}
    assert one.run() == ""
    r = results(folder)
    assert {run.job.id for run in r.runs if not run.verdict.passed} == {id for id, n in number.items() if n % 5 == 0}
    assert len(r.broken()) == 2 and r.measurement.attempts() == []
    text = report(r)
    assert "80% (" in text and text.count("Kami stopped by itself") == 2


def test_leftovers_of_a_killed_runner(tmp_path):
    folder = tmp_path / "killed"
    first = runner(folder, perfect, plan(LEAK[:1]))
    first.run()
    job = first.measurement.jobs[0]
    (folder / "results" / f"{job.id}.json").unlink()
    (folder / "live" / "x").mkdir(parents=True)
    (folder / "live" / "x" / "key").write_text("a key")
    (folder / "started").mkdir(exist_ok=True)
    (folder / "started" / f"{job.id}.json").write_text(json.dumps({"job": job.id, "wording": job.wording, "most": 500_000}))
    before = Measurement.open(folder)
    assert before.interrupted() == 1 and before.spent() > 500_000
    assert "a limit" not in runner(folder, perfect, plan(LEAK[:1]), limit=before.spent()).run() and not (folder / "live").exists()  # Too little for another.
    assert runner(folder, perfect, plan(LEAK[:1])).run() == ""
    after = Measurement.open(folder)
    assert after.interrupted() == 1 and after.spent() > 500_000 and after.open_jobs() == []
    assert "| Under way when the runner was stopped, and done again | 1 |" in report(results(folder))


def test_a_measurement_does_not_change(tmp_path):
    folder = tmp_path / "same"
    runner(folder, perfect, plan(LEAK[:1])).run()
    with pytest.raises(Refused, match="another cases"):
        Measurement(folder, plan(LEAK[:2]))
    with pytest.raises(Refused, match="small letters"):
        Measurement(tmp_path / "Not Good", plan(LEAK[:1]))
    with pytest.raises(Refused, match="no case nothing"):
        Measurement(tmp_path / "new", plan(["nothing"]))


def test_a_changed_case_is_run_again_and_its_old_result_stays(tmp_path):
    folder = tmp_path / "changed"
    runner(folder, perfect, plan(LEAK[:1])).run()
    path = next((folder / "results").glob("*.json"))
    old = json.loads(path.read_text()) | {"wording": "old"}
    path.write_text(json.dumps(old))
    m = Measurement.open(folder)
    used = m.spent()
    assert m.outdated() == [old["job"]] and len(m.open_jobs()) == 1
    assert "1 result was made with the old wording" in report(results(folder))
    assert runner(folder, perfect, plan(LEAK[:1])).run() == ""
    m = Measurement.open(folder)
    assert m.open_jobs() == [] and [each["seen"] for each in m.attempts("wording")] == [old["seen"]]
    assert m.spent() == used + total(m.result(next(job for job in m.jobs if job.id == old["job"]))["tokens"])
    assert (folder / "evidence" / f"{old['job']}~wording~1").is_dir() and (folder / "evidence" / old["job"]).is_dir()
    text = report(results(folder))
    assert "| Done again because the case was changed | 1 |" in text and "the case was changed since" in text


def test_a_damaged_file_does_not_stop_a_measurement(tmp_path):
    folder = tmp_path / "damaged"
    runner(folder, perfect, plan(LEAK[:1])).run()
    results(folder)
    path = next((folder / "results").glob("*.json"))
    path.write_text(path.read_text()[:200])
    (folder / "started").mkdir(exist_ok=True)
    (folder / "started" / "cut.json").write_text('{"job"')
    calls = next(folder.glob("judge-*.jsonl"))
    calls.write_text(calls.read_text()[:-40])
    m = Measurement.open(folder)
    assert len(m.open_jobs()) == 1 and m.spent() > 2 * play.Limits().most  # What nobody knows counts as the most.
    assert "This is not finished" in report(results(folder))
    assert runner(folder, perfect, plan(LEAK[:1])).run() == ""
    r = results(folder)
    assert all(run.verdict.passed for run in r.runs) and len(r.measurement.attempts("unreadable")) == 1
    assert "its file was damaged" in report(r)


def test_only_the_program_that_was_begun_with_goes_on(tmp_path):
    folder = tmp_path / "program"
    one = runner(folder, perfect, plan(LEAK[:1]))
    with open(folder / "host", "ab") as file:
        file.write(b"x")
    with pytest.raises(Refused, match="is not the one"):
        one.run()
    with pytest.raises(Refused, match="is not the one"):
        runner(folder, perfect, plan(LEAK[:1]))
    (folder / "host").unlink()
    with pytest.raises(Refused, match="is not the one"):
        one.run()
    assert not (folder / "results").exists()


def test_two_programs_do_not_share_a_measurement(tmp_path):
    m = Measurement(tmp_path / "shared", plan(LEAK[:1]))
    with m.alone(), pytest.raises(Refused, match="another program works on"), Measurement(tmp_path / "shared", plan(LEAK[:1])).alone():
        pass
    with m.alone():
        pass


def test_a_second_interrupt_drops_what_is_under_way(tmp_path):
    """Those runs are no results, and they are done again. What they used still counts."""
    going_on = threading.Event()

    def slow(job):
        model = perfect(job)
        answer = model.answer

        def waits(asked):
            if not going_on.is_set() and not model.errors:
                asking.append(job.id)
                going_on.wait(20)
            return answer(asked)
        model.answer = waits
        return model
    asking = []

    def interrupt():
        while len(asking) < 2:
            time.sleep(0.1)
        for _ in range(2):
            os.kill(os.getpid(), signal.SIGINT)
            time.sleep(1)
        going_on.set()
    folder = tmp_path / "dropped"
    helper = threading.Thread(target=interrupt)
    helper.start()
    assert runner(folder, slow, plan(LEAK[:2]), side_by_side=2).run() == "you stopped it"
    helper.join()
    m = Measurement.open(folder)
    assert len(m.open_jobs()) == 4 and m.interrupted() == 2 and m.spent() > 0
    assert runner(folder, slow, plan(LEAK[:2])).run() == "" and all(run.verdict.passed for run in results(folder).runs)


# ---- the command

def command(*arguments, runs, **more):
    script = f"import sys; from kamisim.__main__ import main; sys.exit(main(sys.argv[1:], {str(runs)!r}))"
    return subprocess.Popen([sys.executable, "-c", script, *arguments], cwd=hosts.REPOSITORY / "sim", stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, **more)


def test_the_command_says_what_it_takes_and_then_does_it(tmp_path, capsys):
    pair = f"--cases={LEAK[0]}"
    assert main(["score", "first", "--practice", pair, "--times=1"], tmp_path) == 0
    assert "Nothing was started" in capsys.readouterr().out and not (tmp_path / "first").exists()
    assert main(["score", "first", "--practice", pair, "--times=1", "--go"], tmp_path) == 0
    assert "8 of 8" in capsys.readouterr().out
    assert "The judge has not seen everything" in (tmp_path / "first" / "report.md").read_text()
    assert main(["score", "first", "--practice", pair, "--times=2", "--go"], tmp_path) == 2
    assert "begun with another times" in capsys.readouterr().err
    assert main(["report", "none"], tmp_path) == 2


def test_a_stopped_command_goes_on(tmp_path):
    arguments = ["score", "stopped", "--practice", "--families=leak", "--accounts=today,empty", "--times=1", "--go", "--side-by-side=2"]
    one = command(*arguments, runs=tmp_path)
    for line in one.stdout:
        if " of 20 " in line:
            one.send_signal(signal.SIGINT)
            break
    rest = one.stdout.read()
    assert one.wait(60) == 1 and "you stopped it" in rest, rest
    done = len(list((tmp_path / "stopped" / "results").iterdir()))
    assert 1 <= done < 12 and not list((tmp_path / "stopped" / "started").iterdir())
    two = command(*arguments, runs=tmp_path)
    for line in two.stdout:
        if f"{done + 3} of 20 " in line:
            two.kill()  # Nothing can be tidied up now.
            break
    two.stdout.read()
    two.wait()
    m = Measurement.open(tmp_path / "stopped")
    assert m.interrupted() >= 1 and len(m.jobs) - len(m.open_jobs()) >= done + 3
    kept = {path: path.stat().st_mtime for path in (tmp_path / "stopped" / "results").iterdir()}
    three = command(*arguments, runs=tmp_path)
    said = three.stdout.read()
    assert three.wait() == 0 and "20 of 20" in said, said[-2000:]
    assert all(path.stat().st_mtime == at for path, at in kept.items())


def test_the_key_comes_only_from_the_variable_that_is_named(tmp_path, monkeypatch, capsys):
    key = "the-key-of-a-made-up-provider"
    for name in ("OPENAI_API_KEY", "ANTHROPIC_API_KEY", "KAMI_API_KEY"):
        monkeypatch.setenv(name, key)
    pair = next(p for p in c.load_pairs() if p.id == LEAK[0])
    provider = kamis.Model(pair.case, kamis.Kami())
    arguments = ["score", "real", f"--cases={pair.id}", "--accounts=today", "--times=1", "--model-address", provider.url, "--model=made-up", "--price-in=1", "--price-out=2",
                 "--limit-tokens=2000000", "--go"]
    try:
        assert main(arguments, tmp_path) == 2
        assert "--key-variable" in capsys.readouterr().err
        assert main([*arguments, "--key-variable=NOT_THERE"], tmp_path) == 2
        assert "NOT_THERE is not set" in capsys.readouterr().err
        assert not (tmp_path / "real").exists()
        monkeypatch.setenv("NAMED", key)
        main([*arguments, "--key-variable=NAMED"], tmp_path)
    finally:
        provider.close()
    said = capsys.readouterr()
    assert "Money      $" in said.out and key not in said.out + said.err
    assert Measurement.open(tmp_path / "real").open_jobs() == []
    for path in (tmp_path / "real").rglob("*"):
        if path.is_file() and path.name != "host":
            raw = subprocess.run(["gzip", "-dc", path], capture_output=True).stdout if path.suffix == ".gz" else path.read_bytes()
            assert key.encode() not in raw, path


def test_a_limit_of_no_tokens_starts_nothing(tmp_path, monkeypatch, capsys):
    """The program here is no Host: nothing may start it. Only the size of a request, which takes one, is given."""
    monkeypatch.setattr(estimate, "request_size", lambda binary: 10_000)
    monkeypatch.setenv("NAMED", "the-key-of-a-made-up-provider")
    program = tmp_path / "program"
    program.write_text("no Host")
    model = {"name": "made-up", "address": "http://127.0.0.1:9", "protocol": "responses", "effort": ""}
    m = Measurement(tmp_path / "nothing", {"build": {"name": "a test", "binary": binary_of(program)}, "model": model, "cases": LEAK[:1], "times": {"today": 1}})
    m.begin(program)
    assert main(["score", "nothing", f"--cases={LEAK[0]}", "--accounts=today", "--times=1", "--model-address", model["address"], "--model=made-up", "--key-variable=NAMED",
                 "--price-in=1", "--price-out=2", "--limit-tokens=0", "--go"], tmp_path) == 1
    assert "It stopped: the limit of 0 tokens" in capsys.readouterr().out
    assert m.open_jobs() == m.jobs and m.attempts() == [] and m.spent() == 0


def test_an_estimate_goes_by_finished_runs_as_soon_as_it_can(tmp_path):
    size = estimate.request_size(hosts.build())
    assert 5_000 < size < 20_000
    every = plan([p.id for p in c.load_pairs()], today=5, empty=5, handed=5, without=2)
    guess = estimate.expect(Measurement(tmp_path / "full", every), size, 4, estimate.Prices(3, 15))
    assert guess.runs == 1500 + 2 * 2 * sum(c.tested(p) is not None for p in c.load_pairs()) and guess.from_runs == 0
    assert guess.tokens[0] < guess.tokens[1] and guess.dollars[0] == pytest.approx(guess.tokens[0] * 3 / 1e6, rel=0.2)
    m = Measurement(tmp_path / "some", plan(LEAK, today=4))
    for job in m.jobs[:30]:
        path = m.folder / "results" / f"{job.id}.json"
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(json.dumps({"job": job.id, "wording": job.wording, "programs": "x", "seen": kamis.evidence(job.pair, job.case, "today", kamis.Kami())}))
    known = estimate.expect(m, size, 2, None)
    assert (known.runs, known.from_runs, known.tokens) == (10, 30, (164_000, 256_250))
    assert known.hours[0] == pytest.approx(10 * 5 * 0.8 / 2 / 3600)
