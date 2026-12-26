import base64, unittest
import av, numpy as np
import server


def packets(seconds, first_timestamp):
    """Opus packets of a tone, with RTP timestamps as the video bridge sends them."""
    enc = av.CodecContext.create("libopus", "w")
    enc.sample_rate, enc.layout, enc.format = 48000, "mono", "s16"
    tone = (np.sin(np.arange(960) * 2 * np.pi * 440 / 48000) * 10000).astype(np.int16)
    out = []
    for i in range(int(seconds * 50)):
        frame = av.AudioFrame.from_ndarray(tone.reshape(1, -1), format="s16", layout="mono")
        frame.sample_rate, frame.pts = 48000, i * 960
        for p in enc.encode(frame):
            out.append({"timestamp": str((first_timestamp + i * 960) % 2**32),
                        "payload": base64.b64encode(bytes(p)).decode()})
    return out


class DecodeStream(unittest.TestCase):
    def loud(self, pcm, second):
        return np.abs(pcm[int(second * 16000):int((second + 0.5) * 16000)]).mean() > 0.05

    def test_silence_stands_where_nothing_was_sent(self):
        # 1 s of sound, nothing for 2 s (muted), then 1 s more.
        pcm = server.decode_stream(packets(1, 5000) + packets(1, 5000 + 3 * 48000))
        self.assertAlmostEqual(len(pcm) / 16000, 4, delta=0.1)
        self.assertEqual([self.loud(pcm, s) for s in (0.2, 1.7, 3.2)], [True, False, True])

    def test_timestamp_counter_wrapping_round(self):
        pcm = server.decode_stream(packets(1, 2**32 - 24000))
        self.assertAlmostEqual(len(pcm) / 16000, 1, delta=0.1)

    def test_packet_arriving_late_keeps_its_place(self):
        p = packets(1, 5000)
        p[10], p[11] = p[11], p[10]
        self.assertAlmostEqual(len(server.decode_stream(p)) / 16000, 1, delta=0.1)

    def test_nothing_or_rubbish(self):
        self.assertEqual(len(server.decode_stream([])), 0)
        self.assertEqual(len(server.decode_stream([{"timestamp": "1", "payload": "!!"}])), 0)


if __name__ == "__main__":
    unittest.main()
