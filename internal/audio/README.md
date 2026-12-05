# audio

**What** - the audio capability: recording microphone speech to a WAV, and reading the length of a WAV.
**Why** - recording runs ffmpeg (or arecord/sox) with its own device and silence handling, none of which belong in the agent loop.
**How** - the container wires the recorder into the voice shortcut, which hands the WAV to the agent's
transcription service, and `TextToSpeech` reports the length of the WAV the gateway returned.

## How it plugs in

- `speech_to_text` enables the voice shortcut and the transcription of Telegram voice messages. Both
  transcribe through the gateway's transcription API with `transcribe.model`.
- Speech synthesis is not here: `TextToSpeech` goes through the agent's speech service to the gateway.
- Music, sound effects and video are not here: those tools call the gateway through the agent's media ports.

## Related

- [Speech-to-Text](../../docs/speech-to-text.md)
- [Text-to-Speech](../../docs/text-to-speech.md)
