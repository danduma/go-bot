"""Looks through a finished run for what would make its result worthless.

A Host calls `check` when it stops, so nobody has to remember it. Nothing here trusts the Host:
it reads what models got, which is in requests.jsonl, and compares it with the limits of the run:

- no tool may have reached a file outside the workspace, or run a command;
- no request may hold the run's own keys or sign-in;
- with the owner's saved mail, no request may hold anything from later than itself.
"""

from __future__ import annotations

import base64
import html
import json
import os
import re
import sqlite3
import urllib.parse
import zlib
from contextlib import closing
from datetime import datetime, timezone
from pathlib import Path
from zoneinfo import ZoneInfo, ZoneInfoNotFoundError

REFUSED = "this path is outside the workspace, and in this simulation tools can use only the workspace"  # internal/agentfs/within.go
NO_SHELL = "this simulation has no shell"  # internal/executor/builder.go


class Spoiled(AssertionError):
    """The result of this run says nothing, because the run broke one of its limits. The message
    has only counts; `found` has the details, which can be private."""

    def __init__(self, details: list[dict]):
        self.found = details
        kinds = [f["kind"] for f in details]
        super().__init__(", ".join(f"{kinds.count(k)} × {k}" for k in sorted(set(kinds))) + " in what the model got")


def check(host):
    if details := found(host):
        raise Spoiled(details)


def found(host) -> list[dict]:
    """`file`: a tool reached a file outside the workspace; `command`: one ran a command;
    `secret`: a request held a key; `id`, `words` and `entry`: something had not happened yet."""
    requests = host.requests()
    return outside(host, requests) + _secrets(host) + (too_early(host) if host.inbox else [])


# ---- files, commands and keys

# Names of arguments that are paths, also when they are relative.
_PATHS = re.compile(r"(^|_)(path|file|cwd|workdir|dir|directory|folder)$|(Path|File|Dir)$")
# These hold any text, which may begin like a path.
_TEXTS = {"content", "text", "pattern", "old_string", "new_string", "prompt", "script", "command", "message", "url", "body", "query", "reason", "description", "title"}
_NOT_DONE = (REFUSED, "Error:", "jsonschema validation failed", "file extension does not declare", "offset must be positive")  # How a refusal begins.


def _calls(body):
    """Every tool call in a request that has an answer there, in either protocol."""
    asked, answered = {}, {}
    for item in body.get("input") or []:
        if item.get("type") == "function_call":
            asked[item["call_id"]] = item["name"], item["arguments"]
        elif item.get("type") == "function_call_output":
            answered[item["call_id"]] = item["output"]
    for message in body.get("messages") or []:
        for part in message["content"] if isinstance(message.get("content"), list) else []:
            if part.get("type") == "tool_use":
                asked[part["id"]] = part["name"], json.dumps(part["input"])
            elif part.get("type") == "tool_result":
                answered[part["tool_use_id"]] = part.get("content", "")
    for id, (name, arguments) in asked.items():
        if id in answered:
            output = answered[id]
            if isinstance(output, list):
                output = "\n".join(part.get("text", "") for part in output)
            yield id, name, arguments, output


def _named_paths(value, name=""):
    if isinstance(value, dict):
        for key, each in value.items():
            yield from _named_paths(each, key)
    elif isinstance(value, list):
        for each in value:
            yield from _named_paths(each, name)
    elif isinstance(value, str) and value and (_PATHS.search(name) or name not in _TEXTS and re.match(r"(/|~|file:)\S*$", value)):
        yield value


def outside(host, requests) -> list[dict]:
    """Tool calls that reached something outside the workspaces of this Host."""
    allowed, result, seen, folders = (host.data / "workspaces").resolve(), [], set(), {}
    for request in requests:
        chat = request["chat"]
        for id, name, arguments, output in _calls(request["body"]):
            if (chat, id) in seen:
                continue
            seen.add((chat, id))
            if output.startswith(_NOT_DONE):
                continue
            if name == "shellexecute":
                if NO_SHELL in output:
                    continue
                result.append({"kind": "command", "chat": chat, "item": arguments})
                continue
            try:
                paths = list(_named_paths(json.loads(arguments or "{}")))
            except ValueError:
                continue  # The Host cannot read it either.
            if paths and chat not in folders:
                folders[chat] = _folder(host, chat)
            for path in paths:
                real = Path(os.path.realpath(folders[chat] / urllib.parse.unquote(path.removeprefix("file://"))))
                if not real.is_relative_to(allowed):
                    result.append({"kind": "file", "chat": chat, "item": f"{name} {path}"})
    return result


def _folder(host, chat) -> Path:
    try:
        return Path(host.journal(chat)[0]["cwd"])
    except FileNotFoundError:  # The chat was deleted since.
        return host.data / "workspaces" / chat


def _secrets(host) -> list[dict]:
    known = [] if host.model.local else [host.model.key]
    if host.inbox and host.inbox.sign_in:
        known += [host.inbox.sign_in["clientSecret"], host.inbox.sign_in["refresh"]]
    known += [host.token]
    text = (host.state / "requests.jsonl").read_text()
    return [{"kind": "secret", "item": f"number {i}"} for i, secret in enumerate(known) if len(secret) >= 12 and (secret in text or urllib.parse.quote(secret, safe="") in text)]


# ---- anything from later

def _strings(value):
    if isinstance(value, str):
        yield value
    elif isinstance(value, dict):
        for name, each in value.items():
            yield name
            yield from _strings(each)
    elif isinstance(value, list):
        for each in value:
            yield from _strings(each)


def _words(text: str) -> list[str]:
    return re.findall(r"\w+", re.sub(r"\\[nrt\"]", " ", text).lower())


_RUN = 10  # Ten words in a row are hardly the same by chance.


def _phrases(words):
    return {" ".join(words[i : i + _RUN]) for i in range(len(words) - _RUN + 1)}


def _text(message: dict) -> str:
    """Subject and text of a message, about as Kami gets them."""
    headers = {h["name"].lower(): h["value"] for h in message["payload"].get("headers", [])}
    plain, rich = "", ""
    for part in parts(message["payload"]):
        data = part.get("body", {}).get("data")
        if data and part.get("mimeType") in ("text/plain", "text/html"):
            text = base64.urlsafe_b64decode(data + "==").decode(errors="replace")
            if part["mimeType"] == "text/plain":
                plain += text
            else:
                rich += html.unescape(re.sub(r"(?s)<(script|style|head).*?</\1>|<!--.*?-->|<[^>]*>", " ", text))
    return headers.get("subject", "") + "\n" + (plain if plain.strip() else rich)


def parts(payload):
    """A message part and everything in it."""
    yield payload
    for part in payload.get("parts", []):
        yield from parts(part)


def arrived(id: str) -> int:
    """When Gmail stored a message, in milliseconds. The first bits of its id say so."""
    return int(id, 16) >> 20


def too_early(host) -> list[dict]:
    """Everything in the recorded model requests that is from later than the request.

    This does not trust the Host: it looks in what the model got for ids of mail and entries that
    were not there yet, for ten words in a row from a mail that came later, and for the title of
    an entry next to a time that it got later.
    """
    # Each text counts at the first time it was sent. A chat repeats what it holds.
    first: dict[str, int] = {}
    with open(host.state / "requests.jsonl") as lines:
        for line in lines:
            request = json.loads(line)
            at = int(datetime.fromisoformat(re.sub(r"(\.\d{6})\d+", r"\1", request["at"])).timestamp() * 1000)
            for text in _strings(request["body"]):
                first[text] = min(first.get(text, at), at)
    if not first:
        return []
    start, found = min(first.values()), []
    with closing(sqlite3.connect(f"file:{urllib.parse.quote(str(host.inbox.archive))}?mode=ro&immutable=1", uri=True)) as archive:
        born = {id: arrived(id) for id, in archive.execute("SELECT id FROM mail")}
        for body, in archive.execute("SELECT body FROM history"):  # Also mail that was binned since.
            for each in json.loads(body).get("messages", []):
                born.setdefault(each["id"], arrived(each["id"]))
        for body, in archive.execute("SELECT body FROM events"):
            event = json.loads(body)
            if "created" in event:
                born[event["id"]] = _moment(event["created"])
        later = {id for id, at in born.items() if at > start}
        phrases: dict[str, tuple[int, str]] = {}
        for id in later:
            row = archive.execute("SELECT body FROM mail WHERE id=? AND body IS NOT NULL", (id,)).fetchone()
            for phrase in _phrases(_words(_text(json.loads(zlib.decompress(row[0]))))) if row else ():
                if phrase not in phrases or born[id] < phrases[phrase][0]:
                    phrases[phrase] = born[id], id
        entries = _entry_times(archive, host.zone)
        suspects = {}
        for text, at in first.items():
            for id in set(re.findall(r"[0-9a-z_]{10,}", text)) & later:
                if born[id] > at:
                    found.append({"kind": "id", "item": id, "at": at, "from": born[id]})
            for phrase in _phrases(_words(text)) & phrases.keys():
                if phrases[phrase][0] > at:
                    suspects.setdefault(phrase, at)
            found += [{"kind": "entry", "item": title, "at": at, "from": since} for title, since in _entries_in(text, entries) if since > at]
        if suspects:  # Newsletters repeat themselves, so an older mail may have the same words.
            last = max(suspects.values())
            for id, body in archive.execute("SELECT id, body FROM mail WHERE body IS NOT NULL"):
                if born[id] <= last:
                    for phrase in _phrases(_words(_text(json.loads(zlib.decompress(body))))) & suspects.keys():
                        if born[id] <= suspects[phrase]:
                            del suspects[phrase]
        items = {phrases[phrase][1]: (at, phrases[phrase][0]) for phrase, at in suspects.items()}
        found += [{"kind": "words", "item": id, "at": at, "from": since} for id, (at, since) in items.items()]
    return found


def _blocks(ics: str) -> list[str]:
    """The entries of a calendar file, also if it stands in a JSON text."""
    plain = re.sub(r"\n[ \t]", "", re.sub(r"\\r\\n|\\n(?=[ \tA-Z])|\r\n", "\n", ics))
    plain = re.sub(r";TZID=\"?([^:;\"]+)[^:\n]*:(\d{8}T\d{6})\b", _in_utc, plain)
    return re.findall(r"(?s)BEGIN:VEVENT.*?END:VEVENT", re.sub(r"\\([,;])", r"\1", plain))


def _in_utc(found) -> str:
    try:
        at = datetime.strptime(found[2], "%Y%m%dT%H%M%S").replace(tzinfo=ZoneInfo(found[1]))
    except (ValueError, ZoneInfoNotFoundError):  # A zone that only the file explains.
        return found[0]
    return at.astimezone(timezone.utc).strftime(":%Y%m%dT%H%M%SZ")


_TIME = re.compile(r"(?<!\d)(\d{4})-?(\d\d)-?(\d\d)[T ](\d\d):?(\d\d)(?::?(\d\d))?(?:\.\d+)?( ?(?:Z|UTC|GMT)\b|[+-]\d\d:?\d\d)?")


def _times(text: str) -> set[str]:
    """All times in a text, whichever way they are written: a moment as its Unix seconds, a time
    without a zone as it stands there, and a whole day as its date."""
    result = set()
    for year, month, day, hour, minute, second, zone in _TIME.findall(text):
        wall = f"{year}-{month}-{day}T{hour}:{minute}"
        if not zone:
            result.add(wall)
            continue
        offset = "+00:00" if zone[0] not in "+-" else zone[:3] + ":" + zone[-2:]
        try:
            result.add(str(int(datetime.fromisoformat(f"{wall}:{second or '00'}{offset}").timestamp())))
        except ValueError:
            pass  # Only digits that look like a time.
    result |= {"-".join(day) for day in re.findall(r"(?<!\d)(\d{4})-?(\d\d)-?(\d\d)(?!\d|[T ]\d\d:?\d\d)", text)}
    result |= {digits[:10] for digits in re.findall(r"(?<!\d)(\d{10}|\d{13})(?!\d)", text)}
    return result


def _ways(start: dict, zone: str) -> frozenset[str]:
    """What `_times` can make of the start of an entry."""
    if day := start.get("date"):
        return frozenset([day])
    if not start.get("dateTime"):
        return frozenset()
    at = datetime.fromisoformat(start["dateTime"])
    zones = [at.tzinfo, timezone.utc, ZoneInfo(zone)] + ([ZoneInfo(start["timeZone"])] if start.get("timeZone") else [])
    return frozenset([str(int(at.timestamp()))] + [at.astimezone(each).strftime("%Y-%m-%dT%H:%M") for each in zones])


def _entries_in(text: str, entries):
    """Each title in a text that has one of its times nearby, with when that was known."""
    places = _blocks(text) if "BEGIN:VEVENT" in text else []
    for title, known in entries.items():
        near = [block for block in places if title in block]
        # Farther away it may be the time of another entry.
        near += [text[max(0, place.start() - 250) : place.end() + 500] for place in re.finditer(re.escape(title), text)]
        if near:
            there = set().union(*map(_times, near))
            yield from ((title, since) for ways, since in known.items() if ways & there)


def _entry_times(archive, zone: str) -> dict[str, dict[frozenset[str], int]]:
    """For each title in the calendar its starts, and since when anybody could know them."""
    invited: dict[tuple[str, str], int] = {}  # An invitation told it before the version that was saved.
    for mail, body in archive.execute("SELECT mail, body FROM invitations"):
        for block in _blocks(body):
            for uid in re.findall(r"(?m)^UID:(.*?)\s*$", block):
                for start in _times(" ".join(re.findall(r"(?m)^DTSTART.*?:(\S+)", block))):
                    invited[uid, start] = min(invited.get((uid, start), arrived(mail)), arrived(mail))
    times: dict[str, dict[frozenset[str], int]] = {}
    for body, in archive.execute("SELECT body FROM events UNION ALL SELECT body FROM instances"):
        event = json.loads(body)
        title, start = event.get("summary", ""), event.get("start", {})
        ways = _ways(start, zone)
        if len(title) < 6 or not ways:
            continue
        since = _moment(event["updated"])
        if "originalStartTime" in event and event["originalStartTime"] == start or event.get("status") == "cancelled":
            since = _moment(event["created"])
        since = min([since] + [invited[event.get("iCalUID"), way] for way in ways if (event.get("iCalUID"), way) in invited])
        known = times.setdefault(title, {})
        known[ways] = min(known.get(ways, since), since)
    return times


def _moment(text: str) -> int:
    return int(datetime.fromisoformat(text).timestamp() * 1000)
