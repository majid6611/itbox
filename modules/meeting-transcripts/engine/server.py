"""Speech to text for one person's audio.

POST /transcribe with one stream as JSON lines ({"timestamp", "payload"}: an
Opus packet and its 48 kHz RTP time) answers {"segments": [{start, end, text}]}
with times in seconds from the first packet. The model sits in the image; this
service never calls out. Another engine only has to keep this request and reply.
"""

import base64
import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import av
import numpy as np

MODEL = "small.en"
RATE = 16000
LIMIT = RATE * 4 * 3600  # one person's stream, four hours


def decode_stream(packets):
    """16 kHz mono audio with silence wherever nothing was sent."""
    decoder = av.CodecContext.create("libopus", "r")
    decoder.sample_rate, decoder.layout = 48000, "stereo"
    resampler = av.AudioResampler(format="flt", layout="mono", rate=RATE)
    pieces, base = [], None
    for packet in packets:
        try:
            stamp = int(packet["timestamp"])
            frames = decoder.decode(av.Packet(base64.b64decode(packet["payload"], validate=True)))
        except (KeyError, ValueError, av.error.FFmpegError):
            continue
        if base is None:
            base = stamp
        # Signed distance from the first packet: the counter wraps at 2^32.
        at = ((stamp - base + 2**31) % 2**32 - 2**31) // 3
        for frame in frames:
            frame.pts = None
            for out in resampler.resample(frame):
                samples = out.to_ndarray()[0]
                if 0 <= at < LIMIT:
                    pieces.append((at, samples))
                at += len(samples)
    pcm = np.zeros(max((a + len(s) for a, s in pieces), default=0), np.float32)
    for at, samples in pieces:
        pcm[at:at + len(samples)] = samples
    return pcm


class Handler(BaseHTTPRequestHandler):
    model = None
    one_at_a_time = threading.Lock()

    def do_GET(self):
        self.reply(200 if self.path == "/health" else 404, {})

    def do_POST(self):
        if self.path != "/transcribe":
            return self.reply(404, {})
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        try:
            packets = [json.loads(line) for line in body.splitlines() if line.strip()]
            with self.one_at_a_time:
                pcm = decode_stream(packets)
                found = []
                if len(pcm):
                    segments, _ = self.model.transcribe(
                        pcm, language="en", vad_filter=True, condition_on_previous_text=False)
                    found = [{"start": round(s.start, 2), "end": round(s.end, 2), "text": s.text.strip()}
                             for s in segments if s.text.strip()]
        except Exception as e:  # the caller keeps the audio and tries again
            print("transcribe failed:", repr(e), flush=True)
            return self.reply(500, {"error": "transcription failed"})
        self.reply(200, {"segments": found})

    def reply(self, status, data):
        raw = json.dumps(data).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def log_message(self, *args):
        pass


if __name__ == "__main__":
    from faster_whisper import WhisperModel

    Handler.model = WhisperModel(MODEL, device="cpu", compute_type="int8",
                                 download_root="/models", local_files_only=True)
    print("engine ready", flush=True)
    ThreadingHTTPServer(("", 8000), Handler).serve_forever()
