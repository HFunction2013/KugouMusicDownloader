# KugouMusicDownloader (`kmd`)

A console CLI written in Go for the **Kugou Concept Edition (lite)** API. It can
log in to a Kugou account, claim the free daily Concept VIP reward, search for
music, download songs / playlists / MVs, and decrypt `.kgm` / `.kgma` / `.vpr`
files using bundled [Unlock Music](https://git.unlock-music.dev/um/cli) KGM
decryption code.

The API implementation is based on
[MakcRe/KuGouMusicApi](https://github.com/MakcRe/KuGouMusicApi) (lite platform),
ported to Go with the same signing, encryption, and endpoint behavior.

> For personal study and backup of music you are entitled to access. Respect
> copyright laws and Kugou's terms of service. This project is not affiliated
> with Kugou.

## Features

- Concept Edition (lite) request signing, MD5/AES/RSA encryption, device
  registration (`RegisterDev`), and persistent session/device config
- Login with QR code, SMS verification code, or username/password; token refresh
- Free daily Concept VIP claim and monthly claim record; automatic daily claim
  plus Concept VIP upgrade on login, GUI startup, and logged-in CLI commands
  (once per account per day, persisted in the config)
- Search songs, playlists, albums, artists, MVs, lyrics, and hot keywords
- Download songs with quality selection (`128` / `320` / `flac` / `high` / VIP
  qualities), automatic fallback, and privilege checks
- Search, download, and decrypt Kugou lyrics: lyric candidates from
  `lyrics.kugou.com`, KRC (XOR + zlib) decryption to readable text/LRC, and
  `--lyric` to save lyrics alongside downloaded songs/playlists
- Download playlists (paginated track fetch, optional subdirectory, skip/free
  filtering, resume by skipping existing files, short share-link resolution such
  as `https://t1.kugou.com/...`, optional `.m3u8` output, and configurable
  parallel track downloads)
- Portable mode (`kmd portable on|off|status`): moves the login config and
  `settings.ini` next to the executable so copying the binary/folder to another
  device preserves login state
- `settings.ini` with configurable playlist download threads (1-64, default 4)
  and a persistent default download quality (`auto` by default, or `128`,
  `320`, `flac`, `high`, `super`, `viper_clear`, `viper_tape`, `viper_atmos`,
  `multitrack`), editable via `kmd settings threads <N>`,
  `kmd settings quality <value>`, or the GUI settings tab
- Download MVs by hash or by song (`--song <album_audio_id>`) with resolution
  selection
- KGM decryption via bundled Unlock Music `algo/kgm` decoder (KGM v3/v5, with
  optional KGG database for v5), automatic decryption of downloaded KGM files
- Local web GUI (`kmd gui`): tabbed pages (歌曲搜索 / 歌单下载 / 下载任务 /
  设置) instead of vertically stacked sections; QR/phone/password login, song
  search with candidate list, click-to-preview streaming, one-click jobs for
  song + lyrics, MV, or all three at once, and a playlist panel with
  search/load, paged full track preview, sequential playlist playback with
  click-to-jump, per-track preview/download buttons, one-click full playlist
  download, and optional player-compatible `.m3u8` playlist output, with live
  per-job logs
- JSON output mode for scripting where supported

## Build

Requires Go 1.23+.

```bash
go build -o kmd ./cmd/kmd
# or
go install github.com/HFunction2013/KugouMusicDownloader/cmd/kmd@latest
```

The source code of `unlock-music.dev/cli` and `unlock-music.dev/mmkv` used for
KGM decryption is bundled under `third_party/` and wired in via `replace`
directives in `go.mod`. It was obtained from the Unlock Music Go module
(`unlock-music.dev/cli v0.2.12`), which is published from their own Git server
`git.unlock-music.dev`; the module cache was used because direct git access from
this environment is behind a Cloudflare challenge.

## Quick start

```bash
# 1. Log in (QR code is the default)
./kmd login qr
# or SMS code login: sends an SMS unless --code is given
./kmd login phone 13800138000
./kmd login phone 13800138000 --code 123456
# or username/password
./kmd login password <username> <password>

# 2. Check account and claim the free Concept VIP
./kmd whoami
./kmd vip status
./kmd vip claim
./kmd vip days

# 3. Search
./kmd search 海阔天空
./kmd search --type special 粤语
./kmd hot

# 4. Download
./kmd download <hash> --album-id <album_id> --album-audio-id <album_audio_id> --out ./music --lyric
./kmd download-playlist collection_3_1532356915_1145_0 --limit 5 --out ./music --lyric
./kmd download-playlist https://t1.kugou.com/4OOGR93G8V2 --out ./music --lyric --m3u
./kmd download-mv --song <album_audio_id> --resolution 720p --out ./music

# 5. Lyrics: search, download + decrypt, decrypt local KRC files
./kmd lyric search 海阔天空
./kmd lyric download 海阔天空 --out ./music
./kmd lyric decrypt song.krc --out ./music --remove-source

# 6. Decrypt local KGM files
./kmd decrypt song.kgm --out ./decrypted --remove-source

# 7. Portable mode, download threads and default quality
./kmd portable on                # move config + settings.ini next to the executable
./kmd portable off               # move them back to the per-user config directory
./kmd portable status
./kmd settings show              # show config/settings paths, portable state, threads, quality
./kmd settings threads 8         # or: ./kmd threads 8 (default 4, range 1-64)
./kmd settings quality flac      # default quality for download / download-playlist / GUI

# 8. Or use the local web GUI
./kmd                            # no arguments: print CLI help
./kmd gui --out ./downloads
```

## Global flags

```
--config <path>    Session/device config file
                   (default: $XDG_CONFIG_HOME/kugou-music-downloader/config.json,
                   or ~/.config/...; env KMD_CONFIG is also supported)
--timeout <sec>    HTTP timeout for API requests (default: 30)
--debug            Print HTTP debug logs to stderr
--kgg-db <path>    KGG database for KGM crypto v5 decryption
-h, --help         Show help
-v, --version      Show version
```

## Commands

### Login and account

| Command | Description |
| --- | --- |
| `kmd login [qr] [--wait 180s]` | Render a QR code in the terminal and poll until scanned/confirmed. |
| `kmd login phone <mobile> [--code N]` | Send SMS code (if `--code` omitted) and log in. |
| `kmd login password <user> <pass>` | Log in with account/password (v9 endpoint). |
| `kmd login refresh` | Refresh the saved token (v5 token endpoint). |
| `kmd logout` | Clear the local login session (keeps device identity). |
| `kmd whoami [--json]` | Show session info and fetch account details (`UserDetail`). |
| `kmd config` | Show config path, device identity, portable state, and settings. |
| `kmd portable on\|off\|status` | Toggle portable mode. `on` moves the login config and `settings.ini` next to the executable; `off` moves them back. |
| `kmd settings [show]` | Show config/settings paths, portable state, download threads, and default quality. |
| `kmd settings threads <N>` / `kmd threads <N>` | Set playlist download threads (1-64, default 4) in `settings.ini`. |
| `kmd settings quality <value>` | Set the default download quality (`auto`, `128`, `320`, `flac`, `high`, `super`, `viper_clear`, `viper_tape`, `viper_atmos`, `multitrack`) in `settings.ini`. |

`login`, `whoami`, `logout` accept `--json` where listed in command output.
After a successful login the session (token, userid, VIP token, t1, etc.) is
saved to the config file with `0600` permissions.

### Free Concept VIP

| Command | Description |
| --- | --- |
| `kmd vip status [--json]` | Show Concept VIP state, reward availability, and union VIP info. |
| `kmd vip auto [--day YYYY-MM-DD] [--force] [--json]` | Claim today's free listen-song VIP and upgrade it to Concept VIP (MoeKoeMusic-style auto claim). |
| `kmd vip claim [--day YYYY-MM-DD] [--upgrade] [--json]` | Claim the free daily listen-song VIP reward; `--upgrade` also calls the upgrade reward endpoint. |
| `kmd vip days [--json]` | List days claimed in the current month. |

Like MoeKoeMusic, the daily reward is claimed automatically after login, when
the GUI starts with a saved session, and before logged-in download/search/vip
commands. The flow calls `receive_vip_listen_song` for today's date (China
Standard Time), waits 500 ms, then calls `upgrade_vip_reward`. Error code
`131001` means today's reward was already claimed and is treated as success.
The completion date is stored as `last_vip_claim_day` in the config file so
automatic claiming runs at most once per account per day; `kmd vip auto --force`
retries manually. Auto-claim notices go to stderr so `--json` output stays
clean.

VIP API calls automatically refresh the user auth via `UserVerify` when needed.

### Search

```bash
kmd search [--type song|special|album|author|mv|lyric] [--page 1] [--pagesize 20] [--tag TAG] [--json] <keywords...>
kmd hot [--json]
```

Song search prints hash, song name, singer, album, album id, album audio id and
available quality hints so the values can be passed to `download`.

### Download songs

```bash
kmd download [flags] <hash>
```

Flags:

- `--album-id <id>`, `--album-audio-id <id>` (alias `--audio-id`) — required
  for privilege/cover metadata; song URL can also work with hash alone when
  not restricted.
- `--quality auto|128|320|flac|high|super|viper_clear|viper_tape|viper_atmos|multitrack`
  (default: the `quality` value in `settings.ini`, initially `auto`). `auto` prefers free/highest obtainable quality; when logged
  in with Concept VIP it also allows `concept`-only quality, but never
  auto-selects `suvip`-only quality. Explicit qualities fall back to lower
  qualities unless `--strict` is set.
- `--name <base>` output filename base; default is `Singer - Song` (per
  privilege metadata).
- `--out <dir>` / `-o <dir>` output directory (default `.`).
- `--keep-kgm` keep encrypted source file if the downloaded file is KGM and
  gets auto-decrypted.
- `--lyric` download lyrics alongside the song (saved as `<song base>.lrc`).
- `--lyric-format lrc|krc` lyric format to request (default `lrc`, standard
  line-timed LRC; `krc` downloads and decrypts KRC text automatically).
- `--lyric-raw` with `--lyric-format krc`: keep the raw encrypted `.krc`
  instead of decrypting to `.lrc`.
- `--overwrite`, `--quiet`, `--json`, `--free-part`, `--strict`.

Workflow: `PrivilegeLite` → choose quality → `SongURLAuthMerge`
(`/v1/authorization` + `/tracker/v5/url` with auth via `/v1/user_verify`) →
download with optional backup URL → auto decrypt if file is KGM. Trial clips
(< 200 KB non-128k) are skipped in favor of other candidates.

### Download playlists

```bash
kmd download-playlist [flags] <playlist-id-or-url>
```

Flags: `--quality` (default: `settings.ini` quality, initially `auto`),
`--out <dir>` / `-o`, `--page-size 100`, `--start 1`,
`--end N`, `--limit N`, `--list` (list tracks only), `--flat` (do not create a
playlist-named subdirectory), `--threads <N>` (parallel workers; 0 uses
`settings.ini`, default 4, range 1-64), `--overwrite`, `--keep-kgm`, `--strict`,
`--json`, `--m3u` (also write a player-compatible `.m3u8` playlist file beside
the songs), `--lyric`, `--lyric-format`, `--lyric-raw`.

The playlist ID may be a raw `collection_...` identifier, share text, or a
Kugou playlist URL/short link such as `https://t1.kugou.com/4OOGR93G8V2` (short
links are resolved by following redirects to the `collection_...` ID). Each
track is processed through the same download pipeline; existing files are
skipped unless `--overwrite`. Outcomes and M3U8 entries keep playlist order
even when downloads run in parallel.

### Download MVs

```bash
kmd download-mv [flags] [hash]
kmd download-mv --song <album_audio_id> [--index N] [--resolution 1080p|720p|540p|480p|360p]
```

Flags: `--song`, `--index`, `--resolution`, `--name`, `--out`/`-o`, `--json`,
`--quiet`. When `--song` is given, the CLI resolves MVs via
`/kmr/v1/audio/mv` and fetches the best matching video detail; otherwise pass an
MV hash directly.

### Lyrics (download and decryption)

Kugou lyrics are served by `https://lyrics.kugou.com`:

- `lyric search` queries `/v1/search` (lite `appid`/`clientver`, clear default
  params, Android-signed) and prints official + UGC candidates with `id`,
  `accesskey`, singer/song, duration, language, and format hints. Search can use
  keywords, `--hash`, `--album-audio-id`, and `--duration` (ms).
- `lyric download` queries `/download`, receives base64 content, and decrypts
  KRC (`krc1` magic: 4-byte header, repeating 16-byte XOR key, zlib inflate)
  into UTF-8 KRC text (keeps word-level `<offset,duration,0>` timing tags).
  By default it requests KRC and saves the decrypted text as `.lrc`; pass
  `--raw` to keep the encrypted `.krc`, `--format lrc` to request standard
  line-timed LRC from upstream, or `--stdout` to print the lyric directly. You
  can pass keywords, or specify a candidate directly with `--id` +
  `--accesskey`.
- `lyric decrypt` decrypts local `.krc` files (or directories) to `.lrc`.
- Automatic lyric lookup during song/playlist downloads validates candidates by
  song title, singer, and duration, retries with looser keyword searches when
  needed, and never saves an unrelated song's lyric. Playlist downloads use the
  track's `mixsongid` (`album_audio_id`) so lyrics and MVs resolve to the right
  song.
- `kmd decrypt` auto-detects `.krc` files as well as KGM/VPR audio files.

```bash
# Search candidates (prints id/accesskey)
kmd lyric search --hash <hash> --album-audio-id <id> BEYOND 海阔天空

# Download and decrypt using search
kmd lyric download BEYOND 海阔天空 --hash <hash> --album-audio-id <id> --out ./music

# Download a specific candidate
kmd lyric download --id 347456961 --accesskey <accesskey> --out ./music --name "BEYOND - 海阔天空"

# Keep the encrypted file or print decrypted text
kmd lyric download 海阔天空 --raw --out ./lyrics
kmd lyric download 海阔天空 --stdout

# Decrypt local KRC files
kmd lyric decrypt lyrics/ --out ./lyrics-lrc
```

### Local web GUI

```bash
kmd                                      # no arguments: print CLI help
kmd gui [--addr 127.0.0.1:8765] [--out <dir>] [--no-open]
```

Running `kmd` with no arguments prints the CLI help. Release archives also
include `kmd-gui.bat` on Windows and `kmd-gui.sh` / `kmd-gui.command` on
Linux/macOS as one-click launchers that explicitly run `kmd gui`.

Starts a self-contained local web UI (Go `net/http` backend plus an embedded
single-page HTML/JS frontend; no external CDN or network assets). The browser
opens automatically unless `--no-open` is given. Flags:

- `--addr` — listen address (default `127.0.0.1:8765`; bound to localhost only)
- `--out` / `-o` — download directory (default `./downloads`)
- `--no-open` — do not launch the browser

What it does:

- **Tabbed pages**: the main workspace uses embedded tabs (歌曲搜索 / 歌单下载 /
  下载任务 / 设置) so only the active page is visible instead of stacking every
  panel vertically. Creating a download job switches to the 下载任务 tab, and
  the tab badge shows the number of active jobs.
- **Login**: QR code login (QR rendered from `rsc.io/qr`, polled
  automatically), SMS verification code, or username/password. The page shows
  the logged-in nickname and VIP type, and can log out.
- **Search**: type a song/artist keyword and get a candidate list with
  singer, album, duration, and free/VIP badge.
- **Preview**: click "试听" on any candidate; the backend resolves the song URL
  and proxies audio with HTTP Range support to the browser's audio player.
- **One-click downloads**: "下载歌曲+歌词" saves the audio file plus decrypted
  `.lrc`; "下载 MV" resolves and downloads the best available MP4; "全部下载"
  runs song + lyrics + MV together. Each request runs as a background job with
  live logs and result paths shown in the page.
- **Playlists**: the "歌单下载" panel searches playlists by keyword or loads a
  playlist link (including short links like `https://t1.kugou.com/...`) /
  `collection_...` ID directly. The track list is fully browsable with prev/next
  paging, each track has 试听 / 下载歌曲+歌词 / 下载 MV buttons like song search
  results, and "试听歌单" plays the whole playlist in order (click any track
  title or 试听 to jump to it; auto-advances to the next track). "下载整个歌单
  （歌曲+歌词）" downloads every track (songs + decrypted lyrics) into a
  playlist-named subdirectory with live progress and a downloaded/skipped/failed
  summary; parallel worker count comes from `settings.ini`. The "生成播放器
  可用的歌单文件（.m3u8）" checkbox (enabled by default) writes an M3U8 playlist
  with relative file names for local players.
- **Settings**: the "设置" tab edits the default download quality (`auto`,
  `128`, `320`, `flac`, `high`, `super`, `viper_clear`, `viper_tape`,
  `viper_atmos`, `multitrack`) and playlist download thread count (1-64,
  default 4), saving both to `settings.ini` and showing the active
  `settings.ini` path (portable-aware). Song and playlist downloads use the
  saved quality automatically without prompting per download; high tiers
  require the corresponding Kugou VIP entitlement.

Downloads use the same pipeline as the CLI (quality fallback, KGM decryption,
lyric decryption, skip-existing). The GUI shares the CLI's config file, so you
can log in from either one. API endpoints are under `/api/*` on the same local
address. Stop the server with `Ctrl+C`.

### Decrypt audio files

```bash
kmd decrypt [--out <dir>] [-o <dir>] [--remove-source] [--json] <file-or-dir...>
```

Uses the bundled Unlock Music `algo/kgm` decoder for `.kgm`/`.kgma`/`.vpr`
files and the built-in KRC decoder (XOR + zlib) for `.krc` lyrics. Detects
files by magic, sniffs audio output format (`.flac`, `.mp3`, `.ogg`, `.m4a`, etc.), and writes
to a unique filename. For KGM crypto v5, pass `--kgg-db <path>` pointing to the
KGG database exported by Kugou PC client (optional). `download` and
`download-playlist` automatically decrypt KGM downloads unless `--keep-kgm`.

## Configuration

The config JSON stores device identity (`guid`, `mid`, `dev`, `dfid`, `mac`,
etc.) and session (`token`, `userid`, `vip_type`, `vip_token`, `t1`, `auth`).
Use `--config` or env `KMD_CONFIG` to override the default path. The file is
created with `0600` permissions, and updated atomically. If the device
fingerprint (`dfid`) is missing, it is registered automatically before song URL
requests so anonymous free-song downloads and previews work.

### Portable mode

By default the config lives in the per-user config directory
(`$XDG_CONFIG_HOME/kugou-music-downloader/config.json` or `~/.config/...`).
`kmd portable on` moves that login config (and `settings.ini` if present) next
to the executable (`<exe-dir>/config.json`), and `kmd portable off` moves them
back. When a `config.json` exists next to the executable, `kmd` automatically
uses it, so copying the binary plus its folder to another device keeps the
login state. Existing destination files are backed up as `*.bak` before being
replaced, and cross-filesystem moves fall back to copy + delete. The settings
file always sits beside the active config:
`<config-dir>/settings.ini`, with contents like:

```ini
[download]
threads = 4
quality = auto
```

The thread count (1-64, default 4) controls parallel playlist/song batch
downloads in both CLI and GUI. Change it with `kmd settings threads <N>` (or
`kmd threads <N>`) or the GUI "设置" tab. The `quality` value is the default
download quality for `download`, `download-playlist`, and GUI download jobs
when no explicit `--quality` flag is passed; change it with
`kmd settings quality <value>` or the GUI "设置" tab.

## Project layout

```
cmd/kmd/                 CLI entrypoint and commands
internal/kugou/          Concept Edition API client (signing, crypto, endpoints, lyrics)
internal/decrypt/        KGM decryption wrapper + built-in KRC lyric decoder
third_party/unlock-music-cli/   Bundled unlock-music.dev/cli source (MIT)
third_party/unlock-music-mmkv/  Bundled unlock-music.dev/mmkv source (MIT)
```

## Testing

```bash
go test ./...
go vet ./...
```

Tests include Node.js-reference crypto test vectors, signature checks, mocked
login/VIP/song-url flows, and KGM v3 round-trip decryption.

## License

MIT — see [LICENSE](LICENSE). Third-party notices are in
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
