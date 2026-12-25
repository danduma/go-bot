# Keep successful and leased CLI versions across updates

**Date:** 2026-12-25
**Context:** CLI3 automatic installs, retention and post-switch model discovery.
**Symptom:** A late v1 success replaced successful v2 after v3 was installed; v4 then
pruned v2 and rollback chose v1. A second installer on the same store also deleted
an executable leased by the first. The Host supplied no update callback, so account
models were not reloaded or announced after switching.
**Root Cause:** Completion compared success only with the current release, and lease
counts belonged to one installer. Installation events had no Host consumer.
**Fix:** Compare successful release versions, allowing a deliberately selected rollback
to prove itself. Shared kernel file locks cover executable leases across Hosts; a short
selection lock makes taking a lease atomic with pruning. Empty lock files live in
leases/, keeping staging disposable as required by the existing install test. The Host reloads account
catalogues before/after switches, keeps good lists on errors, and emits model changes
through its existing HTTP stream. Claude's driver is unchanged.
**Verification:** The late-completion and second-installer tests failed against the
isolated baseline before their fixes, then passed. A child-process test checks retention
and lease release when the child is killed. Catalogue protocol tests cover pagination,
ACP configuration and authenticated OpenCode reads; account and Host tests check
added/removed lists and last-good retention. Final commands and results are reported
with the work. Tests use an archived checkout plus this item's files, excluding the
concurrent speech changes.
**Prevention:** Retention must account for successful releases other than current and
previous, and for users of the same store outside one manager. Test those real scopes
rather than adding saved lease tokens or another service.
**Skill/Doc Updates:** Updated docs/agents.md. No general skill change is needed:
no-refusals already calls for the smallest mechanism for a reproduced shared-state
race. No Docker, real accounts, private data, full suites, commits, pushes, versions or
agents were used. The plan's Host-image and real-account checks remain unrun here.
