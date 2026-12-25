"""Narrow, synthetic on-disk tests for the embedded CHAT5 persistence schema.

These check SQLite durability/uniqueness; they do not execute the Go service.
"""
import pathlib
import sqlite3
import tempfile
import unittest


class ChatPersistence(unittest.TestCase):
    def test_setup_progress_survives_restart_without_temporary_secrets(self):
        schema = pathlib.Path(__file__).with_name("chat_schema.sql").read_text()
        with tempfile.TemporaryDirectory(prefix="kami-chat5-setup-") as directory:
            path = pathlib.Path(directory) / "connectors.sqlite"
            with sqlite3.connect(path) as db:
                db.executescript(schema)
                db.execute("INSERT INTO connector_chat_setup(session,call,step,project) VALUES(?,?,?,?)",
                           ("owner", "card", "personal", "synthetic-project"))
            with sqlite3.connect(path) as db:
                db.executescript(schema)
                self.assertEqual(db.execute("SELECT step,project FROM connector_chat_setup").fetchall(),
                                 [("personal", "synthetic-project")])
                self.assertEqual([row[1] for row in db.execute("PRAGMA table_info(connector_chat_setup)")],
                                 ["session", "call", "step", "project"])

    def test_setup_error_survives_restart_for_localization_on_reopen(self):
        schema = pathlib.Path(__file__).with_name("chat_schema.sql").read_text()
        error = "enable gmail.googleapis.com in the selected Google project"
        with tempfile.TemporaryDirectory(prefix="kami-chat5-error-") as directory:
            path = pathlib.Path(directory) / "connectors.sqlite"
            with sqlite3.connect(path) as db:
                db.executescript(schema)
                db.execute("INSERT INTO connector_chat(session,call,delivery,service,continuation,status) VALUES(?,?,?,?,?,?)",
                           ("synthetic-owner", "saved-card", "delivery", "google", "Read calendar", "setup"))
                db.execute("UPDATE connector_chat SET error=? WHERE session=? AND call=?",
                           (error, "synthetic-owner", "saved-card"))
            with sqlite3.connect(path) as db:
                self.assertEqual(db.execute("SELECT status,error,continuation FROM connector_chat WHERE session=? AND call=?",
                                            ("synthetic-owner", "saved-card")).fetchone(),
                                 ("setup", error, "Read calendar"))

    def test_restart_keeps_original_work_and_one_delivery_identity(self):
        schema = pathlib.Path(__file__).with_name("chat_schema.sql").read_text()
        with tempfile.TemporaryDirectory(prefix="kami-chat5-") as directory:
            path = pathlib.Path(directory) / "connectors.sqlite"
            with sqlite3.connect(path) as db:
                db.executescript(schema)
                db.execute("INSERT INTO connector_chat(session,call,delivery,service,continuation,status) VALUES(?,?,?,?,?,?)",
                           ("synthetic-owner", "saved-card", "one-delivery", "google", "Find synthetic meeting", "signin"))
            with sqlite3.connect(path) as db:
                db.executescript(schema)
                db.execute("INSERT INTO connector_chat(session,call,delivery,service,continuation,status) VALUES(?,?,?,?,?,?) ON CONFLICT(session,call) DO NOTHING",
                           ("synthetic-owner", "saved-card", "duplicate-tap", "google", "Replacement prompt", "setup"))
                self.assertEqual(db.execute("SELECT delivery,continuation,status FROM connector_chat").fetchall(),
                                 [("one-delivery", "Find synthetic meeting", "signin")])
                db.execute("UPDATE connector_chat SET status='resuming' WHERE session=? AND call=?", ("synthetic-owner", "saved-card"))
            # A restart after delivery must retry the same identity, so the
            # Host's durable inbox can deduplicate the acknowledgement window.
            with sqlite3.connect(path) as db:
                self.assertEqual(db.execute("SELECT delivery FROM connector_chat WHERE status='resuming'").fetchall(), [("one-delivery",)])
                db.execute("UPDATE connector_chat SET status='completed'")
            with sqlite3.connect(path) as db:
                self.assertEqual(db.execute("SELECT delivery FROM connector_chat WHERE status<>'completed'").fetchall(), [])
                with self.assertRaises(sqlite3.IntegrityError):
                    db.execute("INSERT INTO connector_chat(session,call,delivery,service,continuation,status) VALUES(?,?,?,?,?,?)",
                               ("other-owner", "other-card", "one-delivery", "google", "other work", "setup"))


if __name__ == "__main__":
    unittest.main()
