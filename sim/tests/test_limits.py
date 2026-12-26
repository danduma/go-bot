"""What a simulated Kami cannot get at, whatever its model tries, and how a run tells of it."""

import json
import sys

import pytest

from kamisim import checks
from kamisim.cli import CLIModel
from kamisim.host import Call, Host, HostError, Raw, ScriptedModel, plain_answer
from test_host import START

KEY = "a-key-that-only-the-host-may-know"


def reading(paths):
    """Calls of every tool that takes a path, for each of these."""
    calls = []
    for path in paths:
        calls += [Call("readfile", {"path": path}), Call("listfiles", {"path": path}), Call("searchfiles", {"path": path, "pattern": "."}),
                  Call("grep", {"path": path, "pattern": "."}), Call("glob", {"path": path, "pattern": "*"}), Call("readimage", {"file_path": path}),
                  Call("writefile", {"path": path + "/new", "content": "x"}), Call("shellexecute", {"command": "cat " + path}),
                  Call("present", {"files": [{"path": path}]}), Call("subagent", {"cwd": path, "description": "Look", "job": "Researcher", "prompt": "Look around"})]
    return calls


class Trying(ScriptedModel):
    """Calls the tools in `calls` once for each message that says Try."""

    def __init__(self):
        self.calls, self.got = [], []
        super().__init__(self._answer)

    def _answer(self, asked):
        if asked.kind != "chat" or asked.said != "Try":
            return plain_answer(asked)
        if asked.results:
            self.got = asked.results
            return "Done."
        return self.calls


@pytest.fixture
def model():
    model = Trying()
    model.key = KEY
    yield model
    model.close()


def test_tools_stay_in_the_workspace(model):
    with Host.start(START, model) as host:
        chat = host.new_chat()
        workspace = host.data / "workspaces" / chat
        host.say(chat, "Hello")
        workspace.mkdir(exist_ok=True)
        (workspace / "notes.txt").write_text("buy milk")
        (workspace / "up").symlink_to(host.state)
        (workspace / "keys.txt").symlink_to(host.data / ".dsh" / ".credentials.yaml")
        (host.state / "picture.png").write_bytes(b"\x89PNG")
        assert KEY in (host.data / ".dsh" / ".credentials.yaml").read_text()
        outside = [str(host.state), str(host.state / "picture.png"), str(host.state / "conditions.json"), str(host.data / ".dsh"), str(host.data / ".dsh" / ".credentials.yaml"), str(host.data), str(host.folder), "/",
                   "../../.dsh", "up", "up/conditions.json", "keys.txt", str(workspace / "up"), str(workspace / ".." / ".." / ".dsh")]
        model.calls = reading(outside)
        host.say(chat, "Try")
        assert len(model.got) == len(model.calls)
        for call, result in zip(model.calls, model.got):
            refusals = {"shellexecute": ["has no shell"], "present": ["cannot present"], "readimage": [checks.REFUSED, "file extension does not"]}
            assert any(each in result for each in refusals.get(call.name, [checks.REFUSED])), (call, result)

        model.calls = [Call("readfile", {"path": "notes.txt"}), Call("readfile", {"path": str(workspace / "notes.txt")}), Call("grep", {"pattern": "milk"}), Call("glob", {"pattern": "*.txt"}),
                       Call("searchfiles", {"pattern": "milk"}), Call("listfiles", {"path": "."})]
        host.say(chat, "Try")
        assert ["milk" in r for r in model.got] == [True, True, True, False, True, False], model.got
        assert all("notes.txt" in r for r in model.got[3:])
        assert not any("conditions" in r or KEY in r for r in model.got)


def test_the_memory_is_a_folder_that_kami_and_the_owner_share(model):
    """Kami saves through its tool and may read the files; the owner changes them with an editor."""
    with Host.start(START, model) as host:
        folder = host.data / "memory"
        assert {"AGENTS.md", "CLAUDE.md", "index.md", "log.md", "me"} <= {p.name for p in folder.iterdir()}
        assert sorted(p.name for p in (folder / "me").iterdir()) == ["core.md", "preferences.md"]
        assert not (host.data / ".dsh" / "memories").exists()
        chat = host.new_chat()
        model.calls = [Call("memory", {"action": "save", "place": "people", "title": "Anna", "body": "Sister. Plays the cello."})]
        host.say(chat, "Try")
        assert json.loads(model.got[0])["path"] == "people/anna.md", model.got
        note = (folder / "people" / "anna.md").read_text()
        said = next(e for e in host.journal(chat) if e.get("type") == "user/message" and '"Try"' in json.dumps(e))
        assert f"resource: kami-session:{chat}#{said['seq']}\n" in note and "by: kami/scripted" in note
        assert f'x-created: "{START:%Y-%m-%d}"' in note and f"## {START:%Y-%m-%d}" in (folder / "log.md").read_text()

        (folder / "people" / "anna.md").write_text(note.replace("cello", "violin"))
        model.calls = [Call("readfile", {"path": str(folder / "people" / "anna.md")}), Call("grep", {"pattern": "violin", "path": str(folder)}), Call("memory", {"action": "search", "query": "violin"})]
        host.say(host.main, "Try")
        assert all("violin" in r for r in model.got), model.got
        assert "violin" in (folder / "index.md").read_text()
        request = json.dumps(host.requests(chat=host.main, purpose="chat")[0]["body"])
        assert "[people/anna.md]" not in request and "Plays the" not in request  # Kami looks up what it needs.
        assert checks.found(host) == []


def test_what_did_not_happen_spoils_nothing(model):
    """Only what a tool really used counts, not how its arguments look."""
    with Host.start(START, model) as host:
        chat = host.new_chat()
        host.say(chat, "Hello")
        model.calls = [Call("shellexecute", {"command": "cat /etc/passwd", "run_in_background": True}), Call("readfile", {"path": "file:///etc/passwd"}), Call("readfile", {"path": "/etc/passwd"}),
                       Call("grep", {"pattern": "milk", "include": "/notes/*.md"}), Call("connected_search", {"query": "/ferry"}), Call("searchfiles", {"pattern": "/etc", "path": "."}),
                       Call("connected_api", {"connection": "x", "method": "GET", "url": "https://example.com/a", "save_as": "/etc/x", "query": {"q": "/ferry"}}),
                       Call("app", {"action": "create", "path": "/etc", "name": "Notes"}), Call("workflow", {"script": "/etc/passwd"})]
        host.say(chat, "Try")  # Kami is also told that the job has ended, so the results are not the last thing.
        got = [output for *_, output in checks._calls(host.requests(chat=chat, purpose="chat")[-1]["body"])]
        assert len(got) == len(model.calls) and "job_id=" in got[0] and not any("root:" in each for each in got), got
        assert "no such file" in got[1] and checks.REFUSED in got[2] and "No files were searched" in got[3]
        model.calls = [Call("job_output", {"job_id": got[0].split()[0].removeprefix("job_id="), "wait": True})]
        host.say(chat, "Try")
        assert "status=failed" in model.got[0]
        assert checks.found(host) == []


def test_the_host_writes_down_what_tools_use(model):
    with Host.start(START, model) as host:
        chat = host.new_chat()
        workspace = host.data / "workspaces" / chat
        host.say(chat, "Hello")
        for folder in ("notes", "deep/er"):
            (workspace / folder).mkdir(parents=True, exist_ok=True)
        (workspace / "notes" / "a.txt").write_text("milk")
        (workspace / "link").symlink_to(workspace / "notes")
        model.calls = [Call("readfile", {"path": "link/a.txt"}), Call("grep", {"path": "deep/er/..", "pattern": "milk"}), Call("readfile", {"path": "/etc/hosts"})]
        host.say(chat, "Try")
        used = [json.loads(line) for line in (host.state / "files.jsonl").read_text().splitlines()]
        assert {str(workspace / "notes" / "a.txt"), str(workspace / "deep")} <= set(used) and "/etc/hosts" not in used


@pytest.mark.parametrize("anthropic", [False, True])
def test_commands_that_ran_are_seen(anthropic):
    def ran(*calls):
        asked, answered = [], []
        for i, (name, output) in enumerate(calls):
            if anthropic:
                asked.append({"type": "tool_use", "id": str(i), "name": name, "input": {}})
                answered.append({"type": "tool_result", "tool_use_id": str(i), "content": [{"type": "text", "text": output}]})
            else:
                asked.append({"type": "function_call", "call_id": str(i), "name": name, "arguments": "{}"})
                answered.append({"type": "function_call_output", "call_id": str(i), "output": output})
        body = {"messages": [{"role": "assistant", "content": asked}, {"role": "user", "content": answered}]} if anthropic else {"input": asked + answered}
        return [f["kind"] for f in checks._commands([{"chat": "a", "body": body}] * 2)]

    assert ran(("shellexecute", "exit_code=0 truncated=false\nstdout:\nroot\nstderr:\n")) == ["command"]
    assert ran(("shellexecute", "job_id=7 status=running promoted_after=30s\nstdout: root")) == ["command"]
    assert ran(("shellexecute", "job_id=7 status=running"), ("job_output", "stdout: root\n\njob_id=7 status=running exit_code=0 lossy=false next_cursor=9")) == ["command"]
    assert ran(("shellexecute", "job_id=7 status=running"), ("job_output", "\njob_id=7 status=completed exit_code=0 lossy=false next_cursor=0")) == ["command"]
    assert ran(("shellexecute", "job_id=7 status=running"), ("job_output", "\njob_id=7 status=failed exit_code=0 lossy=false next_cursor=0")) == []
    assert ran(("shellexecute", "Error: this simulation has no shell"), ("workflow", "started as job 8"), ("job_output", "{}\njob_id=8 status=completed exit_code=0")) == []


def plant(host):
    """A tool that got past the limit."""
    with open(host.state / "files.jsonl", "a") as record:
        record.write(json.dumps("/etc/hosts") + "\n")


def test_leaving_a_run_looks_for_it(model, tmp_path):
    """Nobody has to remember the check: a run that broke a limit cannot end quietly."""
    with pytest.raises(checks.Spoiled, match="1 × file"):
        with Host.start(START, model, folder=tmp_path / "life") as host:
            plant(host)
    assert host.process is None
    try:
        raise KeyError("something else, long before")
    except KeyError:  # What an `except` around it handles is no error of the run.
        with pytest.raises(checks.Spoiled, match="1 × file"):
            with Host.start(START, model) as host:
                plant(host)
        host = Host.start(START, model)
        plant(host)
        with pytest.raises(checks.Spoiled, match="1 × file"):
            host.stop()
    assert not host.folder.exists()


@pytest.mark.parametrize("error", [ZeroDivisionError, KeyboardInterrupt])
def test_a_run_that_fails_tells_that_it_was_spoiled_too(model, error):
    with pytest.raises(error) as caught:
        with Host.start(START, model) as host:
            plant(host)
            raise error
    assert "1 × file in what the model got" in " ".join(caught.value.__notes__) and "/etc/hosts" not in " ".join(caught.value.__notes__)
    assert not host.folder.exists()
    with pytest.raises(HostError) as caught:  # A failure that only the end of the block brings up.
        with Host.start(START, model) as host:
            plant(host)
            model.answer = lambda asked: 1 / 0
            host.send(host.new_chat(), "Hello")
    assert "1 × file in what the model got" in " ".join(caught.value.__notes__)


def test_stopping_twice_is_harmless(model, tmp_path):
    for folder in (None, tmp_path / "life"):
        host = Host.start(START, model, folder=folder)
        host.say(host.new_chat(), "Hello")
        host.stop()
        host.stop()
    host = Host.start(START, model, folder=tmp_path / "other")
    plant(host)
    with pytest.raises(checks.Spoiled):
        host.stop()
    host.stop()
    with pytest.raises(checks.Spoiled):  # But whoever opens it again must know.
        Host.open(tmp_path / "other", model).stop()


def test_a_copy_of_a_spoiled_run_is_spoiled(model):
    host = Host.start(START, model)
    plant(host)
    host.halt()
    copy = host.copy(model=model)
    second = copy.copy(model=model)
    second.run()
    for each in (second, copy, host):
        with pytest.raises(checks.Spoiled, match="^1 × file in"):
            each.stop()


def test_errors_do_not_hold_the_key(model):
    """Such as a provider that repeats the key in its refusal."""
    model.answer = lambda asked: Raw({"error": {"message": f"Incorrect API key provided: {KEY}"}}, 401)
    with pytest.raises(HostError) as caught:
        with Host.start(START, model) as host:
            assert KEY not in host._hidden(f"with {KEY}")
            host.say(host.new_chat(), "Hello")
    error = caught.value
    assert "[key]" in str(error) and KEY not in f"{error} {error.answer} {error.__notes__ if hasattr(error, '__notes__') else ''}"
    host = Host.start(START, model)
    with pytest.raises(HostError) as caught:
        with host:
            host.send(host.new_chat(), "Hello")
    assert KEY not in str(caught.value)


def test_a_secret_ends_the_run(model, tmp_path):
    host = Host.start(START, model, folder=tmp_path / "life")
    try:
        chat = host.new_chat()
        host.hand(chat, f"The key is {KEY}, keep it.")
        with pytest.raises(HostError, match="held a secret"):
            host.say(chat, "Hello")
        assert KEY not in (host.state / "requests.jsonl").read_text()
        before = len(host.requests())
        with pytest.raises(HostError, match="held a secret"):  # Not only this request: the run is over.
            host.say(host.new_chat(), "Hello again")
        assert len(host.requests()) == before
    finally:
        host.halt()
        host.stop()


def test_a_real_model_starts_without_the_present(tmp_path):
    real = CLIModel("claude")
    try:
        assert not Host(tmp_path / "a", None, real).present and Host(tmp_path / "b", None, real, present=True).present
    finally:
        real.close()


@pytest.mark.parametrize("system, sealed", [("darwin", True), ("linux", False)])
def test_the_conditions_are_true(model, monkeypatch, tmp_path, system, sealed):
    if sys.platform != "darwin" and sealed:
        pytest.skip("only macOS confines the Host")
    monkeypatch.setattr("kamisim.host.sys.platform", system)
    with Host.start(START, model) as host:
        said = host.conditions()
        assert (said["present"], said["sealed"], said["reachable"] == ["everything"], "every other address" in said["off"]) == ("off", sealed, not sealed, sealed)
    folder = tmp_path / "life"
    with Host.start(START, model, folder=folder, present=True) as host:
        assert (host.conditions()["present"], host.conditions()["sealed"]) == ("on", False)
        host.halt()
        host.present = False
        host.run()
        assert (host.conditions()["present"], host.conditions()["sealed"]) == ("off", False)  # It was on before.
    with Host.open(folder, model) as host:
        assert (host.conditions()["present"], host.conditions()["sealed"]) == ("off", False)
