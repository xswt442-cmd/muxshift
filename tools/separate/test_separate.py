import subprocess
import sys
import tempfile
import unittest
import wave
from pathlib import Path

import numpy as np

import separate


HERE = Path(__file__).resolve().parent
COMPARE = HERE / "compare.py"


class ShapeContractSession:
    def __init__(self):
        self.calls = 0
        self.input_shapes = []

    def run(self, output_names, feeds):
        self.calls += 1
        batch = feeds["input"]
        self.input_shapes.append(batch.shape)
        return [batch.copy()]


def write_wav(path, samples, sample_width=2, sample_rate=8000):
    channels = 1
    if sample_width == 2:
        payload = (np.clip(samples, -1.0, 1.0) * 32767.0).astype("<i2").tobytes()
    else:
        payload = bytes(len(samples) * channels * sample_width)
    with wave.open(str(path), "wb") as handle:
        handle.setnchannels(channels)
        handle.setsampwidth(sample_width)
        handle.setframerate(sample_rate)
        handle.writeframes(payload)


def run_compare(*arguments):
    return subprocess.run(
        [sys.executable, str(COMPARE), *map(str, arguments)],
        capture_output=True,
        text=True,
        check=False,
    )


class SeparationChunkTests(unittest.TestCase):
    def test_supported_overlaps_use_matching_chunks_and_output_shape(self):
        mix = np.random.default_rng(20261206).standard_normal((2, 9001)).astype(np.float32)
        expected_chunks = {
            0.0: 1,
            0.25: 2,
            0.3: 2,
            0.5: 2,
        }

        for overlap, expected in expected_chunks.items():
            with self.subTest(overlap=overlap):
                session = ShapeContractSession()
                stem, chunk_times, chunks = separate.separate(session, mix, overlap)

                self.assertEqual(stem.shape, mix.shape)
                self.assertTrue(np.all(np.isfinite(stem)))
                self.assertEqual(chunks, expected)
                self.assertEqual(session.calls, expected)
                self.assertEqual(len(chunk_times), expected)
                self.assertEqual(
                    session.input_shapes,
                    [(1, 4, separate.DIM_F, separate.DIM_T)] * expected,
                )

    def test_overlap_of_one_is_rejected_before_chunking(self):
        session = ShapeContractSession()
        mix = np.zeros((2, 64), dtype=np.float32)
        with self.assertRaisesRegex(ValueError, r"overlap must be in \[0\.0, 1\.0\)"):
            separate.separate(session, mix, 1.0)
        self.assertEqual(session.calls, 0)

    def test_tiny_positive_overlap_uses_rectangular_chunk_boundaries(self):
        session = ShapeContractSession()
        mix = np.full((2, separate.CHUNK + 128), 0.5, dtype=np.float32)
        stem, _, _ = separate.separate(session, mix, 0.5 / separate.CHUNK)

        self.assertGreaterEqual(float(np.min(stem)), 0.45)

    def test_near_total_overlap_keeps_a_practical_step(self):
        self.assertEqual(separate.chunk_step(0.999999), separate.MIN_STEP)


class CompareContractTests(unittest.TestCase):
    def setUp(self):
        self.temp_dir = tempfile.TemporaryDirectory()
        self.root = Path(self.temp_dir.name)

    def tearDown(self):
        self.temp_dir.cleanup()

    def test_rejects_unsupported_sample_widths(self):
        mix = self.root / "mix.wav"
        vocal = self.root / "vocal.wav"
        non_vocal = self.root / "non_vocal.wav"
        write_wav(vocal, np.zeros(80, dtype=np.float32))
        write_wav(non_vocal, np.zeros(80, dtype=np.float32))

        for width, bits in ((1, 8), (3, 24)):
            with self.subTest(bits=bits):
                write_wav(mix, np.zeros(80, dtype=np.float32), sample_width=width)
                result = run_compare(
                    "--mix",
                    mix,
                    "--vocal",
                    vocal,
                    "--non-vocal",
                    non_vocal,
                )
                self.assertEqual(result.returncode, 1)
                self.assertNotIn("Traceback", result.stderr)
                self.assertIn(f"only 16-bit PCM is supported, got {bits} bit", result.stderr)

    def test_different_lengths_are_compared_on_their_shared_length(self):
        rate = 8000
        rng = np.random.default_rng(15)
        mix_samples = rng.normal(0, 0.2, rate // 2).astype(np.float32)
        vocal_samples = rng.normal(0, 0.2, rate // 4).astype(np.float32)
        non_vocal_samples = rng.normal(0, 0.2, rate // 10).astype(np.float32)
        expected_vocal_samples = rng.normal(0, 0.2, rate // 16).astype(np.float32)
        expected_non_vocal_samples = rng.normal(0, 0.2, rate).astype(np.float32)
        mix = self.root / "mix.wav"
        vocal = self.root / "vocal.wav"
        non_vocal = self.root / "non_vocal.wav"
        expect_vocal = self.root / "expect-vocal.wav"
        expect_non_vocal = self.root / "expect-non-vocal.wav"

        write_wav(mix, mix_samples, sample_rate=rate)
        write_wav(vocal, vocal_samples, sample_rate=rate)
        write_wav(non_vocal, non_vocal_samples, sample_rate=rate)
        write_wav(expect_vocal, expected_vocal_samples, sample_rate=rate)
        write_wav(expect_non_vocal, expected_non_vocal_samples, sample_rate=rate)

        result = run_compare(
            "--mix",
            mix,
            "--vocal",
            vocal,
            "--non-vocal",
            non_vocal,
            "--expect-vocal",
            expect_vocal,
            "--expect-non-vocal",
            expect_non_vocal,
        )

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("Traceback", result.stderr)
        self.assertIn(f"rate {rate} mix 0.10s", result.stdout)
        quantize = lambda values: (np.clip(values, -1.0, 1.0) * 32767.0).astype("<i2").astype(np.float32) / 32768.0
        mix_pcm = quantize(mix_samples)[:rate // 10]
        vocal_pcm = quantize(vocal_samples)[:rate // 10]
        non_vocal_pcm = quantize(non_vocal_samples)[:rate // 10]
        expected_vocal_pcm = quantize(expected_vocal_samples)[:rate // 16]
        expected_non_vocal_pcm = quantize(expected_non_vocal_samples)[:rate // 10]
        correlations = (
            ("vocal vs mix", vocal_pcm, mix_pcm),
            ("non-vocal vs mix", non_vocal_pcm, mix_pcm),
            ("vocal vs non-vocal", vocal_pcm, non_vocal_pcm),
            ("vocal vs expected", vocal_pcm, expected_vocal_pcm),
            ("non-vocal vs expected", non_vocal_pcm, expected_non_vocal_pcm),
        )
        for heading, left, right in correlations:
            length = min(len(left), len(right))
            left, right = left[:length], right[:length]
            expected = float(np.corrcoef(left, right)[0, 1])
            line = next(line for line in result.stdout.splitlines() if line.startswith(heading))
            self.assertEqual(float(line.rsplit(" ", 1)[-1]), round(expected, 3))
        reconstruction = np.sqrt(np.mean((vocal_pcm + non_vocal_pcm - mix_pcm) ** 2))
        self.assertIn(f"vocal + non-vocal - mix rms {reconstruction:.5f}", result.stdout)


if __name__ == "__main__":
    unittest.main()
