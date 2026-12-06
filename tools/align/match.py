"""Estimate the time offset between two recordings from their content.

The estimate comes only from the audio envelope of both files: no network
arrival time, player position or wall clock is used. The result is a proposal,
not an automatic change of playback state; a caller decides what to do with an
accepted offset.
"""

import argparse
import json
import math
import sys
import time
import wave

import numpy as np

RATE = 16000
HOP = 160  # 10 ms
PEAK_EXCLUSION_SECONDS = 0.5


def read_mono(path, rate=RATE):
    with wave.open(path, "rb") as handle:
        channels = handle.getnchannels()
        width = handle.getsampwidth()
        source = handle.getframerate()
        frames = handle.readframes(handle.getnframes())
    if width != 2:
        raise SystemExit(f"{path}: only 16-bit PCM is supported, got {width * 8} bit")
    data = np.frombuffer(frames, dtype="<i2").astype(np.float64) / 32768.0
    if channels > 1:
        data = data.reshape(-1, channels).mean(axis=1)
    if source != rate:
        count = int(len(data) * rate / source)
        data = np.interp(np.arange(count) * source / rate, np.arange(len(data)), data)
    return data


def envelope(samples, hop=HOP):
    """Log energy per hop, which survives level and codec differences."""
    frames = len(samples) // hop
    if frames == 0:
        return np.zeros(1)
    trimmed = samples[: frames * hop].reshape(frames, hop)
    energy = np.sqrt(np.mean(trimmed * trimmed, axis=1) + 1e-12)
    return np.log1p(energy * 20.0)


def normalise(values):
    values = values - values.mean()
    scale = values.std()
    return values / scale if scale > 0 else values


def correlate(a, b, max_lag, exclusion_frames):
    """Return (lag, peak, runner_up, has_runner); positive lag means b is later."""
    if max_lag < 0:
        raise ValueError("max_lag must be non-negative")
    if exclusion_frames < 0:
        raise ValueError("exclusion_frames must be non-negative")
    a = normalise(a)
    b = normalise(b)
    size = 1 << int(np.ceil(np.log2(2 * max(len(a), len(b)) - 1)))
    spectrum = np.fft.rfft(a, size) * np.conj(np.fft.rfft(b, size))
    correlation = np.fft.irfft(spectrum, size)
    all_lags = np.arange(-max_lag, max_lag + 1)
    # Positive shifts consume a, while negative shifts consume b.
    valid = (
        ((all_lags >= 0) & (all_lags < len(a)))
        | ((all_lags < 0) & (all_lags >= 1 - len(b)))
    )
    lags = all_lags[valid]
    correlation = correlation[lags]
    scores = correlation / min(len(a), len(b))
    order = np.argsort(scores)[::-1]
    peak = int(order[0])
    runner = 0.0
    has_runner = False
    for index in order[1:]:
        if abs(lags[index] - lags[peak]) > exclusion_frames:
            runner = float(scores[index])
            has_runner = True
            break
    return int(lags[peak]), float(scores[peak]), runner, has_runner


def write_report(args, started, offset, peak, runner, confidence, accepted, reason):
    print(
        json.dumps(
            {
                "a": args.a,
                "b": args.b,
                "offset_s": offset,
                "peak": peak,
                "runner_up": runner,
                "confidence": confidence,
                "accepted": accepted,
                "reason": reason,
                "max_lag_s": args.max_lag,
                "hop_s": args.hop / RATE * args.decimate,
                "elapsed_s": round(time.perf_counter() - started, 3),
            }
        )
    )


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--a", required=True)
    parser.add_argument("--b", required=True)
    parser.add_argument("--max-lag", type=float, default=90.0)
    parser.add_argument("--min-peak", type=float, default=0.25)
    parser.add_argument("--min-confidence", type=float, default=0.5)
    parser.add_argument("--decimate", type=int, default=1)
    parser.add_argument("--hop", type=int, default=HOP)
    args = parser.parse_args()

    if args.decimate < 1:
        parser.error("--decimate must be at least 1")
    if not math.isfinite(args.max_lag) or args.max_lag < 0:
        parser.error("--max-lag must be a finite non-negative number")
    if args.hop <= 0:
        parser.error("--hop must be positive")

    started = time.perf_counter()
    a = envelope(read_mono(args.a), args.hop)
    b = envelope(read_mono(args.b), args.hop)
    if args.decimate > 1:
        keep = (len(a) // args.decimate) * args.decimate
        a = a[:keep].reshape(-1, args.decimate).mean(axis=1)
        keep = (len(b) // args.decimate) * args.decimate
        b = b[:keep].reshape(-1, args.decimate).mean(axis=1)
    if len(a) < 2 or len(b) < 2:
        reason = "both inputs must contain at least 20 ms of audio"
        write_report(args, started, None, None, None, 0.0, False, reason)
        print(reason, file=sys.stderr)
        return 1
    max_lag_limit = max(len(a), len(b)) - 1
    limit_seconds = max_lag_limit * args.hop * args.decimate / RATE
    if args.max_lag >= limit_seconds:
        max_lag = max_lag_limit
    else:
        max_lag = int(args.max_lag * RATE / (args.hop * args.decimate))
    frame_seconds = args.hop / RATE * args.decimate
    exclusion_frames = int(PEAK_EXCLUSION_SECONDS / frame_seconds)
    lag, peak, runner, has_runner = correlate(a, b, max_lag, exclusion_frames)
    seconds = -lag * frame_seconds
    confidence = (
        min(1.0, max(0.0, 1.0 - runner / peak))
        if peak > 0 and has_runner
        else 0.0
    )

    if peak < args.min_peak:
        accepted, reason = False, f"peak {peak:.3f} is below {args.min_peak:.2f}: no shared content"
    elif not has_runner:
        accepted, reason = False, "no independent candidate was found"
    elif confidence < args.min_confidence:
        accepted, reason = False, (
            f"confidence {confidence:.3f} is below {args.min_confidence:.2f}: "
            f"the second best candidate ({runner:.3f}) is close to the best ({peak:.3f})"
        )
    elif abs(lag) >= max_lag:
        accepted, reason = False, f"the best candidate is at the edge of the {args.max_lag:g} s window"
    else:
        accepted, reason = True, "a single candidate stands out"

    write_report(
        args,
        started,
        round(seconds, 3),
        round(peak, 4),
        round(runner, 4),
        round(confidence, 3),
        accepted,
        reason,
    )
    if not accepted:
        print(reason, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
