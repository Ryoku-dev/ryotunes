# Security and privacy

Ryotunes handles account sessions, local media paths and playback URLs. Do not attach its data directory, database, credentials or raw logs to a public report.

## Stored data

| Purpose | Default path |
|---|---|
| Library, settings, history, provider sessions and downloads | `~/.local/share/dev.ryoku.ryotunes/` |
| Playback cache | `~/.cache/dev.ryoku.ryotunes/audio/` |
| User palette files | `~/.config/ryotunes/` |
| State and diagnostics | `~/.local/state/ryotunes/` |
| Runtime socket | `$XDG_RUNTIME_DIR/ryotunes/` |

The corresponding absolute `XDG_DATA_HOME`, `XDG_CACHE_HOME`, `XDG_CONFIG_HOME` and `XDG_STATE_HOME` values take precedence. Ryotunes ignores relative XDG paths.

Application directories are created with mode `0700`. The SQLite database and atomically written private files use mode `0600`.

Provider credentials include:

- `spotify/credentials.json` and `spotify/device.id` under the data directory;
- YouTube session cookies and delegated identity values in private SQLite settings rows;
- SoundCloud and Tidal session data in private SQLite settings rows;
- the Subsonic server address, username, salt and token in a private SQLite settings row;
- the Last.fm session key in a private SQLite settings row.

Sign out of an affected provider and revoke its session before sharing a report about credential exposure.

## Browser cookie import

YouTube Music and SoundCloud sign-in can read eligible Firefox-family and Chromium-family cookie stores. Ryotunes does not open the browser's live SQLite database for queries. It copies the database and its SQLite sidecars into a temporary `0700` directory, creates the copies with mode `0600`, opens the copy in read-only mode and removes the temporary directory when the read ends.

The import selects only cookies for the requested service. It does not write to a browser profile.

## Subsonic servers

The Subsonic API signs requests with `MD5(password + salt)`. Ryotunes does not
store the password, but the stored salt and token together still sign in to that
server, and MD5 does not protect a weak password from someone who obtains them.
Use a password unique to that server.

The server address must be HTTPS with a certificate the system trusts, or be on
this computer. Settings has Allow HTTP for Subsonic, off by default, for a
server without HTTPS. With it on, anyone who can read the network sees what is
played and can reuse the sign-in token. Redirects are not followed.

An alternative address receives the same sign-in, under the same HTTPS rule. The
main address is tried first, so away from home a plain-HTTP main address sends
the sign-in to whatever answers there; use HTTPS for both where you can.

Watch history controls whether plays are reported to the server.

mpv and the interface fetch audio and covers from `ryotunesd` on `127.0.0.1`,
behind a random path, so the server's token-bearing addresses are not saved with
tracks or shared.

Where the server offers the OpenSubsonic `formPost` extension, the token is sent
in the request body, which access logs do not record. Without it, audio and
cover requests carry the token in the address, so protect that server's and its
proxy's logs.

## Spotify's own player

Spotify is withdrawing the audio keys Ryotunes plays with. For an account it
refuses them to, `ryotunesd` runs Spotify's web player in a Chromium without a
window. That Chromium has one job, and is closed off to match:

- It starts only when a Spotify song needs it, and closes ten minutes after the
  last one. It never outlives the daemon.
- It can reach Spotify's own hosts and nothing else. Every other name fails to
  resolve inside it, so trackers do not load and a page that was tampered with
  has nowhere to send a session.
- Ryotunes talks to it over a private pipe. There is no debugging port for
  other programs to connect to.
- Chromium's sandbox stays on. Ryotunes has no option to turn it off, and does
  not play when Chromium cannot use it.
- Extensions, sync, downloads, notifications and graphics are off.
- It has its own profile, `spotify/player/` in the data directory, mode `0700`.
  It never opens the profile of a browser you use, and reads no cookies from one.

You sign in to Spotify once, in Ryotunes. The player gets its own session from
that sign-in through a single-use address Spotify issues, the way Spotify's
desktop app opens a browser already signed in. The address is never logged.
Signing out of Spotify in Ryotunes closes the player and deletes its profile.

The first song downloads Widevine, the copy protection Spotify requires, from
Google. A separate Chromium run does that before any session exists in the
profile. The songs stay encrypted: Ryotunes never sees their keys or audio.

## Spotify query hash registry

Spotify browse queries carry a persisted query hash. The daemon refreshes its
hash table from a third-party Cloudflare worker,
`billowing-resonance-da83.johnwatson.workers.dev`, when the cached table is
older than 24 hours or a query fails. Like any HTTP request this exposes the
user's IP address and request timing to the worker; on a retry it also
receives the failing hash as a `?stale=` parameter. The registry's table
maps each hash to an operation, so the failing hash tells the worker which
query failed (an album page, a download's track lookup) and when. It never
receives tokens, account data or library content. The table is cached in
`spotify/pathfinder.json` (mode `0600`) and built-in defaults cover the common
operations when the registry is unreachable or lacks an operation. Set
`RYOTUNES_SPOTIFY_HASH_REGISTRY=off` to never contact the registry; Spotify
then runs on the cached and built-in hashes until Spotify rotates them.

The daemon runs as the systemd user unit `ryotunesd.service`, which does not
inherit variables exported in a shell or profile. Set the off switch for the
unit with `systemctl --user edit ryotunesd.service`, adding:

```ini
[Service]
Environment=RYOTUNES_SPOTIFY_HASH_REGISTRY=off
```

then run `systemctl --user restart ryotunesd`. A
`~/.config/environment.d/ryotunes.conf` file with the same
`RYOTUNES_SPOTIFY_HASH_REGISTRY=off` line works too; the name must end in
`.conf`, and the user manager reads it only at login or on
`systemctl --user daemon-reload`, so reload (or log out and back in) before
restarting the daemon.

## Reports and logs

`ryotunes-diagnostics` reports package, system, runtime and dependency state without including logs, account data, tokens, local paths, hostnames or network endpoints.

The daemon log can contain provider errors and local context. Review and sanitize it before sharing. The packaged data-directory log is:

```text
~/.local/share/dev.ryoku.ryotunes/logs/ryotunesd.log
```

## Reporting a vulnerability

Do not open a public issue containing a credential, session token, private media path or unredacted log. Use GitHub's private vulnerability reporting for `ryoku-dev/ryotunes` when available. Include the affected version, a minimal reproduction, the expected boundary and the observed result. Revoke exposed credentials first.
