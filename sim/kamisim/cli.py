"""The real models of a simulation: the `claude` and the `codex` program of this computer.

    complete("Write what Ana says next: …")          # a text; codex takes over if claude cannot
    CLIModel("claude:claude-opus-5-6")               # the model of a Host, with its tools

They answer from the owner's subscriptions. No simulation uses an API key, a model's address or paid
credits: a program gets nothing of this shell, and is asked how it is signed in, how much of the plan
is used and whether credits can pay for more, before it gets any work. It gets none if they can
(`Spent`), or if it does not know (`Unavailable`). That question costs nothing, because no model
answers it.

A program is only made to write. It has no tools, files, settings or saved sessions. When Kami's
model wants to use a tool, it says so in its answer, and the Host does it, as with any model.

With `streams=True`, CLIModel passes the words of claude on to the Host while it still writes them, so
that the time to the first text can be measured (front.py).

Every call that belongs to a run is written down beside it, without its words (attempts.py).
"""

from __future__ import annotations

import contextlib
import io
import json
import os
import re
import secrets
import shutil
import signal
import subprocess
import tempfile
import threading
import time
from collections import Counter
from collections.abc import Callable
from dataclasses import dataclass
from pathlib import Path

from . import attempts
from .host import Asked, Call, ScriptedModel

Hear = Callable[[str], None]  # Gets a piece of the answer as soon as it is written.

EFFORT = "medium"
ORDER = ("claude", "codex")  # Who is asked first, and who takes over.

LOOK_AGAIN = 600.0  # seconds until a plan is looked at again, used up or not


class Unavailable(Exception):
    """The program did not work: it is not there, fell over or hangs. Another try can help.

    `kind` is what was wrong in one word, for the record of attempts."""

    kind = "failed"

    def __init__(self, text: str = "", kind: str = ""):
        super().__init__(text)
        self.kind = kind or self.kind


class Spent(Unavailable):
    """The subscription does not pay for more now, or there is none. Another try does not help."""

    kind = "quota"


@dataclass(frozen=True)
class Said:
    value: object  # A text, or what the form asked for. None: nothing that can be used.
    context: int = 0  # tokens of one request, with what the provider still had
    cached: int = 0
    out: int = 0
    tokens: int = 0  # all that the call used; a program can ask its model twice for one answer
    model: str = ""  # that has answered, if the program says so


@dataclass(frozen=True)
class Plan:
    used: float  # percent of the limit that is nearest
    pays: bool  # whether credits can pay for more


_known: dict[str, tuple[float, str, str]] = {}  # by program and model: until when, and why it is not asked, in a sentence and in a word
_looking = threading.Lock()

_OWN = ("HOME", "USER", "LOGNAME", "LANG", "TMPDIR")
_LIMIT = re.compile(r"\b(usage|session|weekly|daily|monthly|spend|opus|sonnet) limit|hit your .{0,30}limit|limit reached|out of .{0,20}(usage|credits)", re.I)


class Program:
    """One of the two programs. A subclass knows its command and how to read what it prints."""

    program = ""
    patience = 280.0  # seconds. The Host gives up on a request after 300.
    a_call = 0  # Tokens for one call of the judge with 36 questions, as many as eight steps have. From calls with 12 and with 69.

    def __init__(self, model: str, effort: str = EFFORT):
        self.model, self.effort = model, effort
        self._running: set[subprocess.Popen] = set()
        self._stopped = False

    @property
    def name(self) -> str:
        return f"{self.program}:{self.model}"

    def ask(self, prompt: str, system: str, schema: dict | None = None, hear: Hear | None = None) -> Said:
        """The answer to a prompt: a text, or with a schema what has that form.

        `hear` gets the text, or the form's `text`, in pieces while it is written, if the program shows them."""
        said, began, result, seconds = None, None, "", None
        try:
            self._look()
            began = time.monotonic()
            said = self._ask(prompt, system, schema, hear)
            result = "ok" if _usable(said.value, schema) else "no_answer"
            return said
        except BaseException as error:
            result = attempts.why(error)
            raise
        finally:
            if began is not None:
                seconds = round(time.monotonic() - began, 2)
            attempts.note(requested=self.name, reported=said and said.model or None, effort=self.effort, called=began is not None, result=result, seconds=seconds,
                          tokens=said and {"context": said.context, "cached": said.cached, "out": said.out, "total": said.tokens})

    def _ask(self, prompt, system, schema, hear) -> Said:
        hears = hear and self.hearing(hear, schema is not None)
        try:
            with tempfile.TemporaryDirectory(prefix="kami-cli-") as folder:
                place = Path(folder)
                (place / "empty").mkdir()
                (place / "system.txt").write_text(system)
                ended, printed, complaint = self._run([*self.arguments(place, schema), *(self.live if hears else ())], prompt, place / "empty", hears)
            said = self.read(printed, schema is not None)
        except Spent as spent:
            _known[self.name] = time.monotonic() + LOOK_AGAIN, str(spent), spent.kind
            raise
        if said is None or ended:
            raise Unavailable(f"{self.program} ended with {ended}: {(complaint or printed).strip()[-300:]}", "stopped" if self._stopped else "")
        return said

    def stop(self):
        """Ends what runs for this one, for good."""
        self._stopped = True
        for process in list(self._running):
            _end(process)

    def _look(self):
        """Raises Spent if the subscription would not pay for a call, or credits could. Unavailable if that is not known."""
        with _looking:
            until, why, kind = _known.get(self.name, (0.0, "", ""))
            if time.monotonic() >= until:
                try:
                    plan, why, kind = self.plan(), "", Spent.kind
                except Spent as spent:
                    why, kind = str(spent), spent.kind
                else:
                    if not plan:  # Not kept, so that the next call looks again.
                        raise Unavailable(f"{self.program} does not say how much of its plan is used, or whether credits can pay for more", "unknown")
                    # No program has a switch to keep one call off credits, and no share of the plan is
                    # safe: the size of an answer is not known before, and several can run at once.
                    if plan.pays:
                        why = f"paid credits are turned on for {self.program}, so a call could cost money"
                    elif plan.used >= 100:
                        why = f"{plan.used:.0f}% of the plan of {self.program} is used"
                _known[self.name] = time.monotonic() + LOOK_AGAIN, why, kind
        if why:
            raise Spent(why, kind)

    # -- running it

    def _start(self, arguments, place, more=None) -> subprocess.Popen:
        path = shutil.which(self.program)
        if not path:
            raise Unavailable(f"there is no program {self.program}", "missing")
        if self._stopped:
            raise Unavailable(f"{self.program} was stopped", "stopped")
        # Nothing else of this shell: a key in it would be used instead of the owner's sign-in.
        environment = {k: os.environ[k] for k in _OWN if k in os.environ} | self.settings | (more or {})
        environment["PATH"] = os.pathsep.join([str(Path(path).parent), "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"])
        process = subprocess.Popen([path, *arguments], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, cwd=place, env=environment, start_new_session=True)
        self._running.add(process)
        return process

    def _run(self, arguments, text, place, hears=None) -> tuple[int, str, str]:
        """`hears` gets each line that is printed, at once."""
        process = self._start(arguments, place, self.live_settings if hears else None)
        try:
            printed, complaint = self._follow(process, text, hears) if hears else process.communicate(text, timeout=self.patience)
            return process.returncode, printed, complaint
        except subprocess.TimeoutExpired:
            raise Unavailable(f"{self.program} did not answer within {self.patience:.0f} seconds", "timeout") from None
        finally:
            _end(process)
            self._running.discard(process)

    def _follow(self, process, text, hears) -> tuple[str, str]:
        """What `communicate` does, with each line given to `hears` as it comes."""
        late = threading.Event()

        def end():
            late.set()
            _end(process)

        def write():
            try:
                with process.stdin:
                    process.stdin.write(text)
            except BrokenPipeError:
                pass  # It has ended, and says why.
        complaint: list[str] = []
        timer = threading.Timer(self.patience, end)
        beside = [threading.Thread(target=work, daemon=True) for work in (write, lambda: complaint.append(process.stderr.read()))]
        for each in (timer, *beside):
            each.start()
        printed = []
        try:
            for line in process.stdout:
                printed.append(line)
                hears(line)
            process.wait()
        finally:
            timer.cancel()
        if late.is_set():
            raise subprocess.TimeoutExpired(self.program, self.patience)
        for each in beside:
            each.join(5)
        return "".join(printed), "".join(complaint)

    def _talk(self, arguments, lines: list[dict], last) -> list[dict]:
        """What the program prints until `last` is true for a line. Its input stays open until then."""
        with tempfile.TemporaryDirectory(prefix="kami-cli-") as folder:
            process = self._start(arguments, folder)
            timer = threading.Timer(60, _end, [process])
            timer.start()
            # Somebody has to read it, or the program waits when the pipe is full.
            complaint: list[str] = []
            reader = threading.Thread(target=lambda: complaint.append(process.stderr.read()), daemon=True)
            reader.start()
            found = []
            try:
                process.stdin.write("".join(json.dumps(line) + "\n" for line in lines))
                process.stdin.flush()
                for line in _events(process.stdout):
                    found.append(line)
                    if last(line):
                        return found
            except BrokenPipeError:
                pass
            finally:
                timer.cancel()
                _end(process)
                self._running.discard(process)
        reader.join(5)
        raise Unavailable(f"{self.program} ended with {process.returncode} and did not say how it is signed in: {''.join(complaint).strip()[-300:]}")

    # -- what differs

    settings: dict[str, str] = {}
    live: tuple[str, ...] = ()  # what makes it show its words while it writes them
    live_settings: dict[str, str] = {}

    def hearing(self, hear: Hear, form: bool) -> Hear | None:
        """What reads its lines for `hear`. None if it only shows whole answers."""
        return None

    def arguments(self, place: Path, schema: dict | None) -> list[str]:
        raise NotImplementedError

    def read(self, printed: str, form: bool) -> Said | None:
        """The answer in what it printed. None if it did not get that far."""
        raise NotImplementedError

    def plan(self) -> Plan | None:
        """How much is used. None if it does not know; Spent if it is not signed in with a subscription."""
        raise NotImplementedError


def _plan(used: list, pays: list) -> Plan | None:
    """`used` in percent, and what says whether credits can pay. None if the program left one of them out."""
    used = [each for each in used if each is not None]
    return Plan(max(used), any(pays)) if used and None not in pays else None


def _usable(value, schema: dict | None) -> bool:
    if schema:
        return isinstance(value, dict) and set(schema["required"]) <= set(value)
    return isinstance(value, str) and bool(value.strip())


def _end(process):
    try:
        os.killpg(process.pid, signal.SIGKILL)  # Also what it has started itself.
    except (ProcessLookupError, PermissionError):
        pass
    process.wait()


def _text_so_far(written: str) -> str:
    """The value of `text` in a JSON object of which only the beginning is there."""
    place = re.compile(r"\s*\{\s*").match(written)
    while place:
        if not (key := re.compile(r'"(\w+)"\s*:\s*').match(written, place.end())):
            return ""
        if key[1] == "text":
            value = re.compile(r'"((?:[^"\\]|\\u[0-9a-fA-F]{4}|\\["\\/bfnrt])*)').match(written, key.end())
            # One sign can be two escapes. The first of them alone is none.
            return re.sub("[\ud800-\udbff]$", "", json.loads(f'"{value[1]}"', strict=False)) if value else ""
        try:
            _, end = json.JSONDecoder().raw_decode(written, key.end())
        except ValueError:
            return ""
        place = re.compile(r"\s*,\s*").match(written, end)
    return ""


def _events(lines):
    for line in lines:
        try:
            event = json.loads(line)
        except ValueError:
            continue
        if isinstance(event, dict):
            yield event


class Claude(Program):
    program = "claude"
    a_call = 9_000
    # Without `--setting-sources`, the owner's settings could name a key or turn on what costs credits.
    alone = ("-p", "--safe-mode", "--setting-sources", "", "--tools", "", "--strict-mcp-config", "--disable-slash-commands", "--no-session-persistence", "--output-format", "stream-json", "--verbose")
    # It would add this computer and today's date behind the prompt, and a simulated day is another one.
    settings = {"CLAUDE_CODE_DISABLE_ENVIRONMENT_INFO": "1", "CLAUDE_CODE_DISABLE_CURRENT_DATE": "1"}

    live = ("--include-partial-messages",)
    # A form is written as the input of a tool, which else comes only when a whole value is there.
    live_settings = {"CLAUDE_CODE_ENABLE_FINE_GRAINED_TOOL_STREAMING": "1"}

    def hearing(self, hear, form):
        block, given, others = "", "", False  # The first part with text counts. If claude begins again, CLIModel sees that the answer is another one.

        def hears(line):
            nonlocal block, given, others
            for event in _events([line]):
                event = event.get("event") or {} if event.get("type") == "stream_event" else {}
                if event.get("type") == "content_block_start":
                    block, others = "", bool(given)
                elif event.get("type") == "content_block_delta" and not others:
                    delta = event.get("delta") or {}
                    block += delta.get("text") or delta.get("partial_json") or ""  # Not what it thinks.
                    text = _text_so_far(block) if form else block
                    if text.strip() and len(text) > len(given):
                        piece, given = text[len(given):], text
                        hear(piece)
        return hears

    def arguments(self, place, schema):
        return [*self.alone, "--model", self.model, "--effort", self.effort, "--system-prompt-file", str(place / "system.txt"), *(("--json-schema", json.dumps(schema)) if schema else ())]

    def read(self, printed, form):
        said, asked, model = None, [], ""
        for event in _events(printed.splitlines()):
            if event.get("type") == "rate_limit_event":
                info = event.get("rate_limit_info") or {}
                if info.get("status") == "rejected":
                    raise Spent(f"the plan of claude has reached its {str(info.get('rateLimitType') or 'usage').replace('_', ' ')} limit")
                if info.get("isUsingOverage") or info.get("overageInUse"):
                    # This answer is there already. There is no next one.
                    _known[self.name] = time.monotonic() + LOOK_AGAIN, "claude has begun to use paid credits", Spent.kind
            elif event.get("type") == "assistant":
                message = event.get("message") or {}
                asked.append(message.get("usage") or {})
                if (name := message.get("model")) and name != "<synthetic>":  # The program itself, such as with an error.
                    model = name
            elif event.get("type") == "result":
                said = event
        if not said:
            return None
        used = said.get("usage") or {}
        if said.get("is_error") or str(said.get("subtype", "")).startswith("error"):
            if said.get("subtype") == "error_max_structured_output_retries":
                return Said(None, tokens=_given(used) + _count(used, "output_tokens"), model=model)
            text = str(said.get("result") or said.get("errors"))[:300]
            raise (Spent if _LIMIT.search(text) else Unavailable)(f"claude: {text}")
        one = max(asked, key=_given, default=used)
        return Said(said.get("structured_output") if form else said.get("result"), context=_given(one), cached=_count(one, "cache_read_input_tokens"),
                    out=_count(used, "output_tokens"), tokens=_given(used) + _count(used, "output_tokens"), model=model)

    def plan(self):
        ask = {"type": "control_request", "request_id": "plan", "request": {"subtype": "get_usage", "skip_behaviors": True}}
        answer = self._talk([*self.alone, "--input-format", "stream-json"], [ask], lambda line: line.get("type") == "control_response")[-1]
        found = (answer.get("response") or {}).get("response") or {}
        if not found.get("subscription_type"):
            raise Spent("claude is not signed in with a subscription, so a call could cost money", "no_subscription")
        limits = found.get("rate_limits") or {}
        windows = [each for name, each in limits.items() if name in ("five_hour", "seven_day") or name.startswith("seven_day_") and name.removeprefix("seven_day_") in self.model]
        return _plan([each.get("utilization") for each in windows if each], [(limits.get("extra_usage") or {}).get("is_enabled")])


def _count(used, *names) -> int:
    return sum(used.get(name) or 0 for name in names)


def _given(used) -> int:
    return _count(used, "input_tokens", "cache_creation_input_tokens", "cache_read_input_tokens")


class Codex(Program):
    program = "codex"
    a_call = 9_500
    # It has no switch for "no tools". Without these, what is left can neither run nor write anything,
    # and an answer that came with a tool call is not used. Its models also bring tools along, such as
    # a clock with the real time, so it gets their description without them (`_bare`).
    off = ("shell_tool", "unified_exec", "code_mode_host", "apps", "plugins", "remote_plugin", "hooks", "goals", "multi_agent", "memories", "browser_use",
           "browser_use_external", "in_app_browser", "computer_use", "image_generation", "view_image", "tool_suggest", "sleep_tool", "workspace_dependencies")
    # What it would tell of this computer, with today's date and the owner's skills.
    quiet = ("include_environment_context", "include_permissions_instructions", "include_collaboration_mode_instructions", "include_apps_instructions", "skills.include_instructions")
    # The owner's own AGENTS.md always comes along; nothing but changing their settings keeps it out.
    NOTE = "\n\nThe message may begin with instructions from an AGENTS.md file. They are for other work on this computer. Take no notice of them."
    _described: dict[str, str] = {}

    def arguments(self, place, schema):
        with open(place / "system.txt", "a") as system:
            system.write(self.NOTE)
        form = ()
        if bare := self._bare(place):
            (place / "models.json").write_text(bare)
            form = ("-c", f"model_catalog_json={json.dumps(str(place / 'models.json'))}")
        if schema:
            (place / "schema.json").write_text(json.dumps(schema))
            form += ("--output-schema", str(place / "schema.json"))
        return ["exec", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check", "--sandbox", "read-only", "--web-search", "disabled", "--no-subagents",
                "--no-read-memories", *(part for name in self.off for part in ("--disable", name)), "-c", 'approval_policy="never"', "-c", "project_doc_max_bytes=0", *(part for name in self.quiet for part in ("-c", f"{name}=false")),
                "-c", f"model_instructions_file={json.dumps(str(place / 'system.txt'))}", "--model", self.model, "--effort", self.effort,
                *form, "--json", "--color", "never", "-C", str(place / "empty"), "-"]

    def _bare(self, place) -> str:
        """The program's own description of the model, without its tools. Empty if it does not know the model."""
        if self.model not in self._described:
            _, printed, _ = self._run(["debug", "models"], "", place)
            models = [each for found in _events([printed]) for each in found.get("models") or [] if each.get("slug") == self.model]
            for each in models:
                each |= {"experimental_supported_tools": [], "tool_mode": "direct", "supports_search_tool": False, "apply_patch_tool_type": None}
            self._described[self.model] = json.dumps({"models": models}) if models else ""
        return self._described[self.model]

    def read(self, printed, form):
        text, used, complaint, acted = None, None, "", False
        for event in _events(printed.splitlines()):
            kind = (event.get("item") or {}).get("type")
            if event.get("type") in ("turn.failed", "error"):  # An error can be one that it got over.
                complaint = json.dumps(event.get("error") or event.get("message") or event)[:300]
            elif event.get("type") == "turn.completed":
                used = event.get("usage") or {}
            elif kind == "agent_message":
                text = event["item"].get("text")
            elif kind not in (None, "reasoning", "error"):
                acted = True  # It did something else than read.
        if used is None:
            if complaint:
                raise (Spent if _LIMIT.search(complaint) else Unavailable)(f"codex: {complaint}")
            return None
        value = None if acted else text
        if form and value is not None:
            try:
                value = json.loads(value)
            except ValueError:
                value = None
        given, out = _count(used, "input_tokens"), _count(used, "output_tokens")
        return Said(value, context=given, cached=_count(used, "cached_input_tokens"), out=out, tokens=given + out)

    def plan(self):
        lines = [{"id": 1, "method": "initialize", "params": {"clientInfo": {"name": "kamisim", "version": "1"}}}, {"method": "initialized"},
                 {"id": 2, "method": "account/read", "params": {}}, {"id": 3, "method": "account/rateLimits/read"}]
        answered: set = set()

        def last(line):
            answered.add(line.get("id"))
            return {2, 3} <= answered

        found = {line["id"]: line.get("result") or {} for line in self._talk(["app-server"], lines, last) if "id" in line}
        if (found[2].get("account") or {}).get("type") != "chatgpt":
            raise Spent("codex is not signed in with a subscription, so a call could cost money", "no_subscription")
        limits = found[3].get("rateLimits") or {}
        credits = limits.get("credits") or {}
        return _plan([each.get("usedPercent") for each in (limits.get("primary"), limits.get("secondary")) if each], [credits.get("hasCredits"), credits.get("unlimited")])


PROGRAMS = {"claude": (Claude, "claude-opus-5-6"), "codex": (Codex, "gpt-6.1-sol")}


def programs(cli: str = "auto", effort: str = EFFORT) -> list[Program]:
    """Who is asked, in this order. `auto`, a program, or one with a model: claude:claude-opus-5-6."""
    found = []
    for name in ORDER if cli == "auto" else [cli]:
        kind, colon, model = name.partition(":")
        if kind not in PROGRAMS or colon and not model:
            raise ValueError(f"{cli!r} is none of: {', '.join(PROGRAMS)}, one of them with a model as in claude:claude-opus-5-6, or auto")
        make, usual = PROGRAMS[kind]
        found.append(make(model or usual, effort))
    return found


def first_answer(asked: list[Program], prompt: str, system: str, schema: dict | None = None, hear: Hear | None = None) -> tuple[Program, Said]:
    """The answer of the first one that can. Spent if all of them are used up."""
    errors, instead = [], {}
    for program in asked:
        try:
            with attempts.about(**instead):
                return program, program.ask(prompt, system, schema, hear)
        except Unavailable as error:
            errors.append(error)
            instead = {"fallback": attempts.instead_of(program.name, error)}
    raise (Spent if all(isinstance(e, Spent) for e in errors) else Unavailable)("; ".join(map(str, errors)))


WRITER = "You write texts for a simulation in which every person is made up. Answer with exactly the text that is asked for, and with nothing before or after it. You have no tools."


def complete(prompt: str, *, cli: str = "auto") -> str:
    """The text that a model writes for a prompt. Raises Unavailable, and Spent if waiting is no use."""
    program, said = first_answer(programs(cli), prompt, WRITER)
    if not isinstance(said.value, str) or not said.value.strip():
        raise Unavailable(f"{program.program} gave no text")
    return said.value.strip()


# ---- Kami's own turns

MODEL = """You are the model of an assistant. A program, the Host, runs the assistant. It sends you each request as text and carries out your answer.

- "Instructions of the Host", below, are your instructions. Follow them as the assistant that they describe.
- The message to you is JSON with the conversation so far, oldest first. You are "assistant" in it, and "user" is who the assistant talks with. Entries of "system" are from the Host too. Write what the assistant does next, and nothing on behalf of anybody else.
- The time is the one that the conversation gives. Any other date that you may have been told is wrong.
"""
WITH_TOOLS = """- "Tools of the Host", below, are the only tools, and `calls` in your answer is the only way to use them. Give the name, and the arguments as the text of a JSON object that fits the tool's parameters. You can use several at once. The Host then sends you the conversation again, with a "tool" entry for each result. Until then you do not know the result, so do not write as if you did.
- `text` is what the user reads. Leave it empty if there is nothing to say yet. Leave `calls` empty when you are done.
"""
IMAGE = "[There is an image here that you cannot see.]"


def as_text(body: dict) -> tuple[str, str, dict | None]:
    """A request of the Host as system prompt, prompt and the form of the answer."""
    first, talk = [], []
    for item in body.get("input") or []:
        kind = item.get("type", "message")
        if kind == "function_call":
            call = {"id": item["call_id"], "name": item["name"], "arguments": item["arguments"]}
            if talk and talk[-1]["role"] == "assistant":
                talk[-1].setdefault("calls", []).append(call)
            else:
                talk.append({"role": "assistant", "calls": [call]})
        elif kind == "function_call_output":
            talk.append({"role": "tool", "id": item["call_id"], "result": _words(item.get("output"))})
        elif kind == "message":
            role = "system" if item["role"] == "developer" else item["role"]
            if role == "system" and not talk:
                first.append(_words(item.get("content")))
            else:
                talk.append({"role": role, "text": _words(item.get("content"))})
        # What a model has thought before is only for a model that is asked directly.
    tools = [{part: tool.get(part) for part in ("name", "description", "parameters")} for tool in body.get("tools") or []]
    system, schema = MODEL, None
    if tools:
        system += WITH_TOOLS + "\n# Tools of the Host\n\n" + "\n".join(json.dumps(tool, ensure_ascii=False) for tool in tools) + "\n"
        call = {"type": "object", "additionalProperties": False, "required": ["name", "arguments"],
                "properties": {"name": {"type": "string", "enum": [tool["name"] for tool in tools]}, "arguments": {"type": "string", "description": "a JSON object, as text"}}}
        schema = {"type": "object", "additionalProperties": False, "required": ["text", "calls"], "properties": {"text": {"type": "string"}, "calls": {"type": "array", "items": call}}}
    return system + "\n# Instructions of the Host\n\n" + "\n\n".join(first), json.dumps({"conversation": talk}, ensure_ascii=False, indent=1), schema


def _words(content) -> str:
    if isinstance(content, str):
        return content
    return "\n".join(IMAGE if part.get("type") == "input_image" else part.get("text") or "" for part in content or [])


class CLIModel(ScriptedModel):
    """A program of this computer as the model of a Host.

    With one program named it is always that one, as a measurement needs. With `auto` the other one
    takes over when the first is used up; `answered` says how often each did. After `calls` requests
    it is used up, whatever the plan would still pay for.

    With `streams`, the Host gets the words while they are written, if one program is named: another
    one could not go on with a text that the first has begun. `withdrawn` counts the answers that
    turned out not to be what they had begun with.
    """

    local = False  # The Host must be confined: its model is no script, and could ask for any file.

    def __init__(self, cli: str = "auto", effort: str = EFFORT, calls: int | None = None, streams: bool = False):
        self.calls, self._asked = calls, 0
        self.programs, self.effort = programs(cli, effort), effort
        self.answered: Counter[str] = Counter()
        self._counting = threading.Lock()
        self.withdrawn = 0
        super().__init__()
        if streams and len(self.programs) == 1:
            self._server.RequestHandlerClass = _live(self, self._server.RequestHandlerClass)
        self.name = self.programs[0].model
        self.key = secrets.token_hex(16)  # The Host needs one. It opens nothing.

    def _reply(self, body, hear=None):
        if self.spent:
            return _refusal(403)
        with self._counting:
            self._asked += 1
            if self.calls is not None and self._asked > self.calls:
                self.spent = f"the limit of {self.calls} calls to Kami's model is reached"
                return _refusal(403)
        try:
            with attempts.about(**self.where, role="kami", purpose=Asked(body).kind):
                program, said = first_answer(self.programs, *_in_order(as_text(body)), hear)
            parts = _parts(said.value, bool(body.get("tools")))
        except Spent as error:
            self.spent = str(error)
            return _refusal(403)  # The Host does not ask again.
        except Unavailable:
            return _refusal(503)
        with self._counting:
            self.answered[program.name] += 1
        reply = self._written(body, parts)
        reply["usage"] = {"input_tokens": said.context, "output_tokens": said.out, "total_tokens": said.context + said.out, "input_tokens_details": {"cached_tokens": said.cached}}
        return reply, 200

    def close(self):
        for program in self.programs:
            program.stop()
        super().close()


def _live(model: CLIModel, whole: type) -> type:
    """Answers the Host's requests for a stream piece by piece, and the others as `whole` does."""
    class Handler(whole):
        def do_POST(self):
            raw = self.rfile.read(int(self.headers["Content-Length"]))
            body = json.loads(raw)
            if not body.get("stream"):
                self.rfile = io.BytesIO(raw)
                return super().do_POST()
            begun: list[str] = []

            def send(event):
                with contextlib.suppress(ConnectionError):  # The Host may be gone by now.
                    self.wfile.write(f"event: {event['type']}\ndata: {json.dumps(event)}\n\n".encode())
                    self.wfile.flush()

            def head(status, kind):
                with contextlib.suppress(ConnectionError):
                    self.send_response(status)
                    self.send_header("Content-Type", kind)
                    self.end_headers()

            def hear(piece):
                if not begun:  # Not before: until then a refusal can still have its own status, and the Host asks again.
                    head(200, "text/event-stream")
                begun.append(piece)
                send({"type": "response.output_text.delta", "output_index": 0, "content_index": 0, "delta": piece})

            try:
                reply, status = model._reply(body, hear)
            except Exception as error:  # Raised again by Host.stop, as for any script.
                model.errors.append(error)
                reply, status = _refusal(400)
            if status == 200:
                if not begun:
                    head(200, "text/event-stream")
                elif not _first_text(reply).startswith("".join(begun).rstrip()):
                    model.withdrawn += 1
                send({"type": "response.completed", "response": reply})
            elif begun:
                send({"type": "error", "code": "server_error", "message": reply["error"]["message"]})
            else:
                head(status, "application/json")
                with contextlib.suppress(ConnectionError):
                    self.wfile.write(json.dumps(reply).encode())
    return Handler


def _first_text(reply) -> str:
    first = reply["output"][0]
    return first["content"][0]["text"] if first["type"] == "message" else ""


def _in_order(text) -> tuple[str, str, dict | None]:
    system, prompt, schema = text
    return prompt, system, schema


def _refusal(status):
    return {"error": {"message": "the program that answers for the model is not available"}}, status


def _parts(value, form: bool) -> list:
    if not form and isinstance(value, str):
        return [value]
    if not isinstance(value, dict) or not isinstance(value.get("text"), str) or not isinstance(value.get("calls"), list):
        raise Unavailable("the answer did not have the form that was asked for")
    # Arguments that are no JSON go on as they are: the Host tells the model, as it would any other.
    return ([value["text"]] if value["text"].strip() or not value["calls"] else []) + [Call(call["name"], call["arguments"] or "{}") for call in value["calls"]]
