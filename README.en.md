<div align="center">

<img src="static/mark.svg" width="96" height="96" alt="ytu icon">

# ytu

A personal music library: download from YouTube, play in the browser, sync with USB and Google Drive.

[![Release](https://img.shields.io/github/v/release/xtieume/ytu)](https://github.com/xtieume/ytu/releases/latest)
[![Project tests](https://github.com/xtieume/ytu/actions/workflows/test.yml/badge.svg?branch=main)](https://github.com/xtieume/ytu/actions/workflows/test.yml)
[![Go](https://img.shields.io/github/go-mod/go-version/xtieume/ytu?logo=go&logoColor=white)](go.mod)
![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Linux%20%7C%20Windows%20%7C%20Docker-lightgrey)

[Tiếng Việt](README.md) · **English**

<img src="docs/images/library-en.png" width="800" alt="The ytu library playing a track">

</div>

> [!IMPORTANT]
> Turn on Basic Auth before you expose ytu to the Internet. Without an account, anyone who reaches the address can download, play and delete music. See [Expose to the Internet](#expose-to-the-internet).

## Features

- **Search or paste a link in one box.** Type a title to search the library, or paste a YouTube link to preview and download it.
- **Get a track again with one click.** The button on each track uses its original link, or searches YouTube by name. It replaces the file only when the title and length match, and keeps the old one in `.trash` for 30 days.
- **MP3, MP4 and WEBM downloads.** MP3 at 128, 192 or 320 kbps (128 kbps by default); video at 720p, 1080p or best. Download playlists and pick the tracks you want.
- **Clear errors.** Each error has an explanation and **Show the original error**, which reveals the exact `yt-dlp` message.
- **Play in the browser.** Favorites, queue, shuffle, repeat and a waveform.
- **Cover art.** Fetch covers from YouTube, replace or crop them, and embed them in MP3 files.
- **Recoverable deletes.** Deleted tracks are kept for 30 days, with an **Undo** button.
- **Organize by genre.** ytu suggests a folder for each track. Change any suggestion, then apply. An **Undo** button is available.
- **Two-way sync with USB and Google Drive.** Review each copy and deletion before it runs.
- **Light and dark themes, Tiếng Việt and English.** Switch with the two buttons in the header.
- **One binary.** Docker Compose files are included for servers and Synology NAS.

<p align="center">
  <img src="docs/images/link-en.png" width="49%" alt="Paste a YouTube link and choose a format">
  <img src="docs/images/library-dark-en.png" width="49%" alt="Dark theme">
</p>

## Install

### Docker (recommended)

```sh
git clone https://github.com/xtieume/ytu.git
cd ytu
docker compose up -d --build
```

Open `http://localhost:8080`. The image includes `yt-dlp`, `ffmpeg` and `deno`. Settings live in the `ytu-data` volume and music in `ytu-downloads`.

### Prebuilt binary

1. Install [`yt-dlp`](https://github.com/yt-dlp/yt-dlp/releases) and [`ffmpeg`](https://ffmpeg.org/download.html). On macOS: `brew install yt-dlp ffmpeg`.
2. Download ytu from the [latest release](https://github.com/xtieume/ytu/releases/latest).
3. Make it executable and run it (macOS, Linux):

   ```sh
   chmod +x ytu
   ./ytu
   ```

The browser opens `http://localhost:8080`. Closing the tab does not stop ytu; running the command again opens the running copy. Press `Ctrl+C` to stop it.

### NAS Synology

Create the data and music folders first. The NAS account must be able to write to both. Put a `.env` file next to `compose.yaml`:

```dotenv
YTU_UID=1026
YTU_GID=100
YTU_DATA_SOURCE=./data
YTU_DOWNLOADS_SOURCE=/volume1/Locals
YTU_AUTH_USER='ytu'
YTU_AUTH_PASSWORD='replace-with-a-long-password'
```

```sh
docker compose -f compose.yaml -f compose.synology.yaml up -d --build
```

> [!NOTE]
> An ARM NAS can take about 30 seconds to open a link, because it has to solve the YouTube player challenge.

## Configuration

Set the variables in `.env` and keep its mode at `0600`. Git ignores this file.

| Variable | Default | Purpose |
| --- | --- | --- |
| `YTU_PORT` | `8080` | Host port |
| `YTU_BIND_IP` | `127.0.0.1` | Listen address; use the LAN IP for access from other machines |
| `YTU_AUTH_USER`, `YTU_AUTH_PASSWORD` | – | Basic Auth account; set both |
| `YTU_DATA_SOURCE` | `ytu-data` | Settings, history and logs |
| `YTU_DOWNLOADS_SOURCE` | `ytu-downloads` | Music folder |
| `YTU_DRIVE_*` | – | [Google Drive](#google-drive) connection |

Options for the binary:

| Flag | Default | Purpose |
| --- | --- | --- |
| `-port` | `8080` | HTTP port |
| `-output` | `~/Downloads/ytu` | Music folder |
| `-concurrency` | `3` | Concurrent downloads |
| `-no-browser` | – | Do not open the browser |
| `-data-dir` | – | Settings and history folder |

### Expose to the Internet

Set Basic Auth, then put ytu behind an HTTPS reverse proxy or a Cloudflare Tunnel. The proxy must preserve `Host`, forward the `Authorization` header and allow WebSocket upgrades.

## Organize

Select **Organize** in the Library to see the tracks that have no folder. Each one gets a suggested genre from the artist's tracks you sorted before, the genre tag in the file, then the title. A track ytu cannot guess goes to **Khác** (Other). Files move only after you select **Move**.

Built-in genres: Nhạc trẻ, Remix, Bolero, Rap, Lofi, Không lời, Khác. Add, rename or delete them under **Genres**; a genre that still has tracks cannot be deleted. You can also choose a folder for a new download.

## Sync

<p align="center">
  <img src="docs/images/sync-en.png" width="800" alt="Comparing the library with Google Drive">
</p>

### USB

The browser silently skips files with unusual characters in their name, such as `|`. Drop the drive onto the **Sync** page and ytu finds those tracks and makes copies with a usable name. Delete the old copies by hand.

Use Chrome or Edge on the computer with the USB drive, and open ytu over HTTPS or `localhost`. In **Sync**, choose a folder on the drive, review the list and select **Run sync**. A tick at the end of a row means that track is done. Keep the tab open until it finishes, and eject the drive in the operating system before you unplug it.

### Subfolders

Only music files are synced; videos are left alone. ytu reads music in every subfolder on both sides and copies it into the same folder on the other side. A track in a different folder is moved, not copied again. The library's layout wins; choose **To library** to follow USB or Drive. A track that is not sorted never pulls a sorted track out of its folder.

### Google Drive

1. Create a project in the [Google Cloud Console](https://console.cloud.google.com/) and enable the **Google Drive API**.
2. In **Google Auth Platform**, create a **Web application** client with the redirect URI `https://<domain>/api/google/callback`.
3. Add your email under **Audience → Test users**.
4. Add these four variables to `.env` and restart. Generate the key with `openssl rand -base64 32`.

   ```dotenv
   YTU_DRIVE_CLIENT_ID='…'
   YTU_DRIVE_CLIENT_SECRET='…'
   YTU_DRIVE_REDIRECT_URL='https://music.example.com/api/google/callback'
   YTU_DRIVE_TOKEN_KEY='…'
   ```

5. Open **Sync → Google Drive** and select **Connect Google Drive**. The account picture appears in the header once connected.

Music goes into a `ytu` folder on Drive. Set `YTU_DRIVE_FOLDER_ID` to use another folder.

> [!NOTE]
> While the Google app is in **Testing**, Google requires you to sign in again every 7 days. Move the app to **In production** to remove this limit.

## Privacy

- Music, history and settings stay on your machine. ytu has no intermediary server.
- ytu only sees Drive files that it created or that you opened with it (the `drive.file` scope).
- Google tokens are encrypted before they are written to disk. Select **Disconnect Google** to remove the connection; files on Drive stay.

## Troubleshooting

**"Sign in to confirm you're not a bot"**: YouTube wants a signed-in session. Add this line to `~/.config/yt-dlp/config` (Windows: `%APPDATA%\yt-dlp\config.txt`) so `yt-dlp` uses your browser cookies. This applies to the binary, not to Docker.

```
--cookies-from-browser chrome
```

**Members-only or private videos**: ytu cannot download them. Select **Show the original error** for the reason.

## Development

The backend is Go and the interface is plain JavaScript, with no separate build step.

```sh
go build -o ytu .
npm ci && npx playwright install chromium
./scripts/harness gate test
./scripts/harness gate lint
```

The tests need `ffmpeg`. Coverage must reach 90% for Go and for JavaScript separately. Workflow: [.harness/workflow.md](.harness/workflow.md).

## License

MIT.

---

<sub>ytu is an independent project, not affiliated with YouTube or Google. Only download content you have the right to use.</sub>
