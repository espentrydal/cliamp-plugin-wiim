# cliamp-plugin-wiim

Play Qobuz on a WiiM (LinkPlay) streamer from
[cliamp](https://github.com/bjarneo/cliamp), with cliamp's own browser, queue
and keys. The WiiM signs in to Qobuz and streams the music itself. No audio
goes through the computer that runs cliamp, and no Qobuz app key is needed.

Status: early development. See [docs/design.md](docs/design.md).

## How it works

The plugin is a cliamp provider called **WiiM**. Pick it like any other
provider, and use cliamp's usual keys.

1. Press Ctrl+F to search Qobuz. The WiiM runs the search with its own Qobuz
   sign-in. The results list albums first, then tracks.
2. Build a playlist first, then play it:
   - Press `p` on a track to add it to a WiiM playlist, or pick
     **+ New Playlist...** to make one. Press Ctrl+R in the provider pane to
     see a new playlist.
   - Or press `a` to append tracks to the queue. With `keep_search_open = true`
     in `config.toml`, the results stay open. When nothing plays, the first
     `a` starts playback. To keep the queue as a cliamp playlist, press `p`
     to open the playlist manager, then `w`.
3. Open a playlist and press Enter on a track. It plays, and the rest of the
   list follows.
4. **Most played** is a playlist of the tracks you played most. A track
   counts when you leave it after more than half its length.
5. **Last queue** holds the WiiM tracks of the queue when cliamp last quit.
   When cliamp starts with an empty queue, the plugin puts that queue back
   from the track that played. If the WiiM still plays a track of it,
   cliamp follows that track without restarting it. Otherwise the next play
   goes on where you quit. This also works after a reboot and with
   `cliamp --daemon`.
6. Press `N` and open **By Album** for your albums, sorted by plays or by the
   last play (`s` changes the sort).
7. Press Enter on a search track to play it on its own: the plugin queues the
   rest of its album after it, in album order, with the tracks before it
   last.

cliamp plays a silent stream with the length of each track, so it keeps the
clock, the progress bar and the queue. The plugin repeats every change on the
WiiM through UPnP, and moves cliamp on when the WiiM reaches the end of a
track. Stopping cliamp pauses the WiiM. Quitting pauses it too, unless you
set `on_quit = "keep"` under `[plugins.wiim]`: the WiiM then plays on
through the queue it holds, and the next start of cliamp follows it.

The now-playing line shows the format that the WiiM reports for the track,
for example `96 kHz · 3189 kbps`, in place of the format of the
silent stream. This needs a cliamp with `player.set_stream_format`; an older
cliamp shows the silent stream's format.

The plugin keeps its playlists, play counts and album track lists in cliamp's
plugin store, on the computer.

For radio and other HTTP streams, `alt+w` sends the cliamp queue to the WiiM.

## Requirements

- A WiiM or other LinkPlay device with Qobuz signed in, in the WiiM Home app.
- cliamp 3 (Wasm plugins), on the same local network as the device.
- A working audio output on the computer, for the silent stream.

## Setup

1. Install the plugin: `cliamp plugins install espentrydal/cliamp-plugin-wiim`.
   The repository root holds the built `wiim.wasm`.
2. Find the device's UPnP address, for example `192.0.2.10:49152`.
3. Add it to `allowed_private_addresses` under `[plugins]` in `config.toml`.
4. Run `cliamp setup plugins.wiim` and enter the address.

## Limits

- A search, or the first look at an album, runs on the device as a queue. The
  plugin mutes the device and puts back what played before, but the music
  stops for a few seconds. Build the playlist before you play it. An album
  that the plugin has seen before opens without a lookup.
- Starting a search track with `a` when nothing plays also queues its album:
  the plugin cannot tell it from Enter.
- Your Qobuz favourites and playlists are not available: the device does not
  expose them.
- The WiiM presets cannot be listed: the device does not expose their tracks.

## Tested devices

| Device | Firmware | Result |
|---|---|---|
| WiiM Mini | 4.6.833047 | Search, albums, playlists, most played, album queueing, play, pause, seek, next, end of track, stop, quit and HTTP streams work |
