# cliamp-plugin-wiim

Play Qobuz on a WiiM (LinkPlay) streamer from
[cliamp](https://github.com/bjarneo/cliamp), with cliamp's own browser, queue
and keys. The WiiM signs in to Qobuz and streams the music itself. No audio
goes through the computer that runs cliamp, and no Qobuz app key is needed.

Status: early development; there is no release yet. See
[docs/design.md](docs/design.md).

## How it works

The plugin is a cliamp provider called **WiiM**. Pick it like any other
provider:

1. Press Ctrl+F to search Qobuz. The WiiM runs the search with its own Qobuz
   sign-in, and the results appear in cliamp.
2. Press `N` and open **By Album** to browse the albums of the last search.
3. Play, pause, seek, skip and queue tracks with cliamp's usual keys.

cliamp plays a silent stream with the length of each track, so it keeps the
clock, the progress bar and the queue. The plugin repeats every change on the
WiiM through UPnP, and moves cliamp on when the WiiM reaches the end of a
track. Stopping or quitting cliamp pauses the WiiM.

Optional: with a Last.fm user and API key in the setup, the provider shows a
**Recently played** list from your Last.fm history. The plugin finds each
track on Qobuz through the WiiM search when you play it.

For radio and other HTTP streams, `alt+w` sends the cliamp queue to the WiiM.

## Requirements

- A WiiM or other LinkPlay device with Qobuz signed in, in the WiiM Home app.
- cliamp 3 (Wasm plugins), on the same local network as the device.
- A working audio output on the computer, for the silent stream.

## Setup

1. Find the device's UPnP address, for example `192.0.2.10:49152`.
2. Add it to `allowed_private_addresses` under `[plugins]` in `config.toml`.
3. Run `cliamp setup plugins.wiim` and enter the address.

## Limits

- A search or an album lookup runs on the device as a queue. The plugin mutes
  the device and puts back what played before, but the music stops for a few
  seconds.
- Your Qobuz favourites and playlists are not available: the device does not
  expose them.
- The WiiM presets cannot be listed: the device does not expose their tracks.

## Tested devices

| Device | Firmware | Result |
|---|---|---|
| WiiM Mini | 4.6.833047 | Search, albums, play, pause, seek, next, end of track, stop, quit and HTTP streams work |
