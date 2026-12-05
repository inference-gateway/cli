# Speech-to-Text

The CLI can turn speech into text in two places:

- **Chat mode** - the [`/voice`](shortcuts-guide.md#voice-shortcut) shortcut records your microphone,
  transcribes it, and drops the text into the input field.
- **Channels mode** - inbound **Telegram voice messages** are transcribed to text before the agent
  sees them, so you can talk to the agent from your phone.

Both send the audio to the gateway's transcription API (`POST /v1/audio/transcriptions`), the same
route the [Transcribe tool](tools-reference.md#transcribe-tool) uses. The gateway is the one place that
runs a transcription engine: with the default model `local/whisper-tiny` it runs its built-in
whisper.cpp engine and downloads the model on first use, and any `provider/model` that accepts audio
(for example `groq/whisper-large-v3`) works too. The feature is **disabled by default**.

## Enabling

Add a `speech_to_text` section to `.infer/config.yaml` (or `~/.infer/config.yaml`):

```yaml
speech_to_text:
  enabled: true              # feature flag (default: false)
  max_recording_seconds: 30  # /voice hard recording cap
  silence_timeout: 2         # stop /voice this many seconds after you go quiet (0 = record full cap)
  input_device: ''           # microphone device. Empty = platform default
  retain_recordings: 0       # keep the last N inbound Telegram voice/audio files (0 = keep none)
  recordings_dir: ''         # where retained recordings live. Empty = <media root>/voice

transcribe:
  model: local/whisper-tiny  # the gateway model both flows transcribe with
```

Every field can also be set via environment variables, e.g.
`INFER_SPEECH_TO_TEXT_ENABLED=true`, `INFER_TRANSCRIBE_MODEL=groq/whisper-large-v3`.

## The gateway side

When the CLI starts the gateway itself (`gateway.run: true`, the default), `speech_to_text.enabled`
makes it start the gateway with `TRANSCRIPTIONS_ENABLED=true`, and restarts a gateway that is
already running without it. When you run your own gateway (`gateway.run: false`), set
`TRANSCRIPTIONS_ENABLED=true` on it yourself. The first transcription with a `local/` model waits
while the gateway downloads its engine, up to a few minutes.

## Microphone capture

`/voice` captures 16 kHz mono audio with `ffmpeg` (`arecord` or `sox` also work on Linux). When
`ffmpeg` is not on `PATH`, the CLI installs the prebuilt one from
[inference-gateway/binaries](https://github.com/inference-gateway/binaries) into `~/.infer/bin/tools`,
see [`infer binaries`](commands-reference.md#infer-binaries). Telegram voice notes need no capture
tool and no conversion: the gateway accepts the OGG file as Telegram sends it.

## Using `/voice` in chat

1. Type `/voice` and press Enter - recording starts immediately.
2. Speak. Recording stops automatically about `silence_timeout` seconds after you
   go quiet (or at the `max_recording_seconds` cap, or `/voice 8` per-call), and the
   transcription lands in the input field. Set `silence_timeout: 0` to always record
   the full cap instead.
3. Review/edit the text and press Enter to send.

`/voice` only appears when `speech_to_text.enabled` is `true`.

## Telegram voice messages

When `speech_to_text.enabled` is set and you run `infer daemon`, voice notes sent to your
Telegram bot are downloaded, transcribed by the gateway, and forwarded to the agent as text.
When speech-to-text is disabled, voice messages are ignored. See
[Channels](channels.md) for channel setup.

By default the downloaded audio is transcribed and then deleted. To keep the original files, set
`retain_recordings` to the number of recent recordings to keep (e.g. `10`). Retained files are written
to `recordings_dir` (default `voice/` under the [media root](directory-structure.md#media-directories)) with their original extension,
and the oldest are pruned automatically once the cap is exceeded. `retain_recordings: 0` (the default) keeps nothing.

## Troubleshooting

- **"no microphone recorder found"** - install ffmpeg (`brew install ffmpeg`, `apt install ffmpeg`)
  or let `infer binaries install ffmpeg` fetch the prebuilt one.
- **No audio captured on macOS** - grant microphone permission to your terminal, and list devices
  with `ffmpeg -f avfoundation -list_devices true -i ""`, then set `input_device` to the index.
- **"the gateway was not ready to transcribe"** - the gateway is still downloading its local engine.
  Try again in a moment, or check the gateway logs.
- **404 from the gateway** - the gateway runs without `TRANSCRIPTIONS_ENABLED=true`. Restart it with
  that variable, or let the CLI run the gateway for you.
- **Wrong language or low accuracy** - pick a larger or language-specific model with
  `transcribe.model`.
