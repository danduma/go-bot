#!/usr/bin/env python3
"""Check this folder against the Open Knowledge Format v0.3 plus this bundle's own conventions.

Run from the repo root: python3 scripts/okf-check.py
Exit code 1 if there are errors (spec violations). Warnings are convention issues.
Spec: https://github.com/open-knowledge-format/open-knowledge-format/blob/main/SPEC.md
"""
import glob, os, re, sys, datetime
try:
    import yaml
except ImportError:
    raise SystemExit("Needs PyYAML: python3 -m pip install --user pyyaml")

SPEC_KEYS = {"type", "title", "description", "resource", "tags", "generated", "verified", "sources",
             "usage_window", "status", "superseded_by", "stale_after", "runtime", "parameters",
             "computation", "executor", "attester", "timestamp"}
ROOT_INDEX_KEYS = {"okf_version", "title", "description", "license"}
STATUS = {"draft", "stable", "deprecated"}
X_STATE = {"idea", "active", "waiting", "done", "dropped"}
DATE_RE = re.compile(r"^\d{4}-\d{2}-\d{2}$")
DT_RE = re.compile(r"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(:\d{2}(\.\d+)?)?(Z|[+-]\d{2}:\d{2})$")
errors, warnings = [], []

class UniqueLoader(yaml.SafeLoader):
    pass
def no_dupes(loader, node, deep=False):
    keys = [loader.construct_object(k, deep=deep) for k, _ in node.value]
    dup = {k for k in keys if keys.count(k) > 1}
    if dup:
        raise yaml.YAMLError(f"duplicate keys: {sorted(dup)}")
    return loader.construct_mapping(node, deep)
UniqueLoader.add_constructor(yaml.resolver.BaseResolver.DEFAULT_MAPPING_TAG, no_dupes)

def ts_ok(v):
    if isinstance(v, datetime.datetime):
        return v.tzinfo is not None
    if isinstance(v, datetime.date):
        return True
    return isinstance(v, str) and bool(DATE_RE.match(v) or DT_RE.match(v))

def in_bundle(f):
    return not any(p.startswith(".") for p in f.split(os.sep))

files = [f for f in glob.glob("**/*.md", recursive=True) if in_bundle(f)]
concepts = 0
for f in sorted(files):
    txt = open(f).read()
    base = os.path.basename(f)
    reserved = base in ("index.md", "log.md")
    has_fm = txt.startswith("---\n")
    fm = {}
    if has_fm:
        m = re.match(r"^---\n(.*?)\n---(\n|$)", txt, re.S)
        if not m:
            errors.append(f"{f}: frontmatter opened with --- but never closed"); continue
        try:
            fm = yaml.load(m.group(1), Loader=UniqueLoader)
        except yaml.YAMLError as e:
            errors.append(f"{f}: frontmatter is not valid YAML ({str(e).splitlines()[0]})"); continue
        if not isinstance(fm, dict):
            errors.append(f"{f}: frontmatter is not a YAML mapping"); continue
    # reserved files
    if reserved:
        if f == "index.md":
            if not has_fm or "okf_version" not in fm:
                warnings.append("index.md: bundle root index SHOULD declare okf_version")
            elif fm.get("okf_version") != "0.3":
                warnings.append(f"index.md: okf_version is {fm.get('okf_version')!r}, expected \"0.3\" (quoted)")
        elif has_fm:
            errors.append(f"{f}: {base} outside the bundle root (and every log.md) must not have frontmatter")
        if base == "log.md":
            for h in re.findall(r"^## (.+)$", txt, re.M):
                if not DATE_RE.match(h.strip()):
                    errors.append(f"{f}: log heading '## {h}' is not YYYY-MM-DD")
        continue
    # concepts
    if not fm.get("type"):
        if f.startswith(("me/", "talks/", "events/", "content/", "people/", "opportunities/", "research/", "projects/", "sources/")):
            warnings.append(f"{f}: no `type`, so it is not an OKF concept (every note in this folder should be one)")
        continue
    concepts += 1
    g = fm.get("generated")
    if g is not None:
        if not isinstance(g, dict) or not g.get("by"):
            errors.append(f"{f}: `generated` needs `by`")
        elif "at" in g and not ts_ok(g["at"]):
            errors.append(f"{f}: generated.at {g['at']!r} is not a date or offset date-time")
    else:
        warnings.append(f"{f}: missing `generated` (who wrote it, when)")
    v = fm.get("verified")
    for ev in ([v] if isinstance(v, dict) else v or []):
        if not isinstance(ev, dict) or not ev.get("by") or not ev.get("at"):
            errors.append(f"{f}: each `verified` event needs `by` and `at`")
        elif not ts_ok(ev["at"]):
            errors.append(f"{f}: verified.at {ev['at']!r} is not a date or offset date-time")
    for s in fm.get("sources") or []:
        if not isinstance(s, dict) or not s.get("resource"):
            errors.append(f"{f}: each `sources` entry needs `resource`")
        elif "last_modified" in s and not ts_ok(s["last_modified"]):
            errors.append(f"{f}: sources.last_modified {s['last_modified']!r} is not a date")
    if "stale_after" in fm and fm["stale_after"] not in (None, "") and not ts_ok(fm["stale_after"]):
        errors.append(f"{f}: stale_after {fm['stale_after']!r} is not a date")
    if "status" in fm and fm["status"] not in STATUS:
        errors.append(f"{f}: status {fm['status']!r} not in {sorted(STATUS)} (use x-state for real-world state)")
    if "x-state" in fm and fm["x-state"] not in X_STATE:
        warnings.append(f"{f}: x-state {fm['x-state']!r} not in {sorted(X_STATE)}")
    if not fm.get("description"):
        warnings.append(f"{f}: missing `description`")
    for k in fm:
        if k not in SPEC_KEYS and not str(k).startswith("x-"):
            warnings.append(f"{f}: custom key `{k}` should be prefixed x-")
# links (all md files in bundle)
for f in files:
    txt = re.sub(r"```.*?```", "", open(f).read(), flags=re.S)
    txt = re.sub(r"`[^`\n]*`", "", txt)
    if re.search(r"\[\[[^\]]+\]\]", txt):
        errors.append(f"{f}: uses [[wikilinks]], which are not links in OKF")
    for t in re.findall(r"(?<!!)\]\(([^)\s]+)\)", txt):
        if re.match(r"^[a-z][a-z0-9+.-]*:", t, re.I) or t.startswith("#"):
            continue
        p = t.split("#")[0]
        p = p[1:] if p.startswith("/") else os.path.normpath(os.path.join(os.path.dirname(f), p))
        if not os.path.exists(p.replace("%20", " ")):
            warnings.append(f"{f}: broken link -> {t}")

for e in errors: print("ERROR  ", e)
for w in warnings: print("warning", w)
print(f"\n{concepts} concepts, {len(errors)} errors, {len(warnings)} warnings")
sys.exit(1 if errors else 0)
