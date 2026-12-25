#!/usr/bin/env python3
"""Copy the owner's Gmail and Calendar to this computer, read-only.

    python3 -I sim/save_google.py --client <OAuth desktop client JSON>

Everything goes to ~/kami-sim-private, outside Git. The order matters: Gmail keeps
its record of what was read, archived or labelled for about a week, so that comes
first. Run it again to continue a stopped copy or to add what is new.

Only Python's standard library is used. After sign-in, every request is a GET.
"""
import argparse, base64, hashlib, http.server, json, os, pathlib, secrets, sqlite3
import ssl, subprocess, sys, time, urllib.error, urllib.parse, urllib.request

SCOPES = {
    "https://www.googleapis.com/auth/gmail.readonly",
    "https://www.googleapis.com/auth/calendar.readonly",
}
MAIL = "https://gmail.googleapis.com/gmail/v1/users/me"
CALENDAR = "https://www.googleapis.com/calendar/v3"
# The python.org build has no certificates of its own; macOS keeps a set here.
TLS = ssl.create_default_context(cafile="/etc/ssl/cert.pem" if os.path.exists("/etc/ssl/cert.pem") else None)
SECONDS_PER_MESSAGE = 0.65  # a little under 100 messages a minute


def say(text):
    print(time.strftime("%H:%M:%S"), text, flush=True)


def post_token(client, fields):
    body = urllib.parse.urlencode({**fields, "client_id": client["client_id"], "client_secret": client["client_secret"]})
    with urllib.request.urlopen(urllib.request.Request(client["token_uri"], body.encode()), timeout=60, context=TLS) as r:
        return json.load(r)


def check_scopes(token):
    granted = set(token.get("scope", "").split())
    if granted - SCOPES:
        sys.exit("Google granted more than read-only access; nothing was copied: " + " ".join(sorted(granted - SCOPES)))
    if not any("gmail" in s for s in granted):
        sys.exit("Gmail was not ticked on Google's page. Run this again and tick it.")


def reachable(client):
    """Prove both Google addresses answer before asking the owner to sign in."""
    for url in (client["token_uri"], MAIL + "/profile"):
        try:
            urllib.request.urlopen(url, timeout=30, context=TLS).close()
        except urllib.error.HTTPError:
            pass  # An answer without a sign-in is an error, but it is an answer.


def sign_in(client, wait):
    reachable(client)
    verifier, state = secrets.token_urlsafe(64), secrets.token_urlsafe(24)
    answer = {}

    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            q = dict(urllib.parse.parse_qsl(urllib.parse.urlsplit(self.path).query))
            ok = secrets.compare_digest(q.get("state", ""), state)
            if ok:
                answer.update(q)
            self.send_response(200 if ok else 404)
            self.send_header("Content-Type", "text/plain; charset=utf-8")
            self.end_headers()
            self.wfile.write(b"Done. You can close this tab." if ok else b"")

        def log_message(self, *_):
            pass

    server = http.server.HTTPServer(("127.0.0.1", 0), Handler)
    server.timeout = 5
    redirect = f"http://127.0.0.1:{server.server_port}"
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    url = client["auth_uri"] + "?" + urllib.parse.urlencode({
        "client_id": client["client_id"], "redirect_uri": redirect, "response_type": "code",
        "scope": " ".join(sorted(SCOPES)), "state": state, "code_challenge": challenge,
        "code_challenge_method": "S256", "access_type": "offline", "prompt": "consent select_account",
    })
    subprocess.run(["open", url], check=False)
    say("Waiting for sign-in in the browser")
    end = time.time() + wait
    while not answer and time.time() < end:
        server.handle_request()
    server.server_close()
    if "code" not in answer:
        sys.exit("Sign-in did not finish: " + answer.get("error", "no answer in time"))
    for attempt in range(5):  # The code works once, so a network fault must not lose it.
        try:
            return post_token(client, {"grant_type": "authorization_code", "code": answer["code"],
                                       "code_verifier": verifier, "redirect_uri": redirect})
        except urllib.error.HTTPError as e:
            sys.exit(f"Google refused the sign-in ({e.code}): " + e.read().decode(errors="replace")[:300])
        except OSError as e:
            if attempt == 4:
                raise
            say(f"Trying again: {e}")
            time.sleep(3)


class Google:
    def __init__(self, client, path, wait):
        self.client, self.path = client, path
        self.token = json.loads(path.read_text()) if path.exists() else {}
        if self.token:
            try:
                self.refresh()
            except urllib.error.HTTPError as e:
                say(f"The saved sign-in no longer works ({e.code})")
                self.token = {}
        if not self.token:
            token = sign_in(client, wait)
            check_scopes(token)
            self.keep(token)

    def keep(self, token):
        self.token = {**self.token, **token, "until": time.time() + token["expires_in"] - 120}
        fd = os.open(self.path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
        with os.fdopen(fd, "w") as f:
            json.dump(self.token, f)

    def refresh(self):
        token = post_token(self.client, {"grant_type": "refresh_token", "refresh_token": self.token["refresh_token"]})
        check_scopes({"scope": token.get("scope", self.token.get("scope", ""))})
        self.keep(token)

    def get(self, url, **query):
        if query:
            url += "?" + urllib.parse.urlencode(query, doseq=True)
        for attempt in range(12):
            if time.time() > self.token["until"]:
                self.refresh()
            request = urllib.request.Request(url, headers={"Authorization": "Bearer " + self.token["access_token"]})
            try:
                with urllib.request.urlopen(request, timeout=90, context=TLS) as r:
                    return json.load(r)
            except urllib.error.HTTPError as e:
                text = e.read().decode(errors="replace")
                limited = e.code == 429 or e.code >= 500 or (e.code == 403 and "ateLimit" in text)
                if not limited or attempt == 11:
                    e.detail = text
                    raise
            except (urllib.error.URLError, TimeoutError, ConnectionError, json.JSONDecodeError):
                if attempt == 11:
                    raise
            time.sleep(min(60, 2 ** attempt))


def pages(google, url, key, **query):
    while True:
        page = google.get(url, **query)
        yield page.get(key, []), page
        if not page.get("nextPageToken"):
            return
        query["pageToken"] = page["nextPageToken"]


def save_history(google, db):
    """Find the oldest point Gmail still answers for, and keep everything after it."""
    profile = google.get(MAIL + "/profile")
    newest, began = int(profile["historyId"]), time.time()
    db.execute("INSERT INTO runs(at, history_id, total) VALUES(?,?,?)", (began, str(newest), profile.get("messagesTotal")))

    def alive(start):
        try:
            google.get(MAIL + "/history", startHistoryId=start, maxResults=1)
            return True
        except urllib.error.HTTPError as e:
            if e.code == 404:
                return False
            raise

    low, high = 1, newest
    if alive(low):
        high = low
    while high - low > 1:
        middle = (low + high) // 2
        if alive(middle):
            high = middle
        else:
            low = middle
    count = 0
    for records, _ in pages(google, MAIL + "/history", "history", startHistoryId=high, maxResults=500):
        db.executemany("INSERT OR IGNORE INTO history(id, body) VALUES(?,?)", [(int(r["id"]), json.dumps(r)) for r in records])
        db.commit()
        count += len(records)
    say(f"History: {count} records")
    return began


def save_calendar(google, db):
    if "https://www.googleapis.com/auth/calendar.readonly" not in google.token.get("scope", ""):
        return say("Calendar: not allowed at sign-in, skipped")
    now = time.time()
    stamp = lambda t: time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(t))
    count = 0
    for calendars, _ in pages(google, CALENDAR + "/users/me/calendarList", "items"):
        for c in calendars:
            db.execute("INSERT OR REPLACE INTO calendars VALUES(?,?)", (c["id"], json.dumps(c)))
            where = f"{CALENDAR}/calendars/{urllib.parse.quote(c['id'], safe='')}/events"
            try:
                for events, _ in pages(google, where, "items", showDeleted="true", maxResults=2500,
                                       timeMin=stamp(now - 396 * 86400), timeMax=stamp(now + 366 * 86400)):
                    # Each version is kept, so a later run does not hide an earlier one.
                    db.executemany("INSERT OR IGNORE INTO events VALUES(?,?,?,?)",
                                   [(c["id"], e["id"], e.get("updated", ""), json.dumps(e)) for e in events])
                    count += len(events)
            except urllib.error.HTTPError as e:
                say(f"One calendar could not be read ({e.code})")
            db.commit()
    say(f"Calendar: {count} events")


def save_messages(google, db, days):
    db.execute("INSERT OR REPLACE INTO labels VALUES(?,?)", (time.time(), json.dumps(google.get(MAIL + "/labels"))))
    count = 0
    for found, _ in pages(google, MAIL + "/messages", "messages", maxResults=500):
        db.executemany("INSERT OR IGNORE INTO messages(id, thread) VALUES(?,?)", [(m["id"], m["threadId"]) for m in found])
        db.commit()
        count += len(found)
    say(f"Mail: {count} message IDs, without Trash and Spam")
    wanted = []
    for found, _ in pages(google, MAIL + "/messages", "messages", maxResults=500, q=f"newer_than:{days}d"):
        wanted += [m["id"] for m in found]
    have = {r[0] for r in db.execute("SELECT id FROM messages WHERE body IS NOT NULL")}
    wanted = [i for i in wanted if i not in have]
    say(f"Mail: {len(wanted)} messages to copy, newest first")
    for n, i in enumerate(wanted, 1):
        started = time.time()
        try:
            m = google.get(f"{MAIL}/messages/{i}", format="full")
            db.execute("UPDATE messages SET at=?, body=?, copied=? WHERE id=?", (int(m["internalDate"]), json.dumps(m), time.time(), i))
        except urllib.error.HTTPError as e:
            if e.code != 404:
                raise
            db.execute("DELETE FROM messages WHERE id=? AND body IS NULL", (i,))  # Deleted since the list was made.
        if n % 50 == 0 or n == len(wanted):
            db.commit()
        if n % 1000 == 0:
            say(f"Mail: {n} of {len(wanted)}")
        time.sleep(max(0, SECONDS_PER_MESSAGE - (time.time() - started)))
    say("Mail: complete")


def open_copy(folder):
    db = sqlite3.connect(folder / "mailbox.sqlite")
    db.execute("PRAGMA journal_mode=WAL")  # Others can read while this copies.
    db.executescript("""
        CREATE TABLE IF NOT EXISTS runs(at REAL, history_id TEXT, total INTEGER);
        CREATE TABLE IF NOT EXISTS history(id INTEGER PRIMARY KEY, body TEXT);
        CREATE TABLE IF NOT EXISTS labels(at REAL PRIMARY KEY, body TEXT);
        CREATE TABLE IF NOT EXISTS messages(id TEXT PRIMARY KEY, thread TEXT, at INTEGER, body TEXT, copied REAL);
        CREATE TABLE IF NOT EXISTS calendars(id TEXT PRIMARY KEY, body TEXT);
        CREATE TABLE IF NOT EXISTS events(calendar TEXT, id TEXT, updated TEXT, body TEXT, PRIMARY KEY(calendar, id, updated));
    """)
    return db


def save(google, db, days, only_history=False):
    began = save_history(google, db)
    if not only_history:
        save_calendar(google, db)
        save_messages(google, db, days)
        # Last of all, and by the time in `runs`: only such a run is a whole copy.
        db.execute("CREATE TABLE IF NOT EXISTS finished(at REAL PRIMARY KEY, days INTEGER)")
        db.execute("INSERT INTO finished VALUES(?,?)", (began, days))
    db.commit()


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--client", required=True, type=pathlib.Path)
    p.add_argument("--folder", type=pathlib.Path, default=pathlib.Path.home() / "kami-sim-private")
    p.add_argument("--days", type=int, default=396, help="how far back to copy whole messages")
    p.add_argument("--wait", type=int, default=6 * 3600, help="seconds to wait for the sign-in")
    p.add_argument("--only-history", action="store_true")
    a = p.parse_args()
    os.umask(0o077)
    a.folder.mkdir(mode=0o700, exist_ok=True)
    google = Google(next(iter(json.loads(a.client.read_text()).values())), a.folder / "google-token.json", a.wait)
    say("Signed in, read-only")
    save(google, open_copy(a.folder), a.days, a.only_history)


if __name__ == "__main__":
    main()
