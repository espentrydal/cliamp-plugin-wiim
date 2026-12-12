# cliamp-plugin-wiim

Use [cliamp](https://github.com/bjarneo/cliamp) as a controller for a WiiM
(LinkPlay) streamer. Browse Qobuz in cliamp, then send the album or playlist
to the WiiM. The WiiM signs in to Qobuz and streams the music itself. No audio
goes through the computer that runs cliamp.

Status: early development. Device control, Qobuz search through the device (no Qobuz app key needed), and hand-off of Qobuz tracks and HTTP streams work; there is no release yet. See [docs/design.md](docs/design.md).

## How it works

1. cliamp lists Qobuz tracks with its Qobuz provider.
2. The plugin reads the track IDs and metadata of the current list.
3. The plugin builds a queue on the WiiM through the WiiM's UPnP `PlayQueue`
   service, with `Source` set to Qobuz, and starts it.
4. The WiiM gets the stream URLs from Qobuz with its own Qobuz sign-in, and
   plays the music.
5. Transport, volume and now-playing go through the WiiM's UPnP and HTTP APIs.

## Requirements

- A WiiM or other LinkPlay device with Qobuz signed in, in the WiiM Home app.
- cliamp with the Qobuz provider signed in.
- cliamp and the WiiM on the same local network.

## Tested devices

| Device | Firmware | Result |
|---|---|---|
| WiiM Mini | 4.6.833047 | Control, Qobuz queue (the device resolves the streams, 24-bit/96 kHz) and HTTP streams work |
