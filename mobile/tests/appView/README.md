# Trying the app view

These pages stand for apps. They run in the real web view and say what they found.

- `pages/works` uses what an ordinary app needs: modules, a worker, storage, WebAssembly, ranges.
- `pages/hostile` tries what an app written to do harm would.
- `pages/driven` runs what a test sends it.

| System | Command, from the repository | What it uses |
| --- | --- | --- |
| Apple | `node --test mobile/tests/iosAppView.test.cjs` | The Mac's WebKit. One minute. Also part of `npm test` |
| Android | `node mobile/tests/appView/android.cjs` | A trial app (`trial/`) and an emulator of its own. Ten minutes and 3 GB of disk |

The Android run needs Android Studio, the command-line tools and the system image
`system-images;android-35;google_apis;arm64-v8a`. It uses only `emulator-5580`, never a connected phone, and
removes the build and the emulator at the end. With `--keep` they stay for the next run, and
`--only messages,crash` runs some of the scenarios.

Both runs expect the known holes to be there and nothing else. If one of them closes, for example with a new WebView, the
run fails, so that [the plan](../../../docs/kami-apps-plan.md#what-the-trial-found) gets corrected.
