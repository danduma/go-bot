# Dictation

Clients record continuously until the owner taps stop. They send ordered,
independent four-second mono PCM WAV chunks (16 kHz) through the authenticated
Controller to the Host. The last short chunk is drained on stop. Cancellation
closes the microphone, aborts requests and ignores late text. Audio is kept in
memory, not saved.

`GET/PUT /v1/speech/settings` selects the service. The default is the device
recogniser. Web and phone keep that option, including restarting recognition
when the device ends at a pause. Electron needs a Host service because it has
no device recognition backend.

- **Local:** a whisper.cpp server on the computer running the Host, using its
  `/inference` multipart endpoint. Set its full URL in Speech settings. The
  default is `http://host.docker.internal:8178/inference`, because each Host is
  a container and its loopback is not the computer's. On Linux, start the server
  on an address containers can reach, such as the Docker bridge address, because
  one listening on `127.0.0.1` is not reachable from a container. Loopback URLs
  also work when the server runs beside the Host process. The server owns its
  model installation.
- **Outside:** OpenAI's transcription endpoint with `gpt-4o-mini-transcribe`.
  The owner must select it and supply a key in Speech settings. The key is
  stored only in the Host's `speech.json`, never returned to clients. Text
  deltas are flushed as newline-delimited JSON through the Host.

Both use `speech.Provider`, with language and hint-word inputs. Clients retain
the device recogniser as a selectable fallback if a Host service is unavailable.
Selecting local never routes to an outside service. No service or model has
been chosen by an accuracy benchmark: the planned 30–50 recordings and service
keys are not available. These adapters enable that later comparison; their
presence is not a claim that one needs fewer corrections.

Targeted checks:

```
GOTOOLCHAIN=go1.26.12 GOFLAGS=-p=4 go test -race ./internal/speech/...
node --experimental-strip-types --test frontend/tests/voiceStream.test.ts
node frontend/tests/voiceJourney.cjs
node --test desktop/tests/voice-permission.test.cjs
```

The journey uses the production settings component, speech HTTP handler and
real files in an automatically removed temporary directory. It never opens a
microphone or invokes a provider. Set `CHROME_PATH` if Playwright's own browser
is unavailable. Provider tests inspect multipart requests and parse text
responses in memory without sending audio.
