"""Stand-ins for `claude` and `codex` that write and read the texts of a life.

They run as programs of their own (stand_in.py) and answer the prompts of write.py. `habit` in what a
program `says` is a bad one, or some of them:

    adds      it writes something that nobody planned, until it is told so
    always    it does so however often it is told
    forgets   it leaves out what it should say, until it is told so
    misses    as a reader it does not see what nobody planned
    mumbles   as a reader it gives no usable answer
"""

import json
import re
from pathlib import Path

import stand_in

EXTRA = "The rent goes up to 930 euros."


class Programs(stand_in.Programs):
    def __init__(self, folder, monkeypatch):
        super().__init__(folder, monkeypatch)
        for name in self._says:
            path = folder / name
            path.write_text(path.read_text().replace("import stand_in\nstand_in.main", "import writers\nwriters.main"))


def main(name, folder):
    habit = json.loads((Path(folder) / f"{name}.json").read_text()).get("habit", "")
    stand_in._answer = lambda prompt, schema: _answer(json.loads(prompt), schema, habit)
    stand_in.main(name, folder)


def _answer(asked, schema, habit):
    row = schema["properties"]["texts"]["items"]["properties"]
    if "text" in row:
        return {"texts": [_write(each, habit) for each in asked["texts"]]}
    if "mumbles" in habit:
        return {"texts": []}
    if "names" in row:
        return {"texts": [{"id": each["id"], "facts": [s for s in _sentences(each["text"]) if "misses" not in habit or s != EXTRA], "names": []} for each in asked["texts"]]}
    return {"texts": [{"id": each["id"], "facts": [{"number": fact["number"], "is": _same(fact["fact"], each)} for fact in each["facts"]]} for each in asked["texts"]]}


def _write(each, habit):
    told = "wrong" in each
    say = [] if "forgets" in habit and not told else [f"{s['fact']}." for s in each["say"]]
    if "always" in habit or "adds" in habit and not told:
        say.append(EXTRA)
    return {"id": each["id"], "subject": "Hello", "text": " ".join(["All is well here.", *say])}


def _sentences(text):
    return [s for s in re.split(r"(?<=[.])\s+", text) if s]


def _same(fact, each):
    return next((p["id"] for p in each["planned"] if p["fact"] in fact), "none" if fact == EXTRA else "given")
