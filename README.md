# 🐾 OpenProwl

A real-time dashboard for monitoring [OpenClaw](https://github.com/openclaw/openclaw) agent sessions.

![OpenProwl Dashboard](https://raw.githubusercontent.com/Caryyon/openprowl/main/screenshot.png)

## Features

- **Live dashboard** — Auto-refreshes every 5 seconds
- **Session categorization** — Main sessions, sub-agents, and cron jobs
- **Cost tracking** — Today's spend vs total spend
- **Cron job names** — Shows actual job names, not IDs
- **Transcript viewer** — Click any session to view full conversation

## Installation

### Using Go

```bash
go install github.com/Caryyon/openprowl@latest
```

### From Source

```bash
git clone https://github.com/Caryyon/openprowl.git
cd openprowl
go build -o openprowl .
```

### Pre-built Binaries

Download from [Releases](https://github.com/Caryyon/openprowl/releases).

## Usage

```bash
# Start the dashboard (default port 3600)
openprowl

# Custom port
PORT=8080 openprowl

# Custom OpenClaw directory
OPENCLAW_DIR=/path/to/.openclaw openprowl
```

Then open http://localhost:3600 in your browser.

## Configuration

| Environment Variable | Default | Description |
|---------------------|---------|-------------|
| `PORT` | `3600` | HTTP server port |
| `OPENCLAW_DIR` | `~/.openclaw` | Path to OpenClaw data directory |

## Requirements

- OpenClaw installed and running
- Go 1.22+ (for building from source)

## How It Works

OpenProwl reads directly from OpenClaw's data files:

- `~/.openclaw/agents/main/sessions/` — Session transcripts (JSONL)
- `~/.openclaw/agents/main/sessions/sessions.json` — Session metadata
- `~/.openclaw/cron/jobs.json` — Cron job definitions

No API keys or authentication required — it's read-only access to local files.

## License

MIT
