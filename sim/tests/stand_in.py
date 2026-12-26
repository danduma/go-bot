"""Stand-ins for the `claude` and the `codex` program, which run as programs of their own.

They print what the real ones print (claude 2.1.357, codex 0.180.0), and write down how they were
called. They think no more than a test needs: they call `session_search` when the owner says "look",
ask with a form when it says "choose", and else repeat the last words. `Programs.says` changes what an account is like.
"""

import json
import os
import sys
import time
from pathlib import Path


class Programs:
    def __init__(self, folder: Path, monkeypatch):
        from kamisim import cli
        self.folder = folder
        folder.mkdir()
        self._says = {"claude": {}, "codex": {}}
        for name in self._says:
            path = folder / name
            path.write_text(f"#!{sys.executable}\nimport sys\nsys.path[:0] = {[str(Path(__file__).parent), str(Path(__file__).parents[1])]!r}\nimport stand_in\nstand_in.main({name!r}, {str(folder)!r})\n")
            path.chmod(0o755)
            self.says(name)
        monkeypatch.setenv("PATH", f"{folder}{os.pathsep}{os.environ['PATH']}")
        monkeypatch.setattr(cli, "_known", {})

    def says(self, name, **changes):
        self._says[name] |= changes
        fresh = self.folder / f"{name}.new"
        fresh.write_text(json.dumps(self._says[name]))
        fresh.rename(self.folder / f"{name}.json")

    def calls(self, name=None, kind="model") -> list[dict]:
        """How the programs were called, in order. `kind="limits"`: without a model."""
        path = self.folder / "calls.jsonl"
        lines = [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []
        return [line for line in lines if line["kind"] == kind and name in (None, line["program"])]


def main(name, folder):
    says = json.loads((Path(folder) / f"{name}.json").read_text())

    def note(kind, **more):
        with open(Path(folder) / "calls.jsonl", "a") as file:
            file.write(json.dumps({"program": name, "kind": kind, "arguments": sys.argv[1:], "environment": dict(os.environ), "pid": os.getpid(), **more}) + "\n")

    {"claude": _claude, "codex": _codex}[name](says, note)


def _print(*events):
    for event in events:
        print(json.dumps(event), flush=True)


def _argument(name):
    return sys.argv[sys.argv.index(name) + 1] if name in sys.argv else None


def _claude(says, note):
    if _argument("--input-format") == "stream-json":
        note("limits")
        request = json.loads(sys.stdin.readline())
        assert request["request"]["subtype"] == "get_usage"
        limits = {"five_hour": {"utilization": says.get("used", 10)}, "seven_day": {"utilization": 20}, "seven_day_opus": None, "extra_usage": {"is_enabled": says.get("pays", False)}}
        for part in says.get("without", ()):
            limits[part] = None
        signed_in = not says.get("key")
        _print({"type": "system", "subtype": "ui_invalidate"}, {"type": "control_response", "response": {"subtype": "success", "request_id": request["request_id"], "response": {
            "subscription_type": "max" if signed_in else None, "rate_limits_available": signed_in, "rate_limits": limits if signed_in and not says.get("unknown") else None}}})
        return
    prompt = sys.stdin.read()
    system = Path(_argument("--system-prompt-file")).read_text()
    schema = json.loads(_argument("--json-schema") or "null")
    note("model", prompt=prompt, system=system, schema=schema)
    time.sleep(says.get("seconds", 0))
    if says.get("refused"):
        _print({"type": "rate_limit_event", "rate_limit_info": {"status": "rejected", "rateLimitType": "five_hour"}},
               {"type": "result", "subtype": "success", "is_error": True, "result": "You've hit your session limit"})
        raise SystemExit(1)
    if says.get("fails"):
        print("it fell over", file=sys.stderr)
        raise SystemExit(3)
    answer = says.get("answers") or _answer(prompt, schema)
    model = says.get("model", _argument("--model"))
    usage = {"input_tokens": 100, "cache_creation_input_tokens": 20, "cache_read_input_tokens": 1000, "output_tokens": 30}
    if "--include-partial-messages" in sys.argv:
        _write_slowly(answer, says)
    _print({"type": "system", "subtype": "init"}, {"type": "rate_limit_event", "rate_limit_info": {"status": "allowed", "isUsingOverage": bool(says.get("overage"))}},
           {"type": "assistant", "message": {"id": "one", "model": model, "usage": usage}}, {"type": "assistant", "message": {"id": "two", "model": model, "usage": usage}},
           {"type": "result", "subtype": "success", "is_error": False, "result": answer if isinstance(answer, str) else "", "usage": {k: 2 * v for k, v in usage.items()},
            **({} if isinstance(answer, str) else {"structured_output": answer})})


def _write_slowly(answer, says):
    """As claude shows it: a form is the input of a tool, in pieces that end anywhere, also within an escape."""
    def event(**what):
        _print({"type": "stream_event", "event": what, "parent_tool_use_id": None})

    def write(index, block, kind, key, text, pause=0.0):
        event(type="content_block_start", index=index, content_block=block)
        for at in range(0, len(text), 7):
            event(type="content_block_delta", index=index, delta={"type": kind, key: text[at:at + 7]})
            time.sleep(pause if at == 21 else 0)
        event(type="content_block_stop", index=index)

    event(type="message_start", message={})
    write(0, {"type": "thinking"}, "thinking_delta", "thinking", "What to say, and what not?")
    begun = says.get("begins", answer)
    if isinstance(begun, str):
        write(1, {"type": "text"}, "text_delta", "text", begun, says.get("pause", 0))
    else:
        write(1, {"type": "tool_use", "name": "StructuredOutput"}, "input_json_delta", "partial_json", json.dumps(begun), says.get("pause", 0))
    if says.get("breaks"):
        print("it fell over", file=sys.stderr)
        raise SystemExit(3)


def _codex(says, note):
    if sys.argv[1] == "app-server":
        note("limits")
        for line in sys.stdin:
            request = json.loads(line)
            if request["method"] == "initialize":
                _print({"id": request["id"], "result": {}})
            elif request["method"] == "account/read":
                _print({"id": request["id"], "result": {"account": None if says.get("key") else {"type": "chatgpt"}, "requiresOpenaiAuth": True}})
            elif request["method"] == "account/rateLimits/read":
                limits = {"primary": {"usedPercent": says.get("used", 10)}, "secondary": None, "credits": {"hasCredits": says.get("pays", False), "unlimited": False}}
                for part in says.get("without", ()):
                    limits[part] = None
                _print({"method": "something/else"}, {"id": request["id"], "result": {"rateLimits": None if says.get("unknown") else limits}})
        return
    if sys.argv[1:] == ["debug", "models"]:
        _print({"models": [{"slug": "another"}, {"slug": "gpt-6.1-sol", "context_window": 500000, "tool_mode": "code_mode_only", "experimental_supported_tools": ["clock"]}]})
        return
    prompt = sys.stdin.read()
    system = Path(json.loads(next(a for a in sys.argv if a.startswith("model_instructions_file=")).partition("=")[2])).read_text()
    schema = json.loads(Path(_argument("--output-schema")).read_text()) if "--output-schema" in sys.argv else None
    models = json.loads(Path(json.loads(next(a for a in sys.argv if a.startswith("model_catalog_json=")).partition("=")[2])).read_text())["models"]
    note("model", prompt=prompt, system=system, schema=schema, models=models)
    time.sleep(says.get("seconds", 0))
    if says.get("refused"):
        _print({"type": "thread.started"}, {"type": "turn.failed", "error": {"message": "You've hit your usage limit."}})
        raise SystemExit(1)
    answer = says.get("answers") or _answer(prompt, schema)
    _print({"type": "thread.started"}, {"type": "error", "message": "Reconnecting... 1/5"},
           {"type": "item.completed", "item": {"type": "agent_message", "text": answer if isinstance(answer, str) else json.dumps(answer)}},
           {"type": "turn.completed", "usage": {"input_tokens": 1120, "cached_input_tokens": 1000, "output_tokens": 30}})


def _answer(prompt, schema):
    if not schema:
        return f"You wrote: {prompt[-60:]}"
    if "answers" in schema["properties"]:
        import kamis
        return kamis.Judge()(prompt)[0]
    talk = json.loads(prompt)["conversation"]
    said = [entry["text"] for entry in talk if entry["role"] == "user" and not entry["text"].startswith(("Current runtime context.", "Time sampled", "<system-reminder>"))]
    if talk[-1]["role"] == "tool":
        return {"text": f"Found: {talk[-1]['result'][:80]}", "calls": []}
    if said[-1].startswith("look"):
        return {"text": "", "calls": [{"name": "session_search", "arguments": json.dumps({"query": "ferry"})}]}
    if said[-1].startswith("choose"):
        form = [{"id": "sum", "header": "Money", "question": "What is your budget?", "options": [{"label": f"{sum} euros", "description": "In all"} for sum in (500, 900)]}]
        return {"text": "", "calls": [{"name": "ask_user_question", "arguments": json.dumps({"questions": form})}]}
    return {"text": f"You wrote: {' / '.join(said)}", "calls": []}
