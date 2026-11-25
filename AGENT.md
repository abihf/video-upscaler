# AGENT.md

Guidance for future AI/code agents working in this repository.

## Project summary

- `video-upscaler` is the HTTP CLI for anime/video upscaling (1080p ➜ 2160p).
- Queue commands:
  - `video-upscaler add ...` for single files
  - `video-upscaler scan ...` for recursive library enqueue
- Outputs are siblings derived by replacing the first basename `1080p` with `2160p`. There is no output override. `--force` updates priority on queued jobs only.
- `video-upscaler remove-upscaled <2160p-file> --yes` uses Basic admin with `UPSCALER_DASHBOARD_PASSWORD` and requires the exact regular 1080p sibling.
- `video-upscaler-server` serves the Basic-auth dashboard and uses a separate enqueue bearer key. It owns the locked SQLite database and runs one job at a time.

## Processing workflow

The worker gets per-attempt scratch, probes, encodes and muxes, then hard-links the staged MKV to publish without overwrite. The durable cancel and publication flags gate that boundary. Recovery compares staging and destination inodes. Never run legacy Temporal and SQLite workers against the same library.

## VapourSynth script

`/script.py` is used by `vspipe` in the `Upscale` activity:

1. Load source via BestSource (`core.bs.VideoSource`)
2. Convert to `RGBH` (Rec.709)
3. Upscale with `vsmlrt` (default `RealESRGANv2`)
4. Optionally run RIFE interpolation
5. Convert to `YUV420P10` (Rec.709) and output

Important env var note:

- `script.py` currently reads `VISPIPE_MODEL_PATH` (known naming quirk: nonstandard `VISPIPE` spelling in current code; docs should match runtime behavior).

## Build/test

From repository root:

```bash
go test ./...
go build ./...
npm --prefix web ci
npm --prefix web run build
go build -tags release ./cmd/video-upscaler-server
```

## Base image stack

`/base-image/Dockerfile` builds runtime dependencies including:

- Ubuntu 26.04 base + clang/lld 22 toolchain
- VapourSynth R79 + BestSource R20
- FFmpeg n9.0 (NVENC/NVDEC enabled) + mkvtoolnix
- vs-mlrt + CUDA 13.3 + TensorRT RTX 1.5.0.114
