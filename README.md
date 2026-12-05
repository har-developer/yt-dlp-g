# yt-dlp:G

Simple local desktop GUI for `yt-dlp`.

## Features
- Audio download (`m4a`, `mp3`)
- Real-time progress bar
- Built-in `yt-dlp` updater (`stable` / `nightly`, auto-check every 24h)
- Built-in setup installer when `yt-dlp` or `ffmpeg` is missing

## Requirements (Linux)
- `webkit2gtk-4.1`
- `gtk3`
- `tar` (for extracting `ffmpeg` during initial setup)

Arch Linux:

    sudo pacman -S --needed webkit2gtk-4.1 gtk3 tar

Ubuntu / Debian:

    sudo apt install libwebkit2gtk-4.1-0 libgtk-3-0 tar

## Usage
1. Download the zip from [Releases](../../releases).
2. Extract and run `yt-dlp-g` (or `yt-dlp-g.exe` on Windows).
3. If `yt-dlp` or `ffmpeg` is missing, click **Install** on the Setup screen.
