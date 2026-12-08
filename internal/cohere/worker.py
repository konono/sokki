"""Local Cohere Transcribe 2 worker. Started only by the explicit cohere backend.

Protocol: see internal/pyworker (one JSON object per line on stdin/stdout).
argv: MODEL_DIR LANGUAGE
"""
import base64
import contextlib
import io
import json
import sys
import wave
from pathlib import Path

import numpy as np


def emit(value):
    sys.stdout.write(json.dumps(value, ensure_ascii=False) + "\n")
    sys.stdout.flush()


def decode_wav(encoded):
    raw = base64.b64decode(encoded, validate=True)
    with wave.open(io.BytesIO(raw), "rb") as wav:
        if (wav.getnchannels(), wav.getsampwidth(), wav.getframerate()) != (1, 2, 16000):
            raise ValueError("expected 16-kHz mono s16le WAV")
        pcm = wav.readframes(wav.getnframes())
    return np.frombuffer(pcm, dtype="<i2").astype(np.float32) / 32768.0


class Recognizer:
    def __init__(self, model_dir, language):
        import torch
        from transformers import AutoModelForSpeechSeq2Seq, AutoProcessor

        self.torch = torch
        self.language = language
        self.device = "mps" if torch.backends.mps.is_available() else "cpu"
        dtype = torch.bfloat16 if self.device == "mps" else torch.float32
        self.processor = AutoProcessor.from_pretrained(model_dir, local_files_only=True)
        self.model = AutoModelForSpeechSeq2Seq.from_pretrained(
            model_dir, local_files_only=True, dtype=dtype).to(self.device).eval()

    def transcribe(self, pcm):
        with self.torch.inference_mode():
            inputs = self.processor.apply_transcription_request(pcm, language=self.language)
            inputs = inputs.to(self.model.device, dtype=self.model.dtype)
            outputs = self.model.generate(**inputs)
            text = self.processor.decode(
                outputs, skip_special_tokens=True,
                audio_chunk_index=inputs.get("audio_chunk_index"))[0]
        return text.strip()


def main():
    model_dir, language = Path(sys.argv[1]), sys.argv[2]
    if not model_dir.is_absolute() or not model_dir.is_dir() or not (model_dir / "config.json").is_file():
        raise ValueError("Cohere model must be a complete local directory")
    with contextlib.redirect_stdout(sys.stderr):
        recognizer = Recognizer(str(model_dir), language)
        recognizer.transcribe(np.zeros(16000, dtype=np.float32))
    emit({"kind": "ready"})
    expected = 1
    for line in sys.stdin:
        request = None
        try:
            request = json.loads(line)
            sequence = request["id"]
            if sequence != expected:
                raise ValueError("request sequence mismatch")
            pcm = decode_wav(request["wav_base64"])
            with contextlib.redirect_stdout(sys.stderr):
                text = recognizer.transcribe(pcm)
            emit({"id": sequence, "text": text})
            expected += 1
        except Exception as exc:
            emit({"id": request.get("id") if isinstance(request, dict) else None,
                  "error": f"{type(exc).__name__}: {exc}"})
            expected += 1


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        emit({"kind": "startup_error", "error": f"{type(exc).__name__}: {exc}"})
        raise
