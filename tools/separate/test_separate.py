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
        time = np.arange(rate, dtype=np.float32) / rate
        mix = self.root / "mix.wav"
        vocal = self.root / "vocal.wav"
        non_vocal = self.root / "non_vocal.wav"
        expect_vocal = self.root / "expect-vocal.wav"
        expect_non_vocal = self.root / "expect-non-vocal.wav"

        write_wav(mix, 0.4 * np.sin(2 * np.pi * 220 * time[:rate // 2]), sample_rate=rate)
        write_wav(vocal, 0.3 * np.sin(2 * np.pi * 220 * time[:rate // 4]), sample_rate=rate)
        write_wav(non_vocal, 0.2 * np.sin(2 * np.pi * 330 * time[:rate // 10]), sample_rate=rate)
        write_wav(expect_vocal, 0.1 * np.sin(2 * np.pi * 220 * time[:rate // 16]), sample_rate=rate)
        write_wav(expect_non_vocal, 0.1 * np.sin(2 * np.pi * 330 * time[:rate]), sample_rate=rate)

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
        self.assertIn("vocal vs expected", result.stdout)
        self.assertIn("non-vocal vs expected", result.stdout)


if __name__ == "__main__":
    unittest.main()
