# video-upscaler

`video-upscaler` is the HTTP client CLI. `video-upscaler-server` runs the dashboard, persists jobs in SQLite, and processes one 1080p-to-2160p upscale at a time.

## Commands

### Queue a single file

```bash
video-upscaler add [-p priority] [-f] input-file.mkv
```

- `-p, --priority`: `default`, `high`, or `low`
- `-f, --force`: update the priority of an existing **queued** job without changing its ID or queue age. It cannot replace a running job or overwrite a file.
- The destination is the sibling whose basename replaces the first `1080p` with `2160p`. Custom output paths are not supported.
- Both absolute and working-directory-relative inputs are mapped under the client's `UPSCALER_MEDIA_ROOT`.

### Queue files recursively from a directory

```bash
video-upscaler scan /path/to/library
```

The scanner looks for `.mkv` files containing `SxxEyy` in the filename, then enqueues an upscale job when it finds a `1080p` episode without a matching `2160p` file.

### Remove a 2160p copy

```bash
video-upscaler remove-upscaled /path/to/Show.S01E01.2160p.mkv --yes
```

Removal is permanent. The server requires the exact regular `Show.S01E01.1080p.mkv` sibling; another release with the same episode number does not count. The target cannot have an active job. The source and job history are not removed. Set `UPSCALER_DASHBOARD_PASSWORD` for this command; the enqueue key does not authorize removal.

### Run the server

```bash
video-upscaler-server [--temp-dir /path/to/scratch]
```

Open the server URL in a browser and sign in as `admin` using `UPSCALER_DASHBOARD_PASSWORD`. The release dashboard lets you browse media, enqueue files, view progress and history, and cancel jobs. Cancellation is no longer accepted once publication begins.

## Workflow

The worker probes the source, runs VapourSynth (`vspipe`) and FFmpeg, and muxes the upscaled video with the original non-video streams using `mkvmerge`. The staged mux is hard-linked to the destination without overwriting existing media. The media filesystem must support hard links. Probe, encode and mux failures retry once after ten seconds; cancellation does not retry.

## VapourSynth `script.py`

`script.py` is the frame-processing pipeline used by `vspipe` during the `Upscale` activity.

At a high level it:

1. Loads the input clip from `in` (with cache path `cache`).
2. Converts source to RGB half-float (`RGBH`) in Rec.709.
3. Runs TensorRT-backed upscaling via `vsmlrt`:
   - Default path: `RealESRGANv2` with model `animejanaiV3_HD_L2`
   - Optional custom model path inference
4. Optionally applies RIFE interpolation when enabled.
5. Converts processed frames to `YUV420P10` (Rec.709) and outputs to `vspipe`.

Environment variables used by `script.py`:

- `VSPIPE_NUM_STREAMS` (default `2`): TensorRT stream count for main upscaler backend
- `VISPIPE_MODEL_PATH`: optional explicit model path for `vsmlrt.inference` (this exact spelling is what `script.py` currently reads)
- `VSPIPE_MODEL_NAME` (default `animejanaiV3_HD_L2`): RealESRGANv2 model enum name
- `VSPIPE_RIFE` (default `0`): set to `1` to enable RIFE interpolation
- `VSPIPE_RIFE_MODEL` (default `v4_7`): RIFE model selection
- `VSPIPE_RIFE_NUM_STREAMS` (default `1`): stream count for RIFE backend

## Configuration

| Variable | Used by | Default or requirement |
| --- | --- | --- |
| `UPSCALER_MEDIA_ROOT` | Server and CLI | Required; root of the library as seen by each process |
| `UPSCALER_DASHBOARD_PASSWORD` | Server, `remove-upscaled` | Required; Basic username is `admin` |
| `UPSCALER_API_KEY` | Server, `add`, `scan` | Required; must differ from dashboard password |
| `UPSCALER_URL` | CLI | `http://127.0.0.1:8080` |
| `UPSCALER_LISTEN_ADDR` | Server | `127.0.0.1:8080` |
| `UPSCALER_STATE_DIR` | Server | `/var/lib/video-upscaler` |
| `TEMP_DIR` | Server | `/var/cache/upscalers`; `--temp-dir` overrides |

Automation can `POST /api/v1/jobs` with `Authorization: Bearer …` and JSON such as `{"path":"shows/Episode.1080p.mkv","priority":"high","force":false}`. Paths are relative to the server's media root. Keep the server private and use HTTPS outside loopback.

### Sonarr webhook

In Sonarr, add a **Webhook** under **Settings → Connect**:

- Set the method to **POST** and the URL to `https://<upscaler-host>/api/v1/webhooks/sonarr`.
- Add the custom header `Authorization: Bearer <UPSCALER_API_KEY>` using the upscaler's key. Leave the username and password blank.
- Enable **On Import** and **On Upgrade**. Leave **On Import Complete** disabled. The **Test** button checks the connection without adding a job.

Sonarr and the upscaler must see imported files at the same absolute path under `UPSCALER_MEDIA_ROOT`. For example, `touch '/media/data/shows/My Show/.upscale'` opts in that show and its season folders. A marker at the media root opts in the whole library.

The webhook queues imports at normal priority when Sonarr reports 1920×1080 video dimensions and the installed filename is a `.mkv` containing `1080p`. Duplicate notifications and episodes that already have a `2160p` copy are skipped. Manual queueing and scanning do not require a marker.

### Storage

Keep state and scratch on writable volumes outside the media root. Run only one server per library, with SQLite on local storage. The server holds an advisory lock on `jobs.sqlite.lock`; do not remove it or open the DB with external tools while the server is running. Linux kills the direct media tools if the server dies abruptly. A hard stop may leave job-owned scratch for manual cleanup; a graceful stop reaps the tools and removes that scratch. Leave recorded staging files in place for publication recovery. Restrict library writes to trusted users; encoder tools reopen paths outside Go's rooted file APIs.

## Build and test

From repository root:

```bash
CGO_ENABLED=0 go test ./...
go test -race ./...
go build ./...
npm --prefix web ci
npm --prefix web run build
CGO_ENABLED=0 go build -tags release ./cmd/video-upscaler-server
```

For development, run the untagged server and `npm --prefix web run dev`; Vite proxies the dashboard API to `127.0.0.1:8080`. Untagged builds only listen on loopback, do not serve assets, and do not require a dashboard password. Keep Vite on loopback too. The automation API still requires a key and is disabled if no key is set. Release builds require both credentials.

## Container image

The repository Dockerfile supports:

- `cli` image target for command execution
- `worker` image target (runs `video-upscaler-server` with embedded dashboard assets)

The `manifest/` example uses a local-path PVC, a private Service and a `video-upscaler-credentials` Secret containing `UPSCALER_DASHBOARD_PASSWORD` and `UPSCALER_API_KEY`. It always resolves `latest` on pod startup instead of using a cached legacy image. In production, pin the image to a verified migration release digest. Give UID/GID `1000:1000` write access to state, scratch and output directories. Configure GPU access for your cluster.

### Cutover from Temporal

Stop old producers, then let active Temporal encodes finish or stop them before starting the new server. Never run both workers against the same library. Start with an empty state directory and leave existing media in place; Temporal jobs and history are not imported.

## Base image software (`base-image/Dockerfile`)

The `base-image` build assembles the runtime dependencies used by the `worker` image.

Main software components:

- **OS/base tooling**: Ubuntu 26.04, build-essential, clang/lld 22 toolchain
- **VapourSynth stack**:
  - VapourSynth `R79`
  - BestSource plugin `R20` (source filter)
  - Akarin plugin `1.4.1` build stage exists but is currently not copied into runtime
- **ML inference stack**:
  - `vs-mlrt` pinned to commit `8cd6cf266a430fdb9f6d797a4e33ab2952d52ce2`
  - CUDA NVCC `13.3`
  - TensorRT RTX `1.5.0.114`
- **Video/mux tooling**:
  - FFmpeg `n9.0` built with NVENC/NVDEC and zimg/theora/opus/vpx support
  - `mkvtoolnix` for MKV muxing

Runtime shared libraries installed include Python 3.14 runtime and codec/misc libs used by FFmpeg/VapourSynth (`libtheora`, `libzimg`, `libopus`, `libvpx`, `libxxhash`).
