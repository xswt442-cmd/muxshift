import json
import subprocess
import sys
import tempfile
import unittest
import wave
from pathlib import Path

import numpy as np

import frame_hash


HERE = Path(__file__).resolve().parent
MATCH = HERE / "match.py"
FRAME_HASH = HERE / "frame_hash.py"
RATE = 16000


def write_mono_wav(path, samples):
    pcm = (np.clip(samples, -1.0, 1.0) * 32767.0).astype("<i2")
    with wave.open(str(path), "wb") as handle:
        handle.setnchannels(1)
        handle.setsampwidth(2)
        handle.setframerate(RATE)
        handle.writeframes(pcm.tobytes())


def run_script(script, *arguments):
    return subprocess.run(
        [sys.executable, str(script), *map(str, arguments)],
        capture_output=True,
        text=True,
        check=False,
    )


def parse_last_json(stdout):
    return json.loads(stdout.strip().splitlines()[-1])


class MatchScriptTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temp_dir = tempfile.TemporaryDirectory()
        root = Path(cls.temp_dir.name)
        cls.a = root / "a.wav"
        cls.b = root / "b.wav"
        cls.same = root / "same.wav"
        cls.short_pair = root / "short-pair.wav"

        rng = np.random.default_rng(20261206)
        seconds = 31.5
        controls = int(seconds * 5)
        envelope = rng.uniform(0.03, 1.0, controls)
        envelope = np.interp(
            np.linspace(0.0, controls - 1, int(seconds * RATE)),
            np.arange(controls),
            envelope,
        )
        carrier = rng.standard_normal(int(seconds * RATE))
        base = envelope * carrier * 0.12

        window = 30 * RATE
        shift = int(1.5 * RATE)
        write_mono_wav(cls.a, base[shift:shift + window])
        write_mono_wav(cls.b, base[:window])
        write_mono_wav(cls.same, base[shift:shift + window])

        short_seconds = 4
        short_controls = short_seconds * 10
        short_envelope = rng.uniform(0.03, 1.0, short_controls)
        short_envelope = np.repeat(short_envelope, RATE // 10)
        short_carrier = rng.standard_normal(short_seconds * RATE)
        write_mono_wav(cls.short_pair, short_envelope * short_carrier * 0.12)

    @classmethod
    def tearDownClass(cls):
        cls.temp_dir.cleanup()

    def test_default_window_estimates_exact_offsets(self):
        cases = (
            ("same recording", self.a, self.same, 0.0),
            ("one and a half second offset", self.a, self.b, 1.5),
        )
        for label, a, b, expected in cases:
            with self.subTest(label):
                result = run_script(MATCH, "--a", a, "--b", b)
                self.assertEqual(result.returncode, 0, result.stderr)
                report = parse_last_json(result.stdout)
                self.assertTrue(report["accepted"])
                self.assertEqual(report["offset_s"], expected)
                self.assertEqual(report["max_lag_s"], 90.0)
                self.assertEqual(report["hop_s"], 0.01)

    def test_short_input_reports_json_refusal_without_traceback(self):
        result = run_script(
            MATCH,
            "--a",
            self.a,
            "--b",
            self.b,
            "--decimate",
            1_000_000,
        )
        self.assertEqual(result.returncode, 1)
        self.assertNotIn("Traceback", result.stderr)
        self.assertIn("both inputs must contain at least 20 ms of audio", result.stderr)
        report = parse_last_json(result.stdout)
        self.assertFalse(report["accepted"])
        self.assertIn("at least 20 ms", report["reason"])

    def test_peak_exclusion_uses_media_time_across_decimation(self):
        for decimate in (1, 10):
            with self.subTest(decimate=decimate):
                result = run_script(
                    MATCH,
                    "--a",
                    self.short_pair,
                    "--b",
                    self.short_pair,
                    "--decimate",
                    decimate,
                )
                self.assertEqual(result.returncode, 0, result.stderr)
                report = parse_last_json(result.stdout)
                self.assertTrue(report["accepted"])
                self.assertEqual(report["offset_s"], 0.0)

    def test_rejects_negative_max_lag(self):
        result = run_script(
            MATCH,
            "--a",
            "missing-a.wav",
            "--b",
            "missing-b.wav",
            "--max-lag",
            -1,
        )
        self.assertEqual(result.returncode, 2)
        self.assertNotIn("Traceback", result.stderr)
        self.assertIn("--max-lag must be a finite non-negative number", result.stderr)


class FrameHashTests(unittest.TestCase):
    def fingerprints(self, count, seed):
        values = np.random.default_rng(seed).standard_normal((count, frame_hash.SIZE ** 2))
        values -= values.mean(axis=1, keepdims=True)
        norms = np.sqrt(np.sum(values * values, axis=1, keepdims=True))
        return values / norms

    def best_lag(self, a, b, radius):
        scored = []
        for lag in range(-radius, radius + 1):
            correlation, overlap = frame_hash.mean_correlation(a, b, lag)
            if correlation is not None:
                scored.append((correlation, lag, overlap))
        return max(scored)

    def test_positive_and_negative_lags_align_short_and_long_sequences(self):
        for count, shift in ((20, 3), (100, 7)):
            with self.subTest(frames=count):
                base = self.fingerprints(count, 1000 + count)
                filler = self.fingerprints(shift, 2000 + count)

                positive_a = base
                positive_b = np.vstack((filler, base))
                score, lag, overlap = self.best_lag(positive_a, positive_b, shift + 5)
                self.assertGreater(score, 0.999)
                self.assertEqual((lag, overlap), (shift, count))

                negative_a = np.vstack((filler, base))
                negative_b = base
                score, lag, overlap = self.best_lag(negative_a, negative_b, shift + 5)
                self.assertGreater(score, 0.999)
                self.assertEqual((lag, overlap), (-shift, count))

    def test_frames_outside_overlap_do_not_wrap_to_negative_indices(self):
        a = self.fingerprints(20, 11)
        b = self.fingerprints(20, 12)
        self.assertEqual(frame_hash.mean_correlation(a, b, len(b)), (None, 0))
        self.assertEqual(frame_hash.mean_correlation(a, b, -len(a)), (None, 0))

    def test_rejects_non_positive_fps(self):
        for fps in (0, -1):
            with self.subTest(fps=fps):
                result = run_script(
                    FRAME_HASH,
                    "--a",
                    "missing-a.mp4",
                    "--b",
                    "missing-b.mp4",
                    "--fps",
                    fps,
                )
                self.assertEqual(result.returncode, 2)
                self.assertNotIn("Traceback", result.stderr)
                self.assertIn("--fps must be a finite positive number", result.stderr)

    def test_rejects_negative_max_lag(self):
        result = run_script(
            FRAME_HASH,
            "--a",
            "missing-a.mp4",
            "--b",
            "missing-b.mp4",
            "--max-lag",
            -1,
        )
        self.assertEqual(result.returncode, 2)
        self.assertNotIn("Traceback", result.stderr)
        self.assertIn("--max-lag must be a finite non-negative number", result.stderr)


if __name__ == "__main__":
    unittest.main()
