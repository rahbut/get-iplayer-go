# get-iplayer-go

A high-performance Go rewrite of [get_iplayer](https://github.com/get-iplayer/get_iplayer) for downloading BBC iPlayer video programmes and BBC Sounds audio. Available as both a command-line tool and a self-hosted web UI in a single binary.

![get-iplayer-go Web UI](docs/web-ui-browse.png)

## Features

- **BBC iPlayer & BBC Sounds support** — downloads TV programmes in up to 1080p MP4 and radio/podcasts in high-bitrate (up to 320 kbps) M4A
- **Parallel audio, video & subtitle downloads** — all three streams download concurrently so subtitles never delay the critical path
- **Automatic 1080p enhancement with SD/HD fallback** — injects a true 1080p representation into video streams where BBC only advertises up to 720p, and gracefully falls back to the highest available DASH quality (720p or SD) for archive and non-HD programmes
- **Full metadata tagging** — embeds title, show, series/episode numbers, channel, genre, synopsis, broadcast date, and artwork (16:9 for MP4, square 1200×1200 for M4A)
- **Subtitles** — where available, BBC captions are downloaded, converted from TTML to SRT (with colour tags preserved), and embedded in the MP4 as a selectable (non-default) `mov_text` track
- **Human-readable filenames** — e.g. `Show.Name.S01E01.mp4` or `Radio.Show.Episode.Title.m4a`, with multi-tier fallback down to PID if metadata is incomplete
- **Live search & category browsing** — search BBC iPlayer and BBC Sounds together by name (with inline **All / TV / Radio** filtering) or browse on-demand programmes by category with live streams automatically omitted — zero local cache required
- **Non-interactive, pipeable CLI** — `search`, `browse`, and `episodes` subcommands support aligned tables, `-json`, and `-q` (bare PIDs) so discovery can be composed in shell pipelines and scripts
- **Season/series & brand downloads** — open any show from Search/Browse or paste a BBC iPlayer, BBC Sounds, or `/programmes/` URL/PID to see show branding, broadcast dates, durations, `HD`/`SD` quality tags, Season Explorer dropdown, paginated **Load more episodes**, and multi-select queuing with concurrent preflight stream checks
- **Web UI** — modern single-page interface with dark mode, clickable high-res artwork lightbox, real-time WebSocket progress, current-episode or full-queue cancel support, and mobile-responsive design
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

Or use the provided Compose file (pulls from GHCR by default):

```bash
docker compose -f deploy/docker-compose.yml up -d
```

Or save this as `compose.yaml` and run `docker compose up -d`:

```yaml
services:
  get-iplayer:
    image: ghcr.io/rahbut/get-iplayer-go:latest
    container_name: get-iplayer-go
    ports:
      - "7373:7373"
    volumes:
      - ./downloads:/app/downloads
    restart: unless-stopped
```

To build from source instead:

```bash
docker build -f deploy/Dockerfile -t get-iplayer-go .
```

See [DEPLOY.md](DEPLOY.md) for full server deployment instructions, including how to set up a persistent stack with automatic restarts.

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

# Browse categories and programmes (non-interactive)
./get-iplayer-go browse
./get-iplayer-go browse documentaries
./get-iplayer-go browse -type radio comedy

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

- **Unified search & direct input** — type a programme name to search BBC iPlayer and BBC Sounds together with inline **All / TV (iPlayer) / Radio (Sounds)** filtering, or paste any BBC URL / 8-character PID to jump straight in (the button switches between **Search** and **Process** automatically)
- **Browse by category** — explore on-demand TV (Popular, Drama & Soaps, Films, Documentaries, Science & Nature, From the Archive, etc.) and BBC Sounds categories (Podcasts, Comedy, Drama, Music, etc.) right below the search bar by default, with **Load more** pagination and live TV/radio streams omitted
- **Single episodes & films** — view channel, genre, broadcast date, synopsis, and detected stream quality (`Full HD`, `HD`, `SD`, or `Audio Only`), then download in one click
- **Brands & series** — click any show from Search/Browse or paste a series/brand URL or PID to see a show header banner (artwork, channel, genre, description) and episode list with broadcast dates, durations, and `HD`/`SD` indicators
  - Switch seasons directly via the Season Explorer dropdown when available
  - Load additional pages for long-running shows via **Load more episodes**
  - Tick any combination of episodes, or use **Select All**
  - Streams are resolved concurrently up front — unavailable episodes are flagged before anything downloads
  - Episodes download sequentially with an overall queue progress bar alongside per-episode progress (3-step Audio/Video/Mux for video, 2-step Audio/Finalizing for BBC Sounds)
  - A summary card at the end lists every episode with its filename and file size, or the reason it failed
- **Quality-of-life touches** — click any thumbnail to preview enlarged high-res artwork, click the **get-iplayer-go** heading to return to the home view, switch light/dark themes, and monitor real-time WebSocket progress with current-episode or full-queue cancel support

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
| Search & discovery | Local 30-day broadcast schedule cache | **Live iPlayer & Sounds search + category browsing (no cache)** |
| Web UI | No | **Yes** |
| Series downloads | No | **Yes — multi-select with Season Explorer & preflight checks** |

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
│       ├── main.go               # Entry point, CLI subcommands and web server
│       ├── pid_resolver.go       # PID extraction, series/season parsing, episode date & HD/SD enrichment
│       ├── search.go             # Live BBC iPlayer & BBC Sounds search and category browsing
│       ├── stream_finder.go      # BBC API, stream discovery, 1080p synthesis with fallback
│       ├── dash_downloader.go    # DASH/MPD parsing, concurrent segment downloads
│       ├── downloader.go         # Download orchestration, validation, muxing
│       ├── subtitle_downloader.go# TTML subtitle download and TTML→SRT conversion
│       ├── download_manager.go   # Web UI download manager with WebSocket support
│       ├── websocket_handler.go  # WebSocket connection management
│       ├── progress.go           # ffmpeg output parsing, stall detection
│       ├── tagger.go             # MP4/M4A metadata and artwork embedding
│       └── templates/
│           └── index.html        # Single-page web interface
├── deploy/
│   ├── Dockerfile
│   ├── docker-compose.yml
│   └── deploy.sh                 # Build and push to registry
└── docs/
    └── web-ui-browse.png         # Web UI screenshot
```
