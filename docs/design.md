# Design

The plugin makes cliamp a remote control for a WiiM or other LinkPlay
streamer. The streamer fetches and plays the audio. cliamp stays the browser:
its providers find the music, and the plugin hands the music to the device.

Target: cliamp WebAssembly plugin ABI 1 (Go). Older cliamp releases with Lua
plugins are not supported.

## 1. Layers

1. **Device control.** Everything here works for every source, including
   music that someone started from the WiiM Home app, Spotify Connect,
   AirPlay or an input.
   - Transport through UPnP AVTransport: Play, Pause, Stop, Next, Previous,
     Seek.
   - Volume and mute through UPnP RenderingControl.
   - Now playing through GetTransportInfo, GetPositionInfo and GetMediaInfo
     (DIDL-Lite metadata).
2. **Hand-off.** This turns cliamp tracks into something the device plays. Each
   source has an adapter, chosen from the track path:

   | Track path | Adapter | Who fetches the audio |
   |---|---|---|
   | `plugin://qobuz/<id>`, legacy `qobuz://track/<id>` | PlayQueue queue, `Source` Qobuz | The device, with its own Qobuz sign-in |
   | Other services that the device supports natively (Tidal, Amazon, Deezer, ...) | PlayQueue queue with that service's `Source`. Each one needs a capture from the WiiM Home app before it is enabled | The device |
   | `http://` or `https://` audio or a radio stream | AVTransport `SetAVTransportURI`, then `SetNextAVTransportURI` for gapless | The device, from that URL |
   | Local files, and provider tracks that only cliamp can resolve | Not supported: the audio would have to go through the computer | — |

   Spotify cannot be handed off. Use Spotify Connect on the device; the
   device-control layer still works then.
3. **cliamp integration.**
   - Commands and keys: `send` (current list, starting at the current track),
     `pause`, `next`, `prev`, `vol`, `status`.
   - Events keep the device in step when a send is active.
   - A status line shows what the device plays.

## 2. Transport choice

- The UPnP services use plain HTTP on the device's UPnP port (49152 on the
  tested device). cliamp's plugin HTTP host verifies TLS, and the LinkPlay
  `httpapi.asp` uses a self-signed certificate, so the plugin uses UPnP only.
- A WASM plugin has no UDP, so it cannot do SSDP or mDNS discovery. The user
  enters the device address once in the plugin settings. The address must also
  be in `allowed_private_addresses` in `config.toml`. The setup text says this.

## 3. PlayQueue format (from a WiiM Mini, firmware 4.6.833047)

`CreateQueue` takes a `QueueContext` XML document:

```xml
<PlayList>
  <ListName>cliamp</ListName>
  <ListInfo>
    <QueueVersion>2.0</QueueVersion>
    <SourceName>Qobuz</SourceName>
    <TrackNumber>N</TrackNumber>
    ...
  </ListInfo>
  <Tracks>
    <Track1><Id>...</Id><Metadata>DIDL-Lite</Metadata><Source>Qobuz</Source></Track1>
  </Tracks>
</PlayList>
```

Then `PlayQueueWithIndex(QueueName, Index)` starts the queue, with a 1-based
index. The device fills in the stream URL of each track itself, when it plays
that track. Without DIDL metadata, the device shows the title and artist as
"unknow", so the plugin always sends metadata.

## 4. Device behaviour found in testing

1. Right after a source switch (`CreateQueue`, `SetAVTransportURI`), the
   device drops its connections, and the next request can fail with EOF. The
   plugin retries transport errors up to three times, waiting 0.3, 0.6 and
   0.9 seconds.
2. In URL mode the device holds one URL and one next URL (`NrTracks` 1), so
   AVTransport `Next` does nothing. The plugin keeps the sent run, and its
   `next` and `prev` commands play the neighbouring URL. A 5 second timer
   arms the next URL with `SetNextAVTransportURI` when the device moves on.
3. The device shows the DIDL title and artist from the queue metadata and
   from `CurrentURIMetaData`.

## 5. Milestones

1. M1, device control only. Done.
2. M2, Qobuz hand-off from cliamp's Qobuz provider. Done on the device.
3. M3, URL hand-off for radio and direct HTTP tracks. Done.
4. D6-b, search Qobuz through the device. Done (section 6).
5. A1, the WiiM provider (section 7). Done and tested; it replaces the
   plugin's own search screen and the `alt+f` key.
6. Library (0.5.0): WiiM playlists, Most played, albums by plays, album
   queueing from search; Last.fm removed. Done and tested.
7. Format display (0.5.2, cliamp PR #793) and Last queue. Done and tested.
8. Resume (0.6.0): the queue comes back after a quit or a reboot, and
   `on_quit = "keep"`. Done and tested: restore, resume at the stored
   position, keep on `q` and on SIGHUP, and follow on start.
9. M4, more native services, each after a capture and a test on hardware.
10. M5, release `wiim.wasm` and open a PR to the community plugin list.
    Done: v0.5.2 and cliamp PR #794.

## 6. Browsing through the device (D6-b)

Tested on a WiiM Mini, firmware 4.6.833047. The notes of
[wiimscreen](https://github.com/couzinc/wiimscreen) report the same results on
a WiiM Pro.

1. `SearchQueueOnline`, `GetQueueOnline` and `GetUserFavorites` fail with a
   UPnP 501 error.
2. Search works through a queue. `CreateQueue` with a Qobuz `SearchUrl`
   (`track/search?query=...`) and no tracks makes the device run the search
   with its own sign-in. `BrowseQueueEx(name, index, count)` then pages the
   results: track ID, title, artist, album, album ID and cover. The catch is
   that the queue starts playing, so the plugin must mute, pause and restore.
3. `album/get` and `playlist/get` expand to tracks. Favourite albums and the
   list of user playlists do not. Favourite tracks did not expand in our
   test.
4. `GetUserInfo` returns the device's Qobuz credentials without
   authentication. The plugin does not use it, because that would reuse the
   device maker's licensed credentials outside the device.

So keyless browsing covers search, albums by ID and playlists by ID, but not
the user's library lists.

5. A pause sent while the device still loads a queue (state `load`) is lost.
   The plugin keeps the device muted until a pause holds, and stops the
   device if it never does, so a search never plays aloud.

## 7. The WiiM provider (A1)

The plugin registers a cliamp provider. cliamp browses, queues and keeps the
clock; the device plays.

1. `provider.search` and `provider.album_tracks` run a device lookup
   (section 6). Search results list each album once (editions with the same
   title and artist once) as cliamp album entries, then the tracks.
2. `provider.resolve` starts the track on the device, waits until the device
   plays it, reads the length from `GetPositionInfo`, and returns a silent
   8 kHz 8-bit WAV that is 6 seconds longer than the track. The plugin
   generates the bytes in `provider.read`.
3. The device always reaches the end first. A one-second sync timer then calls
   `player.next`, either when the device has moved to the next track of its
   queue, or when it has stopped at the end of the run it holds.
4. `playback.state` (pause and resume), `player.seek`, `playback.stop` and
   `app.quit` are repeated on the device. Leaving the provider's tracks
   pauses the device.
5. The sync timer also compares the clocks and moves cliamp when they differ
   by more than 2 seconds.
6. The library (`library.go`) is one JSON value in cliamp's plugin store:
   WiiM playlists, play counts per track and album, known tracks, and the
   track lists of the last 150 albums. Play counts come from the
   `track.scrobble` event (more than half the track played).
7. `provider.playlists` lists **Most played** (read-only) and the user's
   playlists. `provider.add`, `create`, `remove`, `rename`, `delete` and
   `save` edit them. `provider.albums` lists the albums by plays or by the
   last play.
8. When a track from the last search starts and it is the last track in
   cliamp's queue (Enter in the search results), the plugin adds the rest of
   its album with `queue.add`: the tracks after it, then the ones before it.
   The device gets the whole run at once.
9. At `app.quit` the plugin stores the queue's WiiM tracks, the track that
   plays and the run the device holds with its position (`Session`). At
   `app.start`, when cliamp's queue is empty, it adds the tracks from that
   track on. If the device still plays a track of the stored run, the plugin
   rebuilds the mirror from the stored run, marks the track as followed and
   jumps cliamp to it, so the device is not restarted. Otherwise the next
   start of the first restored track seeks the device to the stored
   position. `on_quit = "keep"` skips the pause at `app.quit`. At
   `app.quit` cliamp's player reports no position, so the plugin stores the
   device's. A seek just after a queue starts can be dropped, so the resume
   seek is checked and repeated. cliamp itself
   restores no queue for a plugin provider.
10. MusicBrainz was tested as an interrupt-free search source (D12-d) and
   dropped: on 2026-12-13 it refused 9 of 15 searches with HTTP 503. Deezer's
   API terms forbid local copies and use with another brand.

Found in testing:

1. The device keeps only its current queue. `BrowseQueueEx` and
   `PlayQueueWithIndex` with an unknown name use the current queue. After a
   lookup the plugin creates cliamp's queue again before it resumes.
2. While a queue loads, `GetPositionInfo` reports positions of the old queue,
   and a seek is lost. The plugin waits for `PLAYING`.
3. The host's `player.seek` takes an offset, not a position.
4. A 1 kHz silent stream made cliamp's clock run too fast; 8 kHz keeps time.
5. Presets (`GetKeyMapping`) carry only a name and a cover, not tracks.

## 8. Open questions

1. Should quitting cliamp also release a WiiM that plays a URL hand-off?
2. Do grouped (multiroom) devices need a leader-only rule?
3. What are the queue size limits on the device?
