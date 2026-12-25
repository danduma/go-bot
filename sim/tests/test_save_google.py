"""save_google.py with a made-up Google. It must be possible to tell a whole copy from a broken-off one."""

import importlib.util
import sqlite3
import urllib.error
from contextlib import closing
from datetime import datetime, timedelta, timezone

import pytest

from kamisim import private
from kamisim.host import REPOSITORY

spec = importlib.util.spec_from_file_location("save_google", REPOSITORY / "sim" / "save_google.py")
save_google = importlib.util.module_from_spec(spec)
spec.loader.exec_module(save_google)

START = datetime(2021, 3, 10, 12, tzinfo=timezone.utc)


class MadeUpGoogle:
    """Has a mail for each of ten days, and breaks off after `most` messages."""

    token = {"scope": " ".join(save_google.SCOPES)}

    def __init__(self, now, most=99, gone=()):
        self.ids = [f"{int((now - timedelta(days=d, minutes=1)).timestamp() * 1000) << 20:x}" for d in range(10)]
        self.most, self.gone = most, gone

    def get(self, url, **query):
        if url.endswith("/profile"):
            return {"historyId": "50", "messagesTotal": 10}
        if url.endswith("/messages"):
            return {"messages": [{"id": id, "threadId": id} for id in self.ids]}
        if "/messages/" in url:
            id = url.rsplit("/", 1)[1]
            if id in self.gone:
                raise urllib.error.HTTPError(url, 404, "gone", {}, None)
            if self.most == 0:
                raise KeyboardInterrupt
            self.most -= 1
            return {"id": id, "threadId": id, "historyId": "50", "internalDate": str(int(id, 16) >> 20), "labelIds": [], "payload": {"headers": []}}
        return {}


@pytest.fixture
def save(tmp_path, monkeypatch):
    clock = [START.timestamp()]
    monkeypatch.setattr(save_google.time, "time", lambda: clock[0])
    monkeypatch.setattr(save_google.time, "sleep", lambda _: None)

    def save(google, after=0):
        clock[0] = START.timestamp() + after
        with closing(save_google.open_copy(tmp_path)) as db:
            save_google.save(google, db, 396)
    return save


def until(folder):
    with closing(private._saved(folder)) as source:
        return private._complete_until(source)


def test_a_broken_off_copy_is_not_used(save, tmp_path):
    with pytest.raises(KeyboardInterrupt):
        save(MadeUpGoogle(START, most=4))
    with pytest.raises(RuntimeError, match="10 messages have no text"):
        until(tmp_path)
    save(MadeUpGoogle(START), after=60)
    assert until(tmp_path) == int((START.timestamp() + 60) * 1000)
    # The next one breaks off too: the last whole copy still counts.
    with pytest.raises(KeyboardInterrupt):
        save(MadeUpGoogle(START + timedelta(days=5), most=2), after=5 * 86400)
    assert until(tmp_path) == int((START.timestamp() + 60) * 1000)


def test_a_message_that_is_gone_leaves_no_hole(save, tmp_path):
    google = MadeUpGoogle(START)
    google.gone = google.ids[3:4]
    save(google)
    assert until(tmp_path) == START.timestamp() * 1000
    with closing(private._saved(tmp_path)) as db:
        assert db.execute("SELECT count(*) FROM messages").fetchone() == (9,)


def test_a_hole_is_counted(save, tmp_path):
    google = MadeUpGoogle(START)
    save(google)
    with closing(sqlite3.connect(tmp_path / "mailbox.sqlite")) as db:
        db.execute("UPDATE messages SET body=NULL WHERE id IN (?,?)", google.ids[2:4])
        db.commit()
    with pytest.raises(RuntimeError, match="2 messages have no text"):
        until(tmp_path)
