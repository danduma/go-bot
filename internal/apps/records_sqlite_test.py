"""No-Go lane checks: execute the production SQL with Python's real SQLite.

This checks SQL/storage semantics, not the Go wrappers. Run records_test.go in
an authorized compiler lane to verify the exported Go API.
"""
import pathlib
import re
import sqlite3
import subprocess
import sys
import tempfile
import unittest

SOURCE = pathlib.Path(__file__).with_name("records.go")


def statement(name, path=SOURCE):
    source = path.read_text()
    return re.search(r"const " + name + r" = `([\s\S]*?)`", source).group(1)


class RecordsSQLiteTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.path = pathlib.Path(self.temp.name) / "records.sqlite"
        self.db = sqlite3.connect(self.path)
        self.addCleanup(self.db.close)
        self.db.executescript(statement("recordsSchema"))
        self.db.execute("PRAGMA foreign_keys=ON")
        self.db.execute("INSERT INTO collections VALUES(?)", ("meals",))
        self.db.commit()

    def save(self, key, value, deleted, position):
        self.db.execute(statement("recordSaveSQL"), ("meals", key, value, deleted, position, "2026-12-25"))

    def test_schema_record_log_and_retry_uniqueness(self):
        self.save("one", '{"name":"Ramen"}', 0, 1)
        self.db.execute(statement("recordLogSQL"), ("change-1", "request", "meals", "one", "put", '{"name":"Ramen"}', 0, "2026-12-25"))
        self.db.commit()
        self.assertEqual(self.db.execute(statement("recordReadSQL"), ("meals", "one")).fetchone()[2], '{"name":"Ramen"}')
        with self.assertRaises(sqlite3.IntegrityError):
            self.db.execute(statement("recordLogSQL"), ("change-1", "request", "meals", "one", "put", "{}", 0, "2026-12-25"))
        self.db.rollback()
        self.assertEqual(self.db.execute("select count(*) from changes").fetchone()[0], 1)

    def test_atomic_rollback_and_killed_writer(self):
        self.save("one", "{}", 0, 1)
        self.db.commit()
        code = """import sqlite3,sys,os,signal
c=sqlite3.connect(sys.argv[1]); c.execute('BEGIN IMMEDIATE')
c.execute("UPDATE records SET value='{\\\"lost\\\":true}'")
os.kill(os.getpid(), signal.SIGKILL)
"""
        killed = subprocess.run([sys.executable, "-c", code, str(self.path)])
        self.assertEqual(killed.returncode, -9)
        self.assertEqual(self.db.execute("select value from records").fetchone()[0], "{}")
        self.assertEqual(self.db.execute("pragma integrity_check").fetchone()[0], "ok")

    def test_numbered_change_feed_and_durable_receipts(self):
        for n in range(5):
            value = '{"n":%d}' % n
            self.save("one", value, n == 4, n + 1)
            self.db.execute(statement("recordLogSQL"), (str(n), "request", "meals", "one", "patch", value, n == 4, "2026-12-25"))
        self.db.commit()
        # A separate connection represents a fresh process/device resuming at N.
        reopened = sqlite3.connect(self.path)
        self.addCleanup(reopened.close)
        page = reopened.execute(statement("recordAfterSQL"), (2, 3)).fetchall()
        self.assertEqual([row[0] for row in page], [3, 4, 5])
        self.assertEqual(page[-1][7], 1)
        self.assertEqual(reopened.execute("select count(*) from changes").fetchone()[0], 5)

    def test_full_database_rolls_back_and_surfaces_sqlite_full(self):
        self.save("one", "{}", 0, 1)
        self.db.commit()
        pages = self.db.execute("PRAGMA page_count").fetchone()[0]
        self.db.execute("PRAGMA max_page_count=%d" % (pages + 2))
        with self.assertRaises(sqlite3.OperationalError) as caught:
            self.save("large", '{"value":"' + 'x' * 65536 + '"}', 0, 2)
        self.assertEqual(caught.exception.sqlite_errorcode, sqlite3.SQLITE_FULL)
        self.db.rollback()
        self.assertEqual(self.db.execute("select count(*) from records").fetchone()[0], 1)
        self.assertEqual(self.db.execute("select value from records").fetchone()[0], "{}")

    def test_per_app_database_isolation(self):
        self.save("one", '{"private":"A"}', 0, 1)
        self.db.commit()
        other = sqlite3.connect(pathlib.Path(self.temp.name) / "other.sqlite")
        self.addCleanup(other.close)
        other.executescript(statement("recordsSchema"))
        self.assertEqual(other.execute("select count(*) from records").fetchone()[0], 0)

    def test_literal_json_field_names(self):
        import json
        fields = {'a"b': 3, 'a.b': 4, "": 5, "normal": 6}
        self.save("one", json.dumps(fields), 0, 1)
        for key, expected in fields.items():
            found = self.db.execute("SELECT " + statement("recordFieldSQL") + " FROM records", (key,)).fetchone()[0]
            self.assertEqual(found, expected)

    def test_approval_association_survives_reopen_and_rejects_duplicate(self):
        approval_source = SOURCE.with_name("records_approval.go")
        insert = statement("recordApprovalSaveSQL", approval_source)
        read = statement("recordApprovalReadSQL", approval_source)
        payload = '{"app":"synthetic","changes":["stable-change-id"]}'
        self.db.execute(insert, (payload, "owner-request"))
        self.db.commit()
        reopened = sqlite3.connect(self.path)
        self.addCleanup(reopened.close)
        self.assertEqual(reopened.execute(read, (payload,)).fetchone()[0], "owner-request")
        with self.assertRaises(sqlite3.IntegrityError):
            reopened.execute(insert, (payload, "second-request"))
        reopened.rollback()
        self.assertEqual(reopened.execute(read, (payload,)).fetchone()[0], "owner-request")

    def test_readonly_boundary_and_snapshot(self):
        self.save("one", '{"saved":true}', 0, 1)
        self.db.commit()
        ro = sqlite3.connect(self.path.as_uri() + "?mode=ro", uri=True)
        self.addCleanup(ro.close)
        ro.execute("PRAGMA query_only=ON")
        self.assertEqual(ro.execute("select count(*) from records").fetchone()[0], 1)
        with self.assertRaises(sqlite3.OperationalError):
            ro.execute("WITH x AS (SELECT 1) DELETE FROM records")
        snapshot = pathlib.Path(self.temp.name) / "snapshot.sqlite"
        self.db.execute("VACUUM INTO ?", (str(snapshot),))
        self.save("one", "{}", 1, 2)
        self.db.commit()
        copy = sqlite3.connect(snapshot)
        self.addCleanup(copy.close)
        self.assertEqual(copy.execute("select value,deleted from records").fetchone(), ('{"saved":true}', 0))


if __name__ == "__main__":
    unittest.main()
