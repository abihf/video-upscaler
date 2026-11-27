# AGENT.md

Guidance for future AI/code agents working in this repository.

## Project summary

- `video-upscaler` is the HTTP CLI for anime/video upscaling (1080p ➜ 2160p).
- Queue commands:
  - `video-upscaler add ...` for single files
  - `video-upscaler scan ...` for recursive library enqueue
- Outputs are siblings derived by replacing the first basename `1080p` with `2160p`. There is no output override. `--force` updates priority on queued jobs only.
- `video-upscaler remove-upscaled <2160p-file> --yes` uses Basic admin with `UPSCALER_DASHBOARD_PASSWORD` and requires the exact regular 1080p sibling. The CLI rejects raw `..` components and invalid UTF-8 before normalizing or sending the path.
- `video-upscaler-server` takes a Linux `flock` on a SQLite sidecar for the lifetime of the database and runs one job at a time. Never unlink the sidecar while a server could be using it.
- Release builds embed the Svelte dashboard and require Basic auth for dashboard routes and a separate `UPSCALER_API_KEY` bearer token for automation enqueue. Untagged builds bind only to loopback and let Vite proxy the dashboard API without a password. The automation endpoint is disabled if no key is configured in dev.

## Processing workflow

The probe and encode pass the same `cache=` argument to VSPipe. BestSource indexes use the input filename as a prefix and a hash of the absolute input path under `TEMP_DIR/bestsource-cache` (or the `--temp-dir` equivalent). They survive per-attempt scratch cleanup.

- Per-attempt scratch uses the output filename as a prefix plus a random suffix. The worker probes with VapourSynth, encodes 10-bit AV1 with FFmpeg NVENC, then muxes with `mkvmerge`. Dashboard encode percentage uses FFmpeg's `frame=` and VSPipe's `Frames:` total; it is absent if either value is unavailable.
- Durable cancel and publication flags gate the final hard link, which publishes the staged MKV without overwriting the destination. If the link outcome is uncertain, preserve staging so recovery can compare staging and destination inodes. An unpublished job retries from the beginning if it has attempts left.
- Keep the OS thread that spawns media subprocesses pinned until they are reaped: Linux delivers `Pdeathsig` when that thread exits. Never run legacy Temporal and SQLite workers against the same library.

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
npm --prefix web test
npm --prefix web run build
go build -tags release ./cmd/video-upscaler-server
```

## Base image stack

`/base-image/Dockerfile` builds runtime dependencies including:

- Ubuntu 26.04 base + clang/lld 23 toolchain
- VapourSynth R82 + BestSource R23
- FFmpeg n9.0.2 (NVENC/NVDEC enabled) + mkvtoolnix
- vs-mlrt + CUDA 13.5 + TensorRT RTX 1.8.1.40
