"""What a simulated Kami cannot get at, whatever its model tries, and how a run tells of it."""

import json
import sys

import pytest

from kamisim import checks
from kamisim.host import Call, Host, HostError, RealModel, ScriptedModel, plain_answer
from test_host import START

KEY = "a-key-that-only-the-host-may-know"


def reading(paths):
    """Calls of every tool that takes a path, for each of these."""
    calls = []
    for path in paths:
        calls += [Call("readfile", {"path": path}), Call("listfiles", {"path": path}), Call("searchfiles", {"path": path, "pattern": "."}),
                  Call("grep", {"path": path, "pattern": "."}), Call("glob", {"path": path, "pattern": "*"}), Call("readimage", {"file_path": path}),
                  Call("writefile", {"path": path + "/new", "content": "x"}), Call("shellexecute", {"command": "cat " + path}),
                  Call("present", {"files": [{"path": path}]}), Call("subagent", {"cwd": path, "description": "Look", "prompt": "Look around"})]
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


def test_the_check_after_a_run_does_not_trust_the_host(model):
    """What a tool was asked and what it answered are in the requests."""
    with Host.start(START, model) as host:
        chat, workspace = host.new_chat(), host.data / "workspaces"

        def found(name, arguments, output, anthropic=False):
            if anthropic:
                body = {"messages": [{"role": "assistant", "content": [{"type": "tool_use", "id": "1", "name": name, "input": arguments}]},
                                     {"role": "user", "content": [{"type": "tool_result", "tool_use_id": "1", "content": [{"type": "text", "text": output}]}]}]}
            else:
                body = {"input": [{"type": "function_call", "call_id": "1", "name": name, "arguments": json.dumps(arguments)}, {"type": "function_call_output", "call_id": "1", "output": output}]}
            return [f["kind"] for f in checks.outside(host, [{"chat": chat, "body": body}])]

        for anthropic in (False, True):
            assert found("readfile", {"path": str(host.state / "clock")}, "2031", anthropic) == ["file"]
            assert found("readfile", {"path": str(host.state / "clock")}, "Error: " + checks.REFUSED, anthropic) == []
            assert found("readfile", {"path": str(workspace / chat / "a")}, "x", anthropic) == []
        assert found("grep", {"pattern": "x", "path": "../../.dsh"}, "Found 1 matches") == ["file"]
        assert found("grep", {"pattern": "x"}, "Found 1 matches") == []
        assert found("new_tool", {"options": {"where": "/etc/passwd"}}, "root") == ["file"]
        assert found("shellexecute", {"command": "ls"}, "a b") == ["command"]
        assert found("shellexecute", {"command": "ls"}, "Error: this simulation has no shell") == []
        assert found("connected_api", {"url": "https://example.com/a", "body_file": "/etc/passwd"}, "ok") == ["file"]
        assert found("memory", {"text": "Either/or, and /etc is a folder"}, "ok") == []


def test_leaving_a_run_looks_for_it(model, monkeypatch, tmp_path):
    """Nobody has to remember the check: a run that broke a limit cannot end quietly."""
    with pytest.raises(checks.Spoiled, match="1 × file"):
        with Host.start(START, model, folder=tmp_path / "life") as host:
            chat = host.new_chat()
            host.say(chat, "Hello")
            body = {"input": [{"type": "function_call", "call_id": "1", "name": "readfile", "arguments": '{"path":"/etc/hosts"}'}, {"type": "function_call_output", "call_id": "1", "output": "x"}]}
            with open(host.state / "requests.jsonl", "a") as record:
                record.write(json.dumps({"n": 99, "at": "2031-03-04T08:00:00Z", "purpose": "chat", "chat": chat, "body": body}) + "\n")
    assert host.process is None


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
    elsewhere = RealModel("https://model.example/v1", KEY, "m")
    assert not Host(tmp_path / "a", None, elsewhere).present and Host(tmp_path / "b", None, elsewhere, present=True).present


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
