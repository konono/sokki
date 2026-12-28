"""Local Cohere Transcribe 2 worker. Started only by the explicit cohere backend.

Protocol: see internal/pyworker (one JSON object per line on stdin/stdout).
argv: MODEL_DIR LANGUAGE
"""
import base64
import contextlib
import io
import json
import math
import os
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


# CPU で float32 を使うと、モデル (約 2B パラメータ) だけで約 13 GB のメモリを使う。
# これより少ないメモリの機械では swap で極端に遅くなるため bfloat16 (約 5 GB) にする。
CPU_FLOAT32_MIN_MEMORY = 16 * 2**30


def total_memory():
    try:
        return os.sysconf("SC_PAGE_SIZE") * os.sysconf("SC_PHYS_PAGES")
    except (AttributeError, ValueError, OSError):
        pass
    if sys.platform == "win32":
        import ctypes

        class MemoryStatusEx(ctypes.Structure):
            _fields_ = [("dwLength", ctypes.c_ulong), ("dwMemoryLoad", ctypes.c_ulong),
                        ("ullTotalPhys", ctypes.c_ulonglong), ("ullAvailPhys", ctypes.c_ulonglong),
                        ("ullTotalPageFile", ctypes.c_ulonglong), ("ullAvailPageFile", ctypes.c_ulonglong),
                        ("ullTotalVirtual", ctypes.c_ulonglong), ("ullAvailVirtual", ctypes.c_ulonglong),
                        ("ullAvailExtendedVirtual", ctypes.c_ulonglong)]

        status = MemoryStatusEx()
        status.dwLength = ctypes.sizeof(MemoryStatusEx)
        if ctypes.windll.kernel32.GlobalMemoryStatusEx(ctypes.byref(status)):
            return status.ullTotalPhys
    return None  # 分からなければ float32


# デコーダが同じ語を出し続ける状態 (「まあまあまあ…」) に入ると、既定では
# モデルの上限 512 トークンまで止まらない。音声の長さに見合う数で打ち切る。
# 日本語は 1 文字あたり約 0.6〜0.8 トークン、早口でも 1 秒あたり約 15 文字なので、
# 1 秒あたり 15 トークン (約 20 文字) とする。評価した会議音声では打ち切りは起きなかった。
# 35 秒を超える音声はモデルが内部で区切り、区切りごとに上限が掛かる。
SAMPLE_RATE = 16000
TOKENS_PER_SECOND = 15
TOKEN_MARGIN = 24
MODEL_CHUNK_SECONDS = 35
MODEL_MAX_TOKENS = 512


def token_budget(samples):
    seconds = min(samples / SAMPLE_RATE, MODEL_CHUNK_SECONDS)
    return min(MODEL_MAX_TOKENS, math.ceil(seconds * TOKENS_PER_SECOND) + TOKEN_MARGIN)


def trim_padding(inputs):
    mask = inputs.get("attention_mask")
    features = inputs.get("input_features")
    if (mask is None or features is None or mask.ndim != 2 or mask.shape[0] != 1
            or features.ndim != 3 or features.shape[1] != mask.shape[1]):
        return  # 2 本以上に区切った音声、または (batch, frames, mel) 以外の並び
    valid = int(mask.sum())
    if valid == 0 or not bool(mask[0, :valid].all()):
        return  # 有効な部分が先頭からの連続でない
    if valid < mask.shape[1]:
        inputs["input_features"] = features[:, :valid]
    del inputs["attention_mask"]


def choose_device(torch):
    if torch.backends.mps.is_available():
        return "mps"
    if torch.cuda.is_available():
        return "cuda"
    return "cpu"


def choose_dtype(torch, device):
    if device == "mps":
        return torch.bfloat16
    if device == "cuda":
        return torch.bfloat16 if torch.cuda.is_bf16_supported() else torch.float32
    mem = total_memory()
    if mem is not None and mem < CPU_FLOAT32_MIN_MEMORY:
        return torch.bfloat16
    return torch.float32


class Recognizer:
    def __init__(self, model_dir, language):
        import torch
        from transformers import AutoModelForSpeechSeq2Seq, AutoProcessor

        self.torch = torch
        self.language = language
        self.device = choose_device(torch)
        dtype = choose_dtype(torch, self.device)
        print(f"cohere worker: device={self.device} dtype={dtype}", file=sys.stderr, flush=True)
        self.processor = AutoProcessor.from_pretrained(model_dir, local_files_only=True)
        self.model = AutoModelForSpeechSeq2Seq.from_pretrained(
            model_dir, local_files_only=True, dtype=dtype).to(self.device).eval()
        # 長さの上限は要求ごとの max_new_tokens だけで決める。モデル既定の
        # max_length (512) が残っていると、要求ごとに競合の警告が標準エラーに出て、
        # エラー時に添える標準エラーの末尾が警告で埋まる。
        self.model.generation_config.max_length = None

    def transcribe(self, pcm):
        budget = token_budget(len(pcm))
        with self.torch.inference_mode():
            inputs = self.processor.apply_transcription_request(pcm, language=self.language)
            # processor は 1 本の音声でも末尾のパディングを 0 にした attention_mask を返す。
            # マスクがあるとデコーダが毎トークン cross-attention にマスクを掛け、MPS では
            # 発話あたりの処理時間が約 2 割増える。特徴量を有効な長さに切り詰めてマスクを外す
            # (FLEURS の評価では認識結果は変わらなかった)。GPU との同期を避けるため、デバイスへ送る前に行う。
            trim_padding(inputs)
            inputs = inputs.to(self.model.device, dtype=self.model.dtype)
            outputs = self.model.generate(**inputs, max_new_tokens=budget)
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
