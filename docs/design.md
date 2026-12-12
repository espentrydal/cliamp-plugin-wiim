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

1. M1, device control only: transport, volume and now playing, for any
   source. Done.
2. M2, Qobuz hand-off from cliamp's Qobuz provider (users with their own
   Qobuz app key). Done and tested on the device; not yet run end to end in
   cliamp, because cliamp main has no Qobuz provider without a key.
3. M3, URL hand-off for radio and direct HTTP tracks. Done and tested end to
   end in cliamp main.
4. D6-b, browse Qobuz through the device, so that no Qobuz app key is
   needed. Search screen done (see section 6): `alt+f` or
   `cliamp plugins call wiim search`, then play a track, the rest of the
   results, or the whole album from that track.
5. M4, more native services, each after a capture and a test on hardware.
6. M5, release `wiim.wasm` and open a PR to the community plugin list.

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

## 7. Open questions

1. What does cliamp do when the user presses Enter on a track while a send is
   active? Stop local playback, or treat Enter as a send?
2. Should the device follow cliamp's queue edits after a send?
3. Do grouped (multiroom) devices need a leader-only rule?
4. What are the queue size limits on the device?
