"""Runs a real Kami Host on this computer and drives it from outside.

    with Host.start(at=datetime(2031, 3, 4, 8, tzinfo=UTC)) as host:
        chat = host.new_chat()
        print(host.say(chat, "When is my trip?"))
        host.move(days=1)
        saved = host.copy()              # a second Host, from the same moment

A Host has its own temporary folder and port, so several can run side by side. Its clock
stands still except in `move`. It gets nothing from this computer's Kami, its sign-ins or its
environment; on a Mac the system also refuses it the home folder. It stops when its block
ends, when this program ends, and when this program is killed.

The model is a scripted one unless `model` is a real one: `CLIModel` (cli.py), which is a program
of this computer. Every request that any model gets is in `requests()`.

Three limits are always on, whoever starts the Host and whichever model it has:

- Today's internet knows how the simulated days went on. A Host has no web search and no page
  reader, its model gets no tool that runs at the provider, and on a Mac the system lets it reach
  only the model. `present=True` gives all that back, except with the owner's saved mail (`inbox`,
  see private.py). `conditions()` says what was so, and `sealed` in it that it was so all along.
- Tools read and write only in the workspaces, and there is no shell. A request that holds a key
  or a sign-in is not sent, and ends the run.
- `stop`, which a `with` block does by itself, goes through all that models got (checks.py) and
  raises Spoiled if a limit did not hold. The result of such a run is worthless. If the block
  itself fails, its error stays and a note on it says that the run was spoiled too.

Kami goes on when a turn, a title, a summary, a reminder or its background work fails, so
`run`, `idle`, `say` and `move` raise a HostError 502 for it. Each failure is told once, also
after a halt; background work that has stopped is told until it is turned off and on again. Leaving
the `with` block waits like `idle` and tells what nobody has been told yet.

Kami gives work to agents as always, but one stand-in takes the place of every coding CLI. It
answers as `worker` says, and what it is sent is in `requests(purpose="worker")`.

What a simulated Host cannot do, because it runs without the image: shell commands and
changes to files (both need the Linux container), plugins, and Python packages.
"""

from __future__ import annotations

import atexit
import contextlib
import fcntl
import hashlib
import http.client
import json
import os
import re
import secrets
import shutil
import signal
import sqlite3
import subprocess
import sys
import tempfile
import threading
import time
import urllib.parse
from dataclasses import dataclass, field
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

from . import checks
from .door import Door

REPOSITORY = Path(__file__).resolve().parents[2]
SIM = "/internal/sim/"

# The data folder's path is in journals and prompts. With one length for all of them, a copy
# can get its own path without anything else in a file or a token count changing.
DATA_PATH_LENGTH = 170


class HostError(Exception):
    """The Host refused something, or did not get done with it."""

    def __init__(self, status, answer):
        self.status, self.answer = status, answer
        super().__init__(f"{status}: {answer.get('error', answer) if isinstance(answer, dict) else answer}")


class Unsupported(Exception):
    """This build of the Host has no such route."""


# ---- the model

@dataclass
class Call:
    """A tool call as a scripted answer."""

    name: str
    arguments: dict | str  # A text goes to the Host as it is.


@dataclass(frozen=True)
class Raw:
    """A whole reply of the provider as a scripted answer, such as a refusal or a broken one."""

    body: dict
    status: int = 200


_CONTEXT = ("Current runtime context.", "Time sampled")  # What Kami adds in the owner's role.


@dataclass
class Asked:
    """One request, as the scripted model sees it."""

    body: dict

    @property
    def tools(self) -> list[str]:
        return [t.get("name", "") for t in self.body.get("tools") or []]

    @property
    def kind(self) -> str:
        """title, summary, recall, app, check, compaction, background or chat. The Host's own record knows it better."""
        # Before anything that looks for words: what an app asks about can quote all of them.
        if any(t.startswith("You answer a request that comes from a small app") for t in self._texts("system")):
            return "app"
        # The checker reads whole answers, so it too comes before the words.
        if any(t.startswith("You check an answer that Kami") for t in self._texts("system")):
            return "check"
        text = json.dumps(self.body, ensure_ascii=False)
        if "Create a concise title for an AI coding-assistant session" in text:
            return "title"
        if "Summarize the conversation ABOVE as historical evidence" in text:
            return "summary"
        if any(t.startswith("Choose memory for this message.") for t in self._texts("system")):
            return "recall"
        if not self.body.get("stream"):
            return "compaction"
        return "background" if "background_progress" in self.tools else "chat"

    @property
    def said(self) -> str:
        """What the owner wrote last."""
        texts = [t for t in self._texts("user") if not t.startswith(_CONTEXT)]
        return texts[-1] if texts else ""

    @property
    def results(self) -> list[str]:
        """What tools have returned since the last answer in words."""
        found = []
        for item in reversed(self.body.get("input") or []):
            if item.get("type") == "function_call_output":
                output = item.get("output")
                found.append(output if isinstance(output, str) else json.dumps(output, ensure_ascii=False))
            elif item.get("role") == "assistant" or (item.get("role") == "user" and not self._is_context(item)):
                break
        return found[::-1]

    @staticmethod
    def _is_context(item) -> bool:
        content = item.get("content")
        return all((p.get("text") or "").startswith(_CONTEXT) for p in ([{"text": content}] if isinstance(content, str) else content or []))

    def _texts(self, role):
        for item in self.body.get("input") or []:
            if item.get("role") != role:
                continue
            content = item.get("content")
            for part in [{"text": content}] if isinstance(content, str) else content or []:
                if part.get("text"):
                    yield part["text"]


def plain_answer(asked: Asked):
    """The same request always gets the same answer."""
    if asked.kind == "app":  # Words would be no answer: an app gets the arguments of its form.
        form, = asked.body["tools"]
        return Call(form["name"], _filled(form["parameters"]))
    return {
        "title": "A short title",
        "summary": "The owner and Kami talked.",
        "recall": '{"notes": [], "dates": []}',
        "compaction": "Earlier, the owner and Kami talked.",
        "background": "Nothing to do.",
        "check": "ok",
    }.get(asked.kind) or f"You wrote: {asked.said}"


def _filled(schema: dict):
    """The plainest value that fits an ordinary form. A script answers a stricter one itself."""
    if "enum" in schema:
        return schema["enum"][0]
    if schema.get("type") == "object":
        return {name: _filled(schema["properties"][name]) for name in schema.get("required", ())}
    return {"array": [], "integer": 0, "number": 0, "boolean": False, "null": None}.get(schema.get("type"), "text")


class ScriptedModel:
    """A model whose answers come from `answer`: a text, a Call, a list of both, or Raw.

    It speaks the Responses protocol over HTTP, so the Host treats it like any other.
    """

    name = "scripted"
    protocol = "responses"
    key = "scripted"
    local = True
    spent = ""  # Why it can give no more answers for now. Only a real one can be used up; see cli.py.

    def __init__(self, answer=plain_answer):
        self.answer = answer
        self.errors: list[BaseException] = []
        self.where: dict = {}  # What a real model writes down with each call: the file, run, case and turn. See attempts.py.
        model = self

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self):
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                try:
                    reply, status = model._reply(body)
                except Exception as error:  # Raised again by Host.stop: a test must see it.
                    model.errors.append(error)
                    self.send_error(400, "the script failed")
                    return
                stream = body.get("stream") and status == 200
                if stream:
                    done = json.dumps({"type": "response.completed", "response": reply})
                    raw = f"event: response.completed\ndata: {done}\n\n".encode()
                else:
                    raw = json.dumps(reply).encode()
                with contextlib.suppress(ConnectionError):  # The Host may be gone by now.
                    self.send_response(status)
                    self.send_header("Content-Type", "text/event-stream" if stream else "application/json")
                    self.send_header("Content-Length", str(len(raw)))
                    self.end_headers()
                    self.wfile.write(raw)

            def log_message(self, *_):
                pass

        self._server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self._server.daemon_threads = True
        self.port = self._server.server_port
        self.url = f"http://127.0.0.1:{self.port}/v1"
        threading.Thread(target=self._server.serve_forever, kwargs={"poll_interval": 0.05}, daemon=True).start()

    def _reply(self, body):
        answer = self.answer(Asked(body))
        if isinstance(answer, Raw):
            return answer.body, answer.status
        return self._written(body, answer if isinstance(answer, list) else [answer]), 200

    @staticmethod
    def _written(body, parts) -> dict:
        """Texts and calls as a reply of the protocol."""
        output = []
        for i, part in enumerate(parts):
            # Unique in a chat, and the same in every copy of it.
            id = hashlib.sha256(f"{len(body.get('input') or [])}/{i}/{part}".encode()).hexdigest()[:16]
            if isinstance(part, Call):
                output.append({"type": "function_call", "id": f"fc_{id}", "call_id": f"call_{id}",
                               "name": part.name, "arguments": part.arguments if isinstance(part.arguments, str) else json.dumps(part.arguments, ensure_ascii=False)})
            else:
                output.append({"type": "message", "id": f"msg_{id}", "role": "assistant",
                               "content": [{"type": "output_text", "text": part}]})
        return {"id": "resp", "status": "completed", "output": output}

    def close(self):
        self._server.shutdown()
        self._server.server_close()


# ---- the program

CACHE = REPOSITORY / "sim" / ".cache"
_built: dict[Path, tuple[Path, int]] = {}  # with the lock that keeps the file
_building = threading.Lock()


def build(source: Path = REPOSITORY) -> Path:
    """The simulated Host of a checkout, such as this one or an earlier commit elsewhere.

    This program keeps the binary of its first call: another one that builds changed code
    meanwhile gets a file of its own, because the content is in the name.
    """
    source = Path(source).resolve()
    with _building:
        if source not in _built:
            CACHE.mkdir(parents=True, exist_ok=True)
            with open(CACHE / "lock", "w") as turn:  # One program at a time builds and tidies up.
                fcntl.flock(turn, fcntl.LOCK_EX)
                fresh = CACHE / "building"
                environment = {"GOTOOLCHAIN": "go1.26.12", "GOFLAGS": "-p=4", **os.environ}
                # Without the commit in it, the same code is the same file.
                subprocess.run(["go", "build", "-buildvcs=false", "-tags", "sim", "-o", fresh, "./cmd/host"], cwd=source, env=environment, check=True)
                with open(fresh, "rb") as file:
                    binary = CACHE / f"host-{hashlib.file_digest(file, 'sha256').hexdigest()[:16]}"
                if binary.exists():
                    fresh.unlink()
                else:
                    fresh.rename(binary)
                used = os.open(binary, os.O_RDONLY)
                fcntl.flock(used, fcntl.LOCK_SH)  # Until this program ends, however it does.
                _built[source] = binary, used
                for old in CACHE.glob("host-*"):
                    _delete_unused(old)
        return _built[source][0]


def _delete_unused(binary: Path):
    file = os.open(binary, os.O_RDONLY)
    try:
        fcntl.flock(file, fcntl.LOCK_EX | fcntl.LOCK_NB)
        binary.unlink()
    except BlockingIOError:
        pass  # A program runs Hosts of it.
    finally:
        os.close(file)


GOOGLE = ("gmail.googleapis.com", "www.googleapis.com", "oauth2.googleapis.com")


@dataclass(frozen=True)
class Inbox:
    """The owner's saved mail and calendar, which a Host sees as they were at its time.

    private.py makes one from what save_google.py has saved. The files are shared by all Hosts:
    `archive` is only read, and `stored` is a folder that keeps what Google has answered.
    """

    archive: Path
    stored: Path
    sign_in: dict | None = field(default=None, repr=False)  # clientId, clientSecret and refresh
    google: str = ""  # A made-up Google on this computer, for tests.

    @property
    def runs(self) -> Path:
        """Where all runs with this mail stay, because they hold much of it."""
        return Path(self.stored).resolve().parent / "runs"


def _way_out(model, inbox) -> tuple[list[int], list[str]]:
    """What a Host without the present may still reach: ports here, and hosts elsewhere."""
    ports, hosts = [model.port], []  # Every model is reached on this computer: scripts, and programs.
    if inbox and inbox.google:
        ports.append(urllib.parse.urlsplit(inbox.google).port)
    elif inbox:
        hosts += GOOGLE
    return ports, hosts


def _confined(binary: Path, folder: Path, model, inbox=None, ports=None) -> list[str]:
    """The command, with the system's refusal to touch anything that is the owner's.

    `ports` are the only ones on this computer that it may reach, and nothing elsewhere.
    """
    if sys.platform != "darwin":
        if not model.local or inbox:
            raise RuntimeError("a real model could read this computer's files, and saved mail could leave it; use a Mac, where the Host is confined")
        return [str(binary)]
    quoted = {"home": Path.home().resolve(), "folder": folder, "binary": binary}
    home, own, program = (json.dumps(str(p)) for p in quoted.values())
    if ports is None and not model.local:
        outside = "(allow network-outbound)"
    else:
        outside = "\n".join(f'(allow network-outbound (remote ip "localhost:{port}"))' for port in ports or [model.port])
    saved = ""
    if inbox:
        saved = f"(allow file-read-data (literal {json.dumps(str(inbox.archive))}))\n(allow file-read-data file-read* file-write* (subpath {json.dumps(str(inbox.stored))}))"
    profile = f"""(version 1)
(allow default)
(deny file-read-data file-write* (subpath {home}))
(deny file-write*)
(allow file-read-data (literal {program}))
(allow file-read-data file-read* file-write* (subpath {own}))
{saved}
(allow file-write* (subpath "/dev"))
(deny network-outbound)
{outside}
"""
    return ["/usr/bin/sandbox-exec", "-p", profile, str(binary)]


# ---- a running Host

@dataclass(frozen=True)
class State:
    """What an idle Host is like. Questions wait for the owner; `Host.answer` answers one."""

    now: datetime
    questions: tuple[dict, ...]


@dataclass(frozen=True)
class Custom:
    """The owner's own words, as an answer to a part of a question."""

    text: str


_open: set[Host] = set()  # Made, and not stopped yet. A halted one still has its folder.


@atexit.register
def stop_all():
    """Stops every Host. An error with one does not keep the others."""
    _all(host.stop for host in list(_open))


def _all(steps):
    errors = []
    for step in steps:
        try:
            step()
        except Exception as error:
            errors.append(error)
    if len(errors) == 1:
        raise errors[0]
    if errors:
        raise ExceptionGroup("several things went wrong", errors)


def _despite(error, step):
    """Does what an error makes necessary, without losing the error."""
    try:
        step()
    except Exception as another:
        for each in another.exceptions if isinstance(another, ExceptionGroup) else [another]:
            error.add_note(f"The run was spoiled too: {each}" if isinstance(each, checks.Spoiled) else f"Stopping the Host failed too: {each}")


class Host:
    """One Host with its folder. Make it with `start`, `open` or `copy`."""

    def __init__(self, folder: Path, binary: Path, model=None, *, zone="UTC", keep=False, inbox: Inbox | None = None, present=False, checker=False):
        self.folder = Path(folder).resolve()
        if inbox and not (self.folder.is_relative_to(inbox.runs) and self.folder != inbox.runs):
            raise ValueError(f"a run on the owner's mail must stay in {inbox.runs}")
        room = DATA_PATH_LENGTH - len(str(self.folder)) - 1
        if room < len("data"):
            raise ValueError(f"{self.folder} is too long for the folder of a Host")
        self.data = self.folder / "data".ljust(room, "-")
        self.state = self.folder / "state"
        self.binary, self.zone, self.keep = binary, zone, keep
        self.inbox, self.present = inbox, present and not inbox
        self.checker = checker  # Its answers are looked at again, which takes more calls to the model.
        self.door: Door | None = None
        self._own_model = model is None
        self.model = model or ScriptedModel()
        self.token = secrets.token_hex(16)
        self.process: subprocess.Popen | None = None
        self.port = 0
        self._checked = 0  # how much of the records
        self._told = False  # that the run is spoiled
        self._not_copied = ""  # Why a copy would lack something of this Host.
        _open.add(self)

    # -- starting and stopping

    @classmethod
    def start(cls, at: datetime, model=None, *, main=(), zone="UTC", binary: Path | None = None, folder: Path | None = None, present=False, checker=False) -> Host:
        """A new account at the time `at`. A folder of your own is kept; a temporary one is deleted.

        `main` are the messages of the main chat so far, as for `write_chat`. Without them it starts
        with Kami's welcome. `present=True` lets it use today's internet.
        `checker=True` lets Kami check its answers while `background` is on.
        """
        host = cls(folder or tempfile.mkdtemp(prefix="kami-sim-"), binary or build(), model, zone=zone, keep=folder is not None, present=present, checker=checker)
        return host._started(at, main)

    @classmethod
    def open(cls, folder: Path, model=None, *, zone: str | None = None, binary: Path | None = None) -> Host:
        """Continues a stopped Host in its folder, at the time it had reached and in its time zone.

        What it could not reach stays out of its reach, and saved mail stays connected.
        """
        state = Path(folder) / "state"
        zone = zone or (state / "zone").read_text()
        inbox = None
        if (state / "inbox.json").exists():
            saved = json.loads((state / "inbox.json").read_text())
            inbox = Inbox(Path(saved["archive"]), Path(saved["stored"]), None, saved["google"])
        present = json.loads((state / "conditions.json").read_text())["present"] == "on"
        return cls(folder, binary or build(), model, zone=zone, keep=True, inbox=inbox, present=present)._started()

    def _started(self, *arguments) -> Host:
        """Nobody else has this Host yet, so nobody else could stop it."""
        try:
            self.run(*arguments)
        except BaseException as error:
            _despite(error, self._stop_after_failure)
            raise
        return self

    def run(self, at: datetime | None = None, main=()):
        """Starts a new Host, a copy or a halted one.

        A failure of the last run that nobody was told about is raised here. Like any other
        error it leaves the Host halted, so it can `run` again.
        """
        if self.process:
            raise RuntimeError("this Host runs already")
        lock = self._lock()  # Before anything is written.
        try:
            self._launch(at, lock)
        finally:
            os.close(lock)  # The Host has its own.
        try:
            self.port = self._ready()
            if (self.state / "model.json").exists():
                raise RuntimeError("this Host did not take its model")
            if main:
                self.write_chat(main, main=True)
            self.main = self.call("POST", "/internal/host/sessions/main", {"locale": "en"})["mainSessionId"]
            self.idle(600 if self.inbox else 60)  # The first sync reads thousands of messages.
        except BaseException as error:
            _despite(error, self.halt)
            raise

    def _lock(self) -> int:
        """Reserves the folder. A Host keeps the lock until its process ends, however it does."""
        self.folder.mkdir(mode=0o700, parents=True, exist_ok=True)
        self.folder.chmod(0o700)  # It holds keys, and may hold the owner's mail.
        self.state.mkdir(exist_ok=True)
        lock = os.open(self.state / "lock", os.O_CREAT | os.O_RDWR, 0o600)
        limit = time.monotonic() + 1  # A process that was just killed may take a moment.
        while True:
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                return lock
            except BlockingIOError:
                if time.monotonic() > limit:
                    os.close(lock)
                    raise RuntimeError(f"a Host runs already in {self.folder}") from None
                time.sleep(0.01)

    def _launch(self, at, lock):
        temporary = self.folder / "tmp"
        for each in (self.data, temporary):
            each.mkdir(parents=True, exist_ok=True)
        (self.state / "zone").write_text(self.zone)
        self._give_model()
        self._give_inbox()
        search = shutil.which("rg")
        tools = [str(Path(search).parent)] if search else []
        # Nothing of this program's own environment: it may hold keys, proxies and folders.
        environment = {
            "PATH": os.pathsep.join(tools + ["/usr/bin", "/bin"]), "HOME": str(self.data), "TMPDIR": str(temporary),
            "LANG": "en_US.UTF-8", "TZ": self.zone, "GIN_MODE": "release",
            "HOST_ACCOUNT_ID": "owner", "HOST_ID": "simulated", "HOST_API_TOKEN": self.token,
            "KAMI_SIM_DATA": str(self.data), "KAMI_SIM_STATE": str(self.state),
            # Nobody answers there. The catalogues would differ from day to day.
            "KAMI_PLUGIN_CATALOG_URL": "http://127.0.0.1:9/", "KAMI_APP_CATALOG_URL": "http://127.0.0.1:9/",
        }
        if self.checker:
            environment["KAMI_SIM_CHECKER"] = "on"
        if at:
            environment["KAMI_SIM_TIME"] = _stamp(at)
        ports = None
        before = self.state / "conditions.json"
        if before.exists() and self.conditions()["present"] == "off":
            self.present = False  # What was said or done here came from a time without it.
        if not self.present:
            ports, hosts = _way_out(self.model, self.inbox)
            if hosts:
                self.door = Door(hosts)
                ports.append(self.door.port)
                environment["HTTPS_PROXY"] = f"http://127.0.0.1:{self.door.port}"
            # Elsewhere nothing confines the Host, and a result must not claim it.
            reachable = [f"127.0.0.1:{port}" for port in ports] + hosts if sys.platform == "darwin" else ["everything"]
            environment |= {"KAMI_SIM_PRESENT": "off", "KAMI_SIM_REACHABLE": json.dumps(reachable)}
        with open(self.folder / "log", "ab") as log:
            self._begin = log.tell()
            self.process = subprocess.Popen(_confined(self.binary, self.folder, self.model, self.inbox, ports), stdin=subprocess.PIPE, stdout=log, stderr=log,
                                            cwd=self.data, env=environment, start_new_session=True, pass_fds=(lock,))
        self._not_copied = ""

    def _ready(self) -> int:
        limit = time.monotonic() + 60
        while time.monotonic() < limit:
            ended = self.process.poll() is not None
            log = self.log()[self._begin:]
            if found := re.search(r"^Host ready: 127\.0\.0\.1:(\d+) ", log, re.M):
                return int(found[1])
            if ended:
                raise RuntimeError(f"the Host did not start:\n{self._hidden(log[-3000:])}")
            time.sleep(0.01)
        raise TimeoutError(f"the Host did not get ready:\n{self._hidden(log[-3000:])}")

    def _give_model(self):
        """The Host reads this before anything in it can act, and deletes it."""
        model = self.model
        path = self.state / "model.json"
        path.touch(0o600)
        path.write_text(json.dumps({"url": model.url, "key": model.key, "name": model.name, "protocol": model.protocol,
                                    "effort": getattr(model, "effort", "")}))

    def _give_inbox(self):
        if not self.inbox:
            return
        inbox = self.inbox
        (self.state / "inbox.json").write_text(json.dumps({"archive": str(inbox.archive), "stored": str(inbox.stored), "google": inbox.google}))
        if inbox.sign_in:  # Taken away by the Host, like the model.
            path = self.state / "sign-in.json"
            path.touch(0o600)
            path.write_text(json.dumps(inbox.sign_in))

    def stop(self):
        """Stops the Host, checks the run and deletes a temporary folder. Stopping twice is fine.

        Raises Spoiled if the model got something that it could not have had.
        """
        _all([self.halt, self._close_model, self._check_run, self._delete, self._check_script])

    def _stop_after_failure(self):
        """The same without the script's error, because the reader has a better one."""
        _all([self.halt, self._close_model, self._check_run, self._delete])

    def _close_model(self):
        if self._own_model:
            self._own_model = False
            self.model.close()

    def _delete(self):
        if not self.keep:
            shutil.rmtree(self.folder, ignore_errors=True)
            if self.folder.exists():  # Something wrote until now, or it cannot be deleted.
                shutil.rmtree(self.folder)
        _open.discard(self)

    def _check_run(self):
        self._look()
        if not self._told and (details := checks.earlier(self)):
            self._told = True
            raise checks.Spoiled(details)

    def _look(self):
        """Checks what is new, and leaves what it finds in the folder, for copies and `open`."""
        records = [path for name in ("requests.jsonl", "files.jsonl") if (path := self.state / name).exists()]
        size = sum(path.stat().st_size for path in records)
        if records and size != self._checked:
            try:
                checks.check(self)
            except checks.Spoiled as spoiled:
                path = self.state / checks.SPOILED
                path.touch(0o600)
                path.write_text(json.dumps(spoiled.found))
            self._checked, self._told = size, False

    def _hidden(self, text: str) -> str:
        """A text for an error, without the keys of this run."""
        for secret in checks.secrets(self):
            text = text.replace(secret, "[key]")
        return text

    def _check_script(self):
        if self.model.errors:
            raise RuntimeError("the scripted model failed") from self.model.errors[0]

    def halt(self):
        """Stops the Host and leaves its folder, for `copy` or another `run`.

        A turn that is under way ends like in a crash, also one that waits for the owner's answer.
        """
        if self.process is None:
            return
        self._not_copied = self._lost_by_halting()
        process, self.process = self.process, None
        try:
            if process.poll() is None:
                process.send_signal(signal.SIGTERM)
            process.wait(20)
        finally:
            try:
                os.killpg(process.pid, signal.SIGKILL)  # The Host if it hangs, and whatever it started.
            except (ProcessLookupError, PermissionError):
                pass
            process.wait()
            process.stdin.close()
            if self.door:
                self.door.close()

    def _lost_by_halting(self) -> str:
        try:
            questions = self.call("GET", SIM + "clock", within=5)["questions"]
        except Exception as error:
            return f"whether a question was open in this Host is unknown, because it did not answer before it was halted: {error}"
        return "; ".join(f"the question {' / '.join(part['question'] for part in q['questions'])!r} was open in chat {q['chat']}" for q in questions)

    def __enter__(self):
        return self

    def __exit__(self, _, error, __):
        try:
            untold = self._untold(wait=error is None)
        except Exception as problem:  # Such as a Host that has ended by itself.
            untold = [f"whether something failed at the end is unknown: {problem}"]
        if error is None:
            if not untold:
                self.stop()
                return
            error = HostError(502, {"error": "; ".join(untold)})
            error.__cause__ = next(iter(self.model.errors), None)
            _despite(error, self._stop_after_failure)
            raise error
        for each in untold:
            error.add_note(f"The Host had failed before: {each}")
        _despite(error, self._stop_after_failure)

    def _untold(self, wait: bool) -> list[str]:
        """The failures that nobody has been told yet. A turn that still runs is one at the end."""
        if self.process:
            failures = self._sim("GET", "failures", query=f"?within={120 if wait else 0}s", within=130 if wait else 5)["failures"]
        else:
            path = self.state / "failures.json"
            failures = (json.loads(path.read_text()) or []) if path.exists() else []
        return [self._hidden(each) for each in failures]

    def copy(self, folder: Path | None = None, model=None) -> Host:
        """A stopped Host of the same account at the same moment. `run` starts it.

        This Host must be stopped too (`halt`), and no question may have been open in it then: a
        stopped Host has no open questions, so the copy could not have it either. The copy starts
        with an empty record of requests. A copy of a spoiled run is spoiled too.
        """
        if self.process:
            raise RuntimeError("halt the Host first; a running one changes its files")
        if self._not_copied:
            raise RuntimeError(f"a copy would not be like this Host: {self._not_copied}")
        lock = self._lock()  # Another program may run a Host in this folder.
        try:
            self._look()
            return self._copy(folder, model)
        finally:
            os.close(lock)

    def _copy(self, folder, model) -> Host:
        folder_or_temporary = folder or tempfile.mkdtemp(prefix="kami-sim-", dir=self.inbox.runs if self.inbox else None)
        new = Host(folder_or_temporary, self.binary, model, zone=self.zone, keep=folder is not None, inbox=self.inbox, present=self.present, checker=self.checker)
        try:
            new.folder.mkdir(mode=0o700, parents=True, exist_ok=True)
            new.folder.chmod(0o700)
            _clone(self.data, new.data)
            new.state.mkdir()
            for name in ("clock", "zone", "conditions.json", "failures.json", "handed.json", "inbox.json", "worker.json", checks.SPOILED):
                if name in ("clock", "zone") or (self.state / name).exists():
                    shutil.copy2(self.state / name, new.state / name)
            _move(new.data, str(self.data), str(new.data))
        except BaseException as error:
            _despite(error, new._stop_after_failure)
            raise
        return new

    # -- talking

    def call(self, method, path, body=None, within=60.0, **headers):
        """One request to the Host. Refusals are a HostError."""
        connection = http.client.HTTPConnection("127.0.0.1", self.port, timeout=within)
        try:
            connection.request(method, path, None if body is None else json.dumps(body, ensure_ascii=False).encode(),
                               {"Authorization": f"Bearer {self.token}", "Content-Type": "application/json", **headers})
            response = connection.getresponse()
            raw = response.read()
        finally:
            connection.close()
        if response.status >= 300:
            raw = self._hidden(raw.decode(errors="replace")).encode()
        try:
            answer = json.loads(raw) if raw else {}
        except ValueError:
            answer = {"error": raw.decode(errors="replace")[:500]}
        if response.status >= 300:
            raise HostError(response.status, answer)
        return answer

    def info(self) -> dict:
        """The routes and formats of this build. An early one may lack some."""
        return self.call("GET", SIM)

    def can(self, *routes) -> bool:
        """Whether this build has all of these routes, such as "context"."""
        return set(routes) <= set(self.info()["routes"])

    def _sim(self, method, route, body=None, query="", within=60.0):
        try:
            return self.call(method, f"{SIM}{route}{query}", body, within)
        except HostError as error:
            if error.status == 404 and not self.can(route):
                raise Unsupported(f"this Host has no route {route}") from None
            if self.model.errors:  # The Host knows only that the model gave no answer.
                raise error from self.model.errors[0]
            raise

    def new_chat(self) -> str:
        return self.call("POST", "/v1/sessions", {})["sessionId"]

    def send(self, chat: str, text: str):
        """Sends a message as the owner and does not wait."""
        # The apps name their time zone with every message.
        self.call("POST", f"/v1/sessions/{chat}/messages", {"content": text}, **{"X-Client-Time-Zone": self.zone})

    def say(self, chat: str, text: str, within=120.0) -> str:
        """Sends a message, waits until nothing happens any more, and returns what Kami wrote in the chat."""
        before = len(self.journal(chat))
        self.send(chat, text)
        self.idle(within)
        return "\n\n".join(written(self.journal(chat)[before:]))

    def answer(self, question: dict, answer):
        """Answers a question from `State.questions`: with an option, a list of options, or Custom.

        A question with several parts needs a dict with such an answer for the id of each.
        """
        ids = [part["id"] for part in question["questions"]]
        answers = answer if isinstance(answer, dict) else dict.fromkeys(ids[:1], answer)
        if set(answers) != set(ids):
            raise ValueError(f"this question needs an answer for each of its parts: {', '.join(ids)}")
        parts = []
        for id in ids:
            given = answers[id]
            if isinstance(given, Custom):
                parts.append({"id": id, "selected": [], "custom": given.text})
            else:
                parts.append({"id": id, "selected": [given] if isinstance(given, str) else list(given)})
        self.call("POST", f"/v1/sessions/{question['chat']}/questions/{question['callId']}/answer", {"answers": parts})

    def approvals(self) -> list[dict]:
        """What waits for the owner's button, with the text of each card. An early build has no buttons."""
        try:
            return self.call("GET", "/v1/waiting")["approvals"]
        except HostError as error:
            if error.status == 404:
                return []
            raise

    def decide(self, request: dict, allow=True, within=60.0) -> State:
        """Presses the button on a card from `approvals`, and waits until its chat was told what came of it.

        It is the route of the owner's own client; no tool of the model leads there.
        """
        self.call("POST", f"/v1/approvals/{request['id']}", {"allow": allow, "hash": request["hash"]})
        limit = time.monotonic() + within
        # The Host carries it out on its own, and nothing that `idle` looks at is busy meanwhile.
        while request["id"] not in self._journal_file(request["chat"]).read_text():
            if time.monotonic() > limit:
                raise TimeoutError(f"chat {request['chat']} was not told what came of the request")
            time.sleep(0.01)
        return self.idle(within)

    def compact(self, chat: str) -> bool:
        return self.call("POST", f"/v1/sessions/{chat}/commands/compact", {})["compacted"]

    def background(self, on: bool):
        """Kami's own work between the owner's messages."""
        self.call("PUT", "/v1/settings/proactive", {"enabled": on})

    def policy(self, name: str = "", oracle: dict[str, list[str]] | None = None) -> str:
        """How memory is chosen from now on, or without a name how it is. `oracle` has the right notes by chat."""
        if name:
            self._sim("POST", "policy", {"policy": name, "oracle": oracle or {}})
        return self._sim("GET", "policy")["policy"]

    # -- time

    @property
    def now(self) -> datetime:
        return _time(self._sim("GET", "clock")["now"])

    def idle(self, within=60.0) -> State:
        """Waits up to `within` real seconds until nothing runs that time would have to wait for."""
        return self._state(self._sim("GET", "idle", query=f"?within={within}s", within=within + 10))

    def move(self, to: datetime | None = None, within=120.0, **by) -> State:
        """Moves the clock to a time, or by `days`, `hours`…, and lets everything happen that is due."""
        to = to or self.now + timedelta(**by)
        return self._state(self._sim("POST", "clock", {"to": _stamp(to), "within": f"{within}s"}, within=within + 10))

    @staticmethod
    def _state(answer) -> State:
        return State(_time(answer["now"]), tuple(answer["questions"]))

    # -- filling

    def write_chat(self, messages, *, title="", main=False, id="") -> str:
        """Writes a chat of the past: (who, time, text) with who = owner or kami. Returns its id."""
        lines = [{"from": who, "at": _stamp(at), "text": text} for who, at, text in messages]
        return self._sim("POST", "chats", {"id": id, "main": main, "title": title, "messages": lines})["chat"]

    def add_items(self, account: str, *, mail=(), calendar=()):
        """Adds mail (id, at, from, to, subject, text) and calendar entries (id, title, starts, ends,
        location, with, text) to the owner's account."""
        mail = [{**m, "at": _stamp(m["at"])} for m in mail]
        self._sim("POST", "items", {"account": account, "mail": mail, "calendar": list(calendar)})

    def hand(self, chat: str, text: str, name="facts"):
        """Shows the model a text in the next turn of a chat, and only there. A restart keeps it."""
        self._sim("POST", "context", {"chat": chat, "name": name, "text": text})

    def worker(self, *lines: dict):
        """How agents answer from now on: `{"when": …, "answer": …}`, or `failure` for a task that fails.

        The first line whose `when` is in the message counts. An agent repeats what no line is for.
        """
        self._sim("POST", "worker", {"lines": list(lines)})

    # -- reading

    def journal(self, chat: str) -> list[dict]:
        """The chat's journal: its header and then every event."""
        return [json.loads(line) for line in self._journal_file(chat).read_text().splitlines()]

    def _journal_file(self, chat: str) -> Path:
        paths = list((self.data / ".dsh" / "sessions").glob(f"*/{chat}/session.v4.jsonl"))
        if len(paths) != 1:
            raise FileNotFoundError(f"chat {chat} has {len(paths)} journals")
        return paths[0]

    def requests(self, **wanted) -> list[dict]:
        """What models and agents got, in order. `requests(purpose="title")` filters by any field."""
        path = self.state / "requests.jsonl"
        lines = [json.loads(line) for line in path.read_text().splitlines()]
        return [r for r in lines if all(r.get(k) == v for k, v in wanted.items())]

    def conditions(self) -> dict:
        """What this run could reach of today: `present` is on or off now, and `sealed` is true if
        it was off from the start and the system enforced it."""
        return json.loads((self.state / "conditions.json").read_text())

    def inbox_now(self) -> dict:
        """What can be seen of the saved account at this moment, and what is not known about it."""
        return self._sim("GET", "inbox")

    def notes(self, kind: str) -> list[dict]:
        """`wanted`: changes that Kami tried to make; `unavailable`: questions that the saved
        account could not answer as the real one would have; `asked`: requests to Google itself."""
        path = self.state / "inbox.jsonl"
        lines = [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []
        return [line for line in lines if line["kind"] == kind]

    def log(self) -> str:
        return (self.folder / "log").read_text(errors="replace")


# ---- journals

def written(events) -> list[str]:
    """What Kami wrote in these events, without its tool calls."""
    texts = []
    for event in events:
        if event.get("type") == "assistant/message":
            text = "".join(p["text"] for p in event["data"]["message"]["content"] if p["type"] == "text")
            if text.strip():
                texts.append(text)
    return texts


_ID = re.compile(r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}")


def comparable(host: Host, value):
    """A journal or list of requests without what differs between two Hosts by design: their
    folders, and ids, which are partly random and become numbers in the order they appear."""
    numbers: dict[str, str] = {}
    text = json.dumps(value, ensure_ascii=False, sort_keys=True).replace(str(host.data), "<data>")
    return json.loads(_ID.sub(lambda m: numbers.setdefault(m[0], f"id-{len(numbers) + 1}"), text))


# ---- helpers

def _stamp(at: datetime) -> str:
    if at.tzinfo is None:
        raise ValueError(f"{at} needs a time zone")
    return at.astimezone(timezone.utc).isoformat()


def _time(text: str) -> datetime:
    # The Host gives nanoseconds, which Python does not keep.
    return datetime.fromisoformat(re.sub(r"(\.\d{6})\d+", r"\1", text))


def _clone(source: Path, target: Path):
    """Copies a folder. On a Mac both share their space on the disk until one of them changes."""
    target.parent.mkdir(parents=True, exist_ok=True)
    if sys.platform == "darwin":
        subprocess.run(["/bin/cp", "-Rpc", source, target], check=True)
    else:
        shutil.copytree(source, target, symlinks=True)


def _move(data: Path, old: str, new: str):
    """Gives copied data its new path wherever the old one is written."""
    assert len(old) == len(new)
    names = {_folder_name(old): _folder_name(new)}
    for path in sorted(data.rglob("*"), key=lambda p: len(p.parts), reverse=True):
        if path.is_symlink():
            target = os.readlink(path)
            if old in target:
                path.unlink()
                path.symlink_to(target.replace(old, new))
        elif path.is_file():
            if path.suffix in (".sqlite", ".sqlite-wal", ".sqlite-shm"):
                if path.suffix == ".sqlite":
                    _move_database(path, old, new)
            elif old.encode() in (raw := path.read_bytes()):
                path.write_bytes(raw.replace(old.encode(), new.encode()))
        for before, after in names.items():
            if before in path.name:
                path.rename(path.with_name(path.name.replace(before, after)))


def _folder_name(path: str) -> str:
    """How journals name the folder of a working directory: harness/session/host_path.go."""
    return re.sub(r"/+", "-", path).lstrip("-")


def _move_database(path: Path, old: str, new: str):
    with sqlite3.connect(path) as database:
        virtual = [name for name, in database.execute("SELECT name FROM sqlite_master WHERE type='table' AND sql LIKE 'CREATE VIRTUAL%'")]
        for name, in database.execute("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'").fetchall():
            if any(name == v or name.startswith(v + "_") for v in virtual):
                continue  # Triggers keep a search index in step with its table.
            for column in [row[1] for row in database.execute(f'PRAGMA table_info("{name}")')]:
                database.execute(f'UPDATE "{name}" SET "{column}"=replace("{column}",?,?) WHERE instr("{column}",?)', (old, new, old))
    database.close()
