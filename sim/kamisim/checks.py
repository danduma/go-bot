"""Looks through a finished run for what would make its result worthless.

A Host calls `check` when it stops, so nobody has to remember it:

- no tool may have used a file outside the workspace, or run a command. The Host writes down each
  path where it is resolved (files.jsonl), so it does not matter how a tool was asked;
- no request may hold the run's own keys or sign-in;
- with the owner's saved mail, no request may hold anything from later than itself. What the saved
  account could show at that moment is not from later, wherever the same thing comes up again.
"""

from __future__ import annotations

import base64
import functools
import html
import json
import re
import sqlite3
import subprocess
import urllib.parse
import zlib
from contextlib import closing
from datetime import datetime, timezone
from pathlib import Path
from zoneinfo import ZoneInfo, ZoneInfoNotFoundError

REFUSED = "this path is outside the workspace, and in this simulation tools can use only the workspace"  # internal/agentfs/within.go
SPOILED = "spoiled.json"  # in the state folder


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
    """`file`: a tool used a file outside the workspace; `command`: one ran a command; `secret`: a
    request held a key; `id`, `words` and `entry`: something had not happened yet."""
    details = earlier(host) + outside(host) + _commands(host.requests()) + _secrets(host) + (too_early(host) if host.inbox else [])
    return list({json.dumps(each, sort_keys=True): each for each in details}.values())


def earlier(host) -> list[dict]:
    """What was found before, also in the Host that this one is a copy of."""
    path = host.state / SPOILED
    return json.loads(path.read_text()) if path.exists() else []


# ---- files, commands and keys

def outside(host) -> list[dict]:
    """Files that tools used outside the workspaces and the memory of this Host."""
    allowed, path = [(host.data / name).resolve() for name in ("workspaces", "memory")], host.state / "files.jsonl"
    used = [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []
    return [{"kind": "file", "item": each} for each in used if ".." in Path(each).parts or not any(Path(each).is_relative_to(folder) for folder in allowed)]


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


def _commands(requests) -> list[dict]:
    """Commands that ran. In a simulation each one fails before it starts, also in the background."""
    result = {}
    for request in requests:
        jobs = set()
        for id, name, arguments, output in _calls(request["body"]):
            started = re.match(r"job_id=(\S+) status=\w+( promoted_after=)?", output)
            if name == "shellexecute" and started:
                jobs.add(started[1])
            told = re.search(r"\njob_id=(\S+) status=(\w+)", output) if name == "job_output" else None
            if name == "shellexecute" and (output.startswith("exit_code=") or started and started[2]) or \
                    told and told[1] in jobs and (told[2] == "completed" or re.match(r"std(out|err): ", output)):
                result[request["chat"], id] = {"kind": "command", "chat": request["chat"], "item": arguments}
    return list(result.values())


def secrets(host) -> list[str]:
    """What no model and no error may show. A shorter one could be an ordinary word."""
    known = [host.token, host.model.key]
    if host.inbox and host.inbox.sign_in:
        known += [host.inbox.sign_in["clientSecret"], host.inbox.sign_in["refresh"]]
    return [secret for secret in known if len(secret) >= 12]


def _secrets(host) -> list[dict]:
    text = (host.state / "requests.jsonl").read_text()
    return [{"kind": "secret", "item": f"number {i}"} for i, secret in enumerate(secrets(host)) if secret in text or urllib.parse.quote(secret, safe="") in text]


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


_BLOCK = r"</?(?:p|br|div|tr|li|h[1-6]|table|ul|ol|pre|blockquote|td|th)\b[^>]*>"  # thirdparty/accounts/text.go


def _page(text: str) -> tuple[str, str]:
    """The words of a page in two ways. Only the second, which is Kami's own, keeps a word
    together that is partly bold."""
    text = re.sub(r"(?s)<(script|style|head)\b.*?</\1>|<!--.*?-->", " ", text)
    return html.unescape(re.sub(r"<[^>]*>", " ", text)), html.unescape(re.sub(r"<[^>]*>", "", re.sub(_BLOCK, "\n", text, flags=re.I)))


def _texts(message: dict, everything=False) -> list[str]:
    """The words of a message, about as Kami gets them. `everything` adds whatever else is in it."""
    headers = {h["name"].lower(): h["value"] for h in message["payload"].get("headers", [])}
    plain, rich, joined, other = "", "", "", ""
    for part in parts(message["payload"]):
        data, kind = part.get("body", {}).get("data"), part.get("mimeType", "")
        if data and kind.startswith("text/"):
            text = base64.urlsafe_b64decode(data + "==").decode(errors="replace")
            if kind == "text/plain":
                plain += text
            elif kind == "text/html":
                spaced, together = _page(text)
                rich, joined = rich + spaced, joined + together
            else:
                other += text
    subject = headers.get("subject", "") + "\n"
    if not everything:
        return [subject + plain] if plain.strip() else [subject + rich, subject + joined]
    to = f"To: {headers.get('to', '')}\n\n"
    # And as Google's own answer, whose names and headers can stand in a later mail too.
    answer = json.dumps(message, sort_keys=True, ensure_ascii=False, default=str)
    answer = re.sub(r'"data": "[^"]*"', '"data": ""', answer)
    return [subject + plain, subject + rich, to + plain, to + rich, to + joined, other, message.get("snippet", ""), *headers.values(), answer]


def parts(payload):
    """A message part and everything in it."""
    yield payload
    for part in payload.get("parts", []):
        yield from parts(part)


def arrived(id: str) -> int:
    """When Gmail stored a message, in milliseconds. The first bits of its id say so."""
    return int(id, 16) >> 20


def too_early(host) -> list[dict]:
    """Everything in the recorded model requests that is from later than the request: ids of mail
    and entries that were not there yet, ten words in a row from a mail or an entry that came
    later, and the title of an entry next to a time that it got later."""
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
    with closing(_opened(host.inbox.archive)) as archive:
        calendar = _calendar(host.binary, host.inbox.archive)
        suspects = _suspects(first, archive, calendar, host.zone)
        _acquit(suspects, _shown(archive, calendar, host.inbox.stored, max((s["at"] for s in suspects.values()), default=0)))
    result = {(s["kind"], s["item"]): s for s in suspects.values()}
    return list(result.values())


def _opened(path) -> sqlite3.Connection:
    return sqlite3.connect(f"file:{urllib.parse.quote(str(path))}?mode=ro&immutable=1", uri=True)


@functools.lru_cache(maxsize=2)
def _calendar(binary: Path, archive: Path) -> list[tuple[int, dict]]:
    """Each version of each entry that the saved account can show, and since when it does."""
    environment = {"KAMI_SIM_KNOWN": str(archive), "HOST_ACCOUNT_ID": "owner", "HOST_ID": "check", "HOST_API_TOKEN": "unused" * 6}
    lines = subprocess.run([binary], env=environment, check=True, stdout=subprocess.PIPE, text=True).stdout
    return [(line["since"], line["body"]) for line in map(json.loads, lines.splitlines())]


def _suspects(first: dict[str, int], archive, calendar, zone: str) -> dict[tuple, dict]:
    """What came up before the thing that it seems to be from. `item` is what to look at."""
    start, suspects = min(first.values()), {}

    def suspect(kind, what, item, at, since):
        if since > at and at < suspects.get((kind, what), {"at": since})["at"]:
            suspects[kind, what] = {"kind": kind, "item": item, "at": at, "from": since}

    born = {id: arrived(id) for id, in archive.execute("SELECT id FROM mail")}
    for body, in archive.execute("SELECT body FROM history"):  # Also mail that was binned since.
        for each in json.loads(body).get("messages", []):
            born.setdefault(each["id"], arrived(each["id"]))
    for body, in archive.execute("SELECT body FROM events"):
        event = json.loads(body)
        if "created" in event:
            born[event["id"]] = _moment(event["created"])
    entries: dict[str, dict[frozenset[str], int]] = {}  # For each title its starts, and since when.
    phrases: dict[str, int] = {}  # What the model got, and when first.
    for text, at in first.items():
        for phrase in _phrases(_words(text)):
            phrases[phrase] = min(phrases.get(phrase, at), at)

    def words(text, id, since):
        for phrase in _phrases(_words(text)) & phrases.keys():
            suspect("words", phrase, id, phrases[phrase], since)

    for since, body in calendar:
        born[body["id"]] = min(born.get(body["id"], since), since)
        title, ways = body.get("summary", ""), _ways(body.get("start", {}), zone)
        if len(title) >= 6 and ways:
            known = entries.setdefault(title, {})
            known[ways] = min(known.get(ways, since), since)
        if since > start:
            words(_entry_text(body), body["id"], since)
    unborn = {id for id, at in born.items() if at > start}
    for id in unborn:
        for body, in archive.execute("SELECT body FROM mail WHERE id=? AND body IS NOT NULL", (id,)):
            words("\n".join(_texts(_unpacked(body))), id, born[id])
    for text, at in first.items():
        for id in set(re.findall(r"\w{10,}", text)) & unborn:
            suspect("id", id, id, at, born[id])
        for title, near in _titles_in(text, entries):
            later = {ways: since for ways, since in entries[title].items() if since > at}
            for piece in near if later else ():
                times = _times(piece)
                if any(ways & times for ways in later):
                    times -= _explained(piece, calendar, at)
                for ways, since in later.items():
                    if ways & times:
                        suspect("entry", (title, ways), title, at, since)
    return suspects


def _acquit(suspects: dict[tuple, dict], shown):
    """Takes away what the saved account had shown by then in another place. Newsletters repeat
    themselves, and a mail can name a time before anybody changes the entry."""
    for since, text in shown:
        if not suspects:
            return
        there = None
        for key, suspect in list(suspects.items()):
            kind, what = key
            if since > suspect["at"]:
                continue
            if kind == "words":
                there = there if there is not None else _phrases(_words(text))
                known = what in there
            elif kind == "id":
                known = what in text
            else:
                title, ways = what
                known = title in text and any(ways & _times(each) for _, near in _titles_in(text, [title]) for each in near)
            if known:
                del suspects[key]


def _shown(archive, calendar, stored: Path, until: int):
    """Every text that the account could show up to a time, and since when."""
    if not until:
        return
    for since, body in calendar:
        if since <= until:
            yield since, _entry_text(body) + "\n\n" + json.dumps(body, ensure_ascii=False)
    for id, body in archive.execute("SELECT mail, body FROM invitations"):
        if arrived(id) <= until:
            yield arrived(id), "\n".join(_blocks(body))
    for id, body in archive.execute("SELECT id, body FROM mail WHERE body IS NOT NULL"):
        if arrived(id) <= until:
            yield arrived(id), "\n\n".join(_texts(_unpacked(body), everything=True))
    if (stored / "google.sqlite").exists():  # Of older mail the archive has only the ids.
        with closing(sqlite3.connect(f"file:{urllib.parse.quote(str(stored / 'google.sqlite'))}?mode=ro", uri=True)) as answers:
            for path, body in answers.execute("SELECT path, body FROM answers"):
                message = re.search(r"/messages/([0-9a-f]+)\?", path)
                if message and "payload" in (found := json.loads(body)) and arrived(message[1]) <= until:
                    yield arrived(message[1]), "\n\n".join(_texts(found, everything=True))


def _unpacked(body: bytes) -> dict:
    return json.loads(zlib.decompress(body))


def _entry_text(body: dict) -> str:
    summary, about, place = (body.get(name) or "" for name in ("summary", "description", "location"))
    return "\n".join([summary, about, place, *(_page(about) if "<" in about else ())])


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
    text = re.sub(r"_R?\d{8}(T\d{6}Z?)?", "_", text)  # The id of a date in a series, or of a part of one, names its first day.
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


def _titles_in(text: str, titles):
    """Each title that is in a text, with the pieces of the text in which its time may be."""
    blocks = _blocks(text) if "BEGIN:VEVENT" in text else []
    for title in titles:
        near = [block for block in blocks if title in block]
        if title in text:  # Farther away it may be the time of another entry.
            near += [text[max(0, place.start() - 250) : place.end() + 500] for place in re.finditer(re.escape(title), text)]
        if near:
            yield title, near


def _explained(piece: str, calendar, at: int) -> set[str]:
    """The times that belong to entries which are named in this piece and were known."""
    result = set()
    for since, body in calendar:
        if since <= at and (body["id"] in piece or body.get("summary") and body["summary"] in piece):
            result |= _times(json.dumps(body))
    return result


def _moment(text: str) -> int:
    return int(datetime.fromisoformat(text).timestamp() * 1000)
