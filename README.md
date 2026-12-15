# get-iplayer-go

A high-performance Go rewrite of [get_iplayer](https://github.com/get-iplayer/get_iplayer) for downloading BBC iPlayer video programmes and BBC Sounds audio. Available as both a command-line tool and a self-hosted web UI in a single binary.

## Features

- **BBC iPlayer & BBC Sounds support** — downloads TV programmes in up to 1080p MP4 and radio/podcasts in high-bitrate (up to 320 kbps) M4A
- **Parallel audio, video & subtitle downloads** — all three streams download concurrently so subtitles never delay the critical path
- **Automatic 1080p enhancement** — injects a true 1080p representation into video streams where BBC only advertises up to 720p, with fallback if unavailable
- **Full metadata tagging** — embeds title, show, series/episode numbers, channel, genre, synopsis, broadcast date, and artwork (16:9 for MP4, square 1200×1200 for M4A)
- **Subtitles** — where available, BBC captions are downloaded, converted from TTML to SRT (with colour tags preserved), and embedded in the MP4 as a selectable (non-default) `mov_text` track
- **Human-readable filenames** — e.g. `Show.Name.S01E01.mp4` or `Radio.Show.Episode.Title.m4a`, with multi-tier fallback down to PID if metadata is incomplete
- **Live search & discovery** — search BBC iPlayer and BBC Sounds together by name from the Web UI (with inline TV/Radio filtering and **I'm Feeling Lucky**) or non-interactively from the CLI (`search` and `episodes` subcommands with `-json` and `-q` for scripting)
- **Season/series & brand downloads** — paste a BBC iPlayer, BBC Sounds, or `/programmes/` brand/series URL (or bare brand/series PID) to browse episodes, switch seasons with the Season Explorer dropdown, and queue multiple episodes with concurrent preflight stream checks
- **Web UI** — modern single-page interface with dark mode, real-time WebSocket progress, current-episode or full-queue cancel support, and mobile-responsive design
- **Single binary** — no runtime dependencies beyond `ffmpeg` and `ffprobe`

## Prerequisites

- Go 1.27 or later (to build from source)
- `ffmpeg` and `ffprobe`

## Installation

### Build from source

```bash
go build -o get-iplayer-go ./cmd/get-iplayer-go/
```

### Docker

Pull and run the pre-built image from the GitHub Container Registry:

```bash
docker run -p 7373:7373 -v ./downloads:/app/downloads ghcr.io/rahbut/get-iplayer-go:latest
```

Then open `http://localhost:7373` in your browser.

To build from source instead:

```bash
docker build -f deploy/Dockerfile -t get-iplayer-go .
```

## Usage

### Command line

```bash
# Download by PID (iPlayer video or BBC Sounds audio)
./get-iplayer-go b0123456

# Download from an iPlayer URL
./get-iplayer-go https://www.bbc.co.uk/iplayer/episode/b0123456

# Download audio from a BBC Sounds URL
./get-iplayer-go https://www.bbc.co.uk/sounds/play/p0123456

# Search BBC iPlayer & BBC Sounds (non-interactive)
./get-iplayer-go search "example show"
./get-iplayer-go search -type radio -limit 10 "example radio"

# List episodes for a brand/series PID or URL (non-interactive)
./get-iplayer-go episodes b0123456

# Pipeable scripting example (-q prints bare PIDs; -json outputs full JSON)
./get-iplayer-go search -type tv -q "example show" | head -n 1 | xargs ./get-iplayer-go episodes -q | head -n 1 | xargs ./get-iplayer-go
```

No flags are required — all features are enabled by default.

Example output:

```
Resolved PID: b0123456
Searching for streams...
Using enhanced 1080p stream
Found 13 streams, selecting best quality: 1920x1080 @ 11910 kbps (dash)

Starting download to Example.Show.S01E01.mp4...

Step 1/3: Downloading Audio and Video concurrently...
  [Audio] [========================================] 100.0%
  [Video] [========================================] 100.0%

Step 2/3: Validating downloads...
  ✓ Audio validated
  ✓ Video validated

Step 3/3: Muxing to MP4...
  ✓ Mux complete!
  ✓ Subtitles embedded

Adding metadata tags...
All done!
```

### Web UI

```bash
./get-iplayer-go web
```

Opens a web interface at `http://localhost:7373` with:

- **Unified search & direct input** — type a programme name to search BBC iPlayer and BBC Sounds together (with inline **All / TV / Radio** filtering and click-through to episodes), paste any URL or PID to jump straight in, or click **I'm Feeling Lucky** (opens the top search match, or picks a random popular iPlayer programme when empty)
- **Single episode** — paste an iPlayer or BBC Sounds URL (or PID), confirm the stream details, and download
- **Brands & series** — paste an iPlayer series URL (`.../iplayer/episodes/...`), BBC Sounds brand/series URL (`.../sounds/brand/...`, `.../sounds/series/...`), `/programmes/...` URL, or bare brand/series PID to get a browsable episode list with thumbnails and synopses
  - Switch seasons directly via the Season Explorer dropdown when available
  - Tick any combination of episodes, or use **Select All**
  - Streams are resolved concurrently up front — unavailable episodes are flagged before anything downloads
  - Episodes download sequentially with an overall queue progress bar alongside per-episode progress (3-step Audio/Video/Mux for video, 2-step Audio/Finalizing for BBC Sounds)
  - A summary card at the end lists every episode with its filename and file size, or the reason it failed
- Real-time WebSocket progress, light/dark mode toggle, cancel support (current episode or entire queue), and step-by-step status throughout

### Docker

```bash
# Pull and run the web UI
docker run -p 7373:7373 -v ./downloads:/app/downloads ghcr.io/rahbut/get-iplayer-go:latest

# Or use the provided Compose file (pulls from GHCR by default)
docker compose -f deploy/docker-compose.yml up -d
```

See [DEPLOY.md](DEPLOY.md) for full server deployment instructions, including how to set up a persistent stack with automatic restarts.

## Performance

A typical one-hour BBC programme downloads in around 30–45 seconds on a good connection, including validation, muxing, and tagging. This is **4–6× faster** than the original Perl implementation, primarily due to concurrent stream downloading.

## Comparison with Perl version

| Feature | Perl | Go |
|---|---|---|
| Download speed | Sequential (audio then video) | **4–6× faster** (concurrent) |
| Filenames | PID only | **Human-readable** (Show.Name.SxxExx.mp4) |
| Progress | Basic percentage | **Visual progress bars** |
| Binary | Requires Perl runtime | **Single binary** |
| Metadata tagging | Optional flag | **Always on** |
| Artwork | Not embedded | **Auto-embedded** |
| Subtitles | Optional flag (`--subtitles`) | **Always on — embedded (non-default)** |
| Series numbers | May be incorrect | **Parsed from display titles** |
| Output | Verbose | **Clean and minimal** |
| Web UI | No | **Yes** |
| Series downloads | No | **Yes — multi-select with preflight checks** |

## Troubleshooting

**Programme not found** — verify the PID is correct and the programme is available on iPlayer or BBC Sounds; some content is geo-restricted to the UK. Live BBC Sounds radio streams (`/sounds/play/live:...`) are not supported — use on-demand episode, brand, or series URLs/PIDs.

**Metadata tagging fails** — ensure `ffmpeg` is installed and on your PATH; the download will still succeed and only the tags will be missing.

**Slow downloads** — connection pooling handles most conditions; if you're on a very slow or high-latency connection you may want to increase `IdleConnTimeout` in `cmd/get-iplayer-go/dash_downloader.go`.

**Wrong series numbers** — the app parses series/episode from BBC's `display_title.subtitle` metadata field; if BBC's own metadata is incorrect the filename will reflect that.

## Legal

### TV Licence

In the United Kingdom, you must have a valid TV Licence to watch or record live TV on any channel, or to download or watch any BBC programmes on iPlayer — including catch-up content. This tool does not circumvent or alter that requirement.

- This software is intended for **personal, private use only**.
- Downloading BBC iPlayer content for redistribution or commercial purposes is not permitted.
- Please respect the [BBC Terms of Use](https://www.bbc.co.uk/usingthebbc/terms/) and the [BBC iPlayer Terms of Use](https://www.bbc.co.uk/iplayer/help/terms-and-conditions) at all times.
- The developers of this software take no responsibility for any misuse.

### Geographical Restrictions

BBC iPlayer is available to users in the United Kingdom. Some content may be geo-restricted. Attempting to circumvent geographical access restrictions may violate the BBC's terms of service.

## License

This project is released under the [GNU General Public License v3.0](LICENSE).

All code is written from scratch in Go, but this project was developed with reference to the original get_iplayer Perl application — in particular the BBC iPlayer API interactions, stream selection logic, and metadata handling. Out of respect for that work, and in keeping with the spirit of the original licence, this project adopts GPLv3.

## Credits

This project was built with reference to the original **get_iplayer** Perl application, created by Phil Lewis and maintained by the get_iplayer contributors.

- Original project: [https://github.com/get-iplayer/get_iplayer](https://github.com/get-iplayer/get_iplayer)
- Original author: Phil Lewis
- Original copyright: Copyright (C) 2008-2010 Phil Lewis, 2010- get_iplayer contributors
- Original licence: GPLv3

## Code structure

```
get-iplayer-go/
├── README.md
├── DEPLOY.md
├── LICENSE
├── go.mod
├── go.sum
├── cmd/
│   └── get-iplayer-go/
│       ├── main.go               # Entry point, CLI and web server
│       ├── pid_resolver.go       # PID extraction from URLs and strings
│       ├── search.go             # Live BBC iPlayer & BBC Sounds search and Feeling Lucky
│       ├── stream_finder.go      # BBC API, stream discovery, 1080p synthesis
│       ├── dash_downloader.go    # DASH/MPD parsing, concurrent segment downloads
│       ├── downloader.go         # Download orchestration, validation, muxing
│       ├── subtitle_downloader.go# TTML subtitle download and TTML→SRT conversion
│       ├── download_manager.go   # Web UI download manager with WebSocket support
│       ├── websocket_handler.go  # WebSocket connection management
│       ├── progress.go           # ffmpeg output parsing, stall detection
│       ├── tagger.go             # MP4/M4A metadata and artwork embedding
│       └── templates/
│           └── index.html        # Single-page web interface
└── deploy/
    ├── Dockerfile
    ├── docker-compose.yml
    └── deploy.sh                 # Build and push to registry
```
