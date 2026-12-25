"""Real SQLite checks for MEM10; does not execute or compile Go."""
import json
import pathlib
import re
import sqlite3
import tempfile
import unittest

class WakePersistence(unittest.TestCase):
    def test_pending_survives_reopen_and_ack_only_removes_its_report(self):
        text = pathlib.Path(__file__).with_name('store.go').read_text()
        schema = re.search(r'const schema = `(.*?)`', text, re.S).group(1)
        with tempfile.TemporaryDirectory(prefix='kami-mem10-') as directory:
            path = pathlib.Path(directory) / 'connectors.sqlite'
            with sqlite3.connect(path) as db:
                db.executescript(schema)
                db.execute("INSERT INTO pending(connection,data,report) VALUES('g','{}','accepted')")
                db.execute("INSERT INTO pending(connection,data,report) VALUES('g','{}','')")
            with sqlite3.connect(path) as db:
                self.assertEqual(db.execute('SELECT count(*) FROM pending').fetchone()[0], 2)
                db.execute("DELETE FROM pending WHERE report=?", ('accepted',))
                self.assertEqual(db.execute('SELECT report FROM pending').fetchall(), [('',)])
                self.assertIn('run', [r[1] for r in db.execute('PRAGMA table_info(syncs)')])

    def test_production_sql_prepares_against_the_schema(self):
        root = pathlib.Path(__file__).parent
        schema = re.search(r'const schema = `(.*?)`', (root / 'store.go').read_text(), re.S).group(1)
        with sqlite3.connect(':memory:') as db:
            db.executescript(schema)
            checked = 0
            for filename in ('store.go', 'wake.go', 'wake_store.go'):
                text = (root / filename).read_text()
                for literal in re.findall(r'(?:Exec|Query|QueryRow)\((`[^`]*`|"(?:[^"\\]|\\.)*")\s*[,)]', text, re.S):
                    statement = literal[1:-1] if literal.startswith('`') else json.loads(literal)
                    with self.subTest(file=filename, statement=statement):
                        db.execute('EXPLAIN ' + statement, [None] * statement.count('?'))
                    checked += 1
            self.assertGreater(checked, 15)

if __name__ == '__main__':
    unittest.main()
