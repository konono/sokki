"""Fake worker for pyworker tests: echoes the WAV sample count, or fails on demand."""
import base64, io, json, sys, wave

mode = sys.argv[1] if len(sys.argv) > 1 else ""
if mode == "startup_error":
    print(json.dumps({"kind": "startup_error", "error": "boom"}), flush=True)
    sys.exit(1)
print(json.dumps({"kind": "ready"}), flush=True)
for line in sys.stdin:
    req = json.loads(line)
    with wave.open(io.BytesIO(base64.b64decode(req["wav_base64"])), "rb") as w:
        n = w.getnframes()
    if mode == "error_on_2" and req["id"] == 2:
        print(json.dumps({"id": req["id"], "error": "bad audio"}), flush=True)
    else:
        print(json.dumps({"id": req["id"], "text": f"samples={n}"}), flush=True)
