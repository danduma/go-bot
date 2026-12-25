# Recalculate WebView timers when opening a view

**Date:** 2026-12-25
**Context:** APP0 Android native app view.
**Symptom:** After all retained views were paused, another unpaused view of the same app never ran its JavaScript timer.
**Root Cause:** `AppPage` registered new views without recalculating shared timers. The default `isPaused = false` did not trigger the setter's calculation.
**Fix:** Call the existing `setTimers(webView)` immediately after adding the new page to `open`.
**Verification:** The real Android release trial's `newViewAfterPause` scenario timed out before the fix and passed afterwards. Focused `replies` and `crash` scenarios also passed; the runner built the release APK and ran the app-view Android unit tests.
**Prevention:** Exercise creation as well as pause, resume and close when testing shared timer state. Keep the old view alive and reuse its app/profile: a different app's new profile did not reproduce this failure.
**Skill/Doc Updates:** No general skill change was needed; the Android regression records this profile-specific lifecycle sequence.
