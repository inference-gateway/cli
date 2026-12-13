# Media tools - audio

The four audio tools, each off by default behind its own switch: `TextToSpeech` synthesizes a spoken WAV,
`TextToMusic` composes a loop, `TextToSFX` generates a one-shot effect or ambience and `Transcribe` turns speech back
into timed text. See [Text-to-Speech](../../docs/text-to-speech.md), [Text-to-Music](../../docs/text-to-music.md) and
[Transcribe Tool](../../docs/tools-reference.md#transcribe-tool).

The model is a [tokenless](https://github.com/inference-gateway/tokenless) mock scripted in
[`scenarios.yaml`](scenarios.yaml) that answers the gateway's `POST /v1/audio/speech`, `POST /v1/audio/music` and
`POST /v1/audio/sfx` endpoints with canned clips, so the example runs offline with no API key and no gateway. You need
[Task](https://taskfile.dev) to run it.

## Run it

`task` lists the scenarios. Each one runs `infer headless` against the mock model and keeps only the `"role":"tool"`
line of its JSON output, which names the saved file.

| Task | What happens |
| --- | --- |
| `task speech` | The model calls `TextToSpeech` and the mock's speech endpoint answers a WAV saved as `greeting.wav` |
| `task music` | The model calls `TextToMusic` and the mock's music endpoint answers an MP3 loop saved as `loop.mp3` |
| `task sfx` | The model calls `TextToSFX` and the mock's SFX endpoint answers an MP3 door knock saved as `knock.mp3` |
| `task all` | Runs the three scenarios above |
| `task transcribe` | Starts a local gateway and transcribes `speech.mp3` with `Transcribe`, see [Transcribe](#transcribe) |

Clips land under the media directories on this machine (`tts/`, `music/`, `sfx/`, see
[Directory Structure](../../docs/directory-structure.md)) - the tool result names the exact path.

### What to expect

`task speech`:

```text
{"content":"{\"tool_name\":\"TextToSpeech\", \"success\":true, ... \"path\":\"<media root>/tts/greeting.wav\"}", ...}
```

## Transcribe

The mock has no transcription route, so `task transcribe` runs the real gateway from
[`docker-compose.yml`](docker-compose.yml) with `TRANSCRIPTIONS_ENABLED=true` and its built-in whisper.cpp engine,
`local/whisper-tiny`. It needs Docker and `jq` but no API key. `task down` stops the gateway.
[`speech.mp3`](speech.mp3) is the public-domain JFK sample from
[whisper.cpp](https://github.com/ggml-org/whisper.cpp/tree/master/samples).

```bash
docker compose up -d --wait
export INFER_GATEWAY_RUN=false INFER_GATEWAY_URL=http://localhost:8080 INFER_TRANSCRIBE_ENABLED=true
infer tools execute Transcribe '{"audio":"speech.mp3","words":true,"output_path":"transcript.json"}'
```

The first call waits while the gateway downloads its engine. `transcript.json` holds the language, the duration, the
text, `segments` and, with `words: true`, `words`, all times in seconds. The task prints the first segment and the
first three words (the exact times vary by engine version):

```json
{
  "language": "en",
  "duration": 11,
  "text": "And so my fellow Americans, ask not what your country can do for you, ask what you can do for your country.",
  "segments": [
    {
      "id": 0,
      "start": 0,
      "end": 11,
      "text": "And so my fellow Americans, ask not what your country can do for you, ask what you can do for your country."
    }
  ],
  "words": [
    {
      "word": "And",
      "start": 0.32,
      "end": 0.54
    },
    {
      "word": "so",
      "start": 0.54,
      "end": 1.1
    },
    {
      "word": "my",
      "start": 1.1,
      "end": 1.38
    }
  ]
}
```

## Without Task

The Taskfile only sets the environment. Export it yourself and run `infer` from this directory:

```bash
export INFER_GATEWAY_MOCK=true
export INFER_GATEWAY_MOCK_SCENARIOS="$PWD/scenarios.yaml"
export INFER_AGENT_MODEL=mock/openai/gpt-4o
export INFER_TEXT_TO_SPEECH_ENABLED=true
export INFER_TEXT_TO_MUSIC_ENABLED=true
export INFER_TEXT_TO_SFX_ENABLED=true

infer headless --no-save "say good morning as speech, saved as greeting.wav" | grep '"role":"tool"'
```

## With a real model

Drop `INFER_GATEWAY_MOCK`, `INFER_GATEWAY_MOCK_SCENARIOS` and `INFER_AGENT_MODEL` to talk to a real gateway. The
three switches stay. The gateway needs its Audio API (`AUDIO_ENABLED=true`, set for you while any switch above is on)
and the API key of the provider behind each model - the CLI holds no provider key, the gateway does:

| Tool | Default model | Provider key the gateway needs |
| --- | --- | --- |
| `TextToSpeech` (`text_to_speech.model`) | `local/qwen3-tts` | none - the gateway's built-in engine, it fetches its weights itself |
| `TextToMusic` (`text_to_music.model`) | `elevenlabs/music_v2_5` | an ElevenLabs API key |
| `TextToSFX` (`text_to_sfx.model`) | `elevenlabs/eleven_text_to_sound_v2` | an ElevenLabs API key |
| `Transcribe` (`transcribe.model`) | `local/whisper-tiny` | none - the built-in whisper.cpp engine, behind `TRANSCRIPTIONS_ENABLED=true` |

Swap a model with `INFER_TEXT_TO_SPEECH_MODEL`, `INFER_TEXT_TO_MUSIC_MODEL`, `INFER_TEXT_TO_SFX_MODEL` or
`INFER_TRANSCRIBE_MODEL` - any `provider/model` the gateway serves. The CLI sets `TRANSCRIPTIONS_ENABLED=true` on a
gateway it runs while `INFER_TRANSCRIBE_ENABLED=true`. See the [Text-to-Speech](../../docs/text-to-speech.md) and
[Text-to-Music](../../docs/text-to-music.md) docs for the gateway-side details.

Video and avatars live in the sibling example, [media-video](../media-video/).
