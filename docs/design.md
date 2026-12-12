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

## 4. Milestones

1. M1, device control only: transport, volume and now playing, for any source.
2. M2, Qobuz hand-off: send the current list, with metadata, and start at the
   current track.
3. M3, URL hand-off for radio and direct HTTP tracks, with gapless next-URI.
4. M4, more native services, each after a capture and a test on hardware.
5. M5, release `wiim.wasm` and open a PR to the community plugin list.

## 5. Open questions

1. What does cliamp do when the user presses Enter on a track while a send is
   active? Stop local playback, or treat Enter as a send?
2. Should the device follow cliamp's queue edits after a send?
3. Do grouped (multiroom) devices need a leader-only rule?
4. What are the queue size limits on the device?
