# Separation harness

`separate.py` splits one recording into a vocal stem and a non-vocal stem with a
UVR MDX-Net ONNX export. It is an experiment, not part of the desktop or web
playback path: nothing in `desktop/`, `web/`, or `extension/` calls it yet.

The model weights are **not** in this repository. Published UVR weights carry no
confirmed redistribution license (the upstream README covers the code only, the
weight repository has no license file, and the license question in
`ultimatevocalremovergui` issue 2185 was never answered), so keep any model in
an untracked local directory and pass its path explicitly.

## Requirements

- Python 3.12 with `numpy` and one ONNX Runtime build: `onnxruntime-directml`
  for a DirectML GPU or plain `onnxruntime` for CPU only.
- `ffmpeg` and `ffprobe` on `PATH`; they decode any local file or http(s)
  address the desktop can also open.

## Running

```
python tools/separate/separate.py ^
  --model <model.onnx> ^
  --input <mixed-recording.wav> ^
  --out-dir <output-directory>
```

The last line of standard output is one JSON object:

```
{"provider":"DmlExecutionProvider","fell_back":false,"seconds":12.0,"chunks":4,
 "decode_s":0.209,"load_s":0.842,"first_chunk_s":0.529,"steady_chunk_s":0.236,
 "inference_s":1.74,"realtime_factor":6.9,"chunk_window_s":5.92,
  "vocal":"<output-directory>\\vocal.wav","non_vocal":"<output-directory>\\non_vocal.wav"}
```

`chunk_window_s` is the chunk window, not a measured end-to-end delay: the model sees
5.92 s of audio per call. What a listener would actually wait for also includes
overlap-add scheduling, encoding, buffering and player startup, and none of that
is measured here. `--overlap` (default 0.25) changes the step between windows.
An overlap shorter than one hop uses unwindowed chunks. The step is at least
one eighth of the chunk length.

The two stems are derived from one recording, not two independent live sources.
Feeding them back as separate sources is a way to hear the result today; a real
integration has to keep the source, the sample rate, the original timeline and
the processing delay together, and any cross-source offset has to come from the
content timestamps rather than from a constant.

`compare.py` prints levels and correlations for the two stems, and optionally
against the recordings that were mixed together:

```
python tools/separate/compare.py ^
  --mix <mixed-recording.wav> ^
  --vocal <output-directory>\vocal.wav ^
  --non-vocal <output-directory>\non_vocal.wav ^
  --expect-vocal <expected-vocal.wav> ^
  --expect-non-vocal <expected-non-vocal.wav>
```

## Verification

Run `python -m unittest discover -s tools/separate` to check chunking and WAV
comparison without model weights. The JSON timing fields measure decode, model
load, chunk inference and the overall run. Speed depends on the ONNX provider
and hardware.

## Example measurements

The table records a run of `Kim_Vocal_2.onnx` on a synthetic 44.1 kHz stereo
sample and on a 20 s mixture. The mixture used a public-domain LibriVox reading
from Nonfiction Collection Vol. 001 and public-domain applause recorded by a
Wikimedia Commons contributor, with the applause scaled to 0.8.

| check | synthetic | real |
| --- | --- | --- |
| vocal vs its source | +0.992 | +0.929 |
| non-vocal vs its source | +0.834 | +0.939 |
| vocal + non-vocal - mix (rms) | 3e-5 | 2e-5 |

That is still not commentary inside a stadium broadcast: the reading is quiet
studio speech and the applause is a clean field recording, so crowd noise
masking a shouting commentator is not covered.
