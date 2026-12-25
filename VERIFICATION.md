# Stock TG5040 preview 0.2.4

**Version 0.2.4 has only been tested offline during development.** A tester reported that 0.2 paired and streamed briefly before a control timeout. The precise missing message on that device is unknown. No reference program, reference script, firmware executable or ARM64 codec was run for this update.

## Gamepad setup in 0.2.4

A tester reported a gamepad setup timeout with the PC screen visible and no input. The earlier build reproduced it in simulation when Steam requested input and acknowledged a neutral report while separate setup receipts were missing. The specific missing message on the device is unknown.

The client tracks successful setup replies for the current open device. A protected start or refresh request can retire them. For a response sent after subscription, the client can send a fresh sample and use a matching later controller receipt as evidence of progress. These rules do not clear explicitly rejected replies or acknowledge button input. The [HID message definitions](https://github.com/SteamTracking/Protobufs/blob/master/steam/steammessages_hiddevices.proto) identify the commands and device fields. The recovery behavior is a client policy.

The local menu translates A and B on the reported stock layout. Offline tests exercise the physical button mapping separately from the full report sent to Steam. Verify the menu, ten seconds of idle playback, and a single D-pad press and release on hardware.

## Controller receipts in 0.2.3

A tester reported a controller timeout before touching the controls, with 20 matched ACKs, zero NACKs and zero bare ACKs. The counters alone cannot identify the missing packet. A simulation reproduced that display by withholding the receipt for an initial neutral report.

The client takes a fresh full sample after 160 ms without a receipt. A newer acknowledged full sample can supersede an older one unless the host explicitly rejected the older packet. This does not establish whether the host processed each intermediate input. Before any active input, a missed neutral receipt can expire after bounded retries only with fresh frames and additional matched ACKs. Small center readings are filtered in streamed controls (up to 1024 for sticks and 256 for triggers). Unconfirmed presses and releases keep their short deadline.

The offline tests include 12 seconds of idle playback with no controller receipts, recovery on first input, delayed and reordered replies, packet ID rollover, explicit negative replies, interrupted input and unconfirmed releases. On the handheld, leave the stream idle for ten seconds, then check a D-pad tap and release in the menu.

## Decoder startup in 0.2.2

The old card permissions message covered every process startup failure. The actual cause on the handheld is unknown. When the worker cannot execute from the card or read its libraries, the client can retry with three read-only, sealed Linux memory files. The program comes from /proc/self/exe. Library hashes are checked before handoff and checked again by the unprivileged worker. The fallback takes roughly 10 MiB of additional memory. A temporary resource shortage gets one delayed retry on the direct path. Privilege failures remain fatal.

Windows tests cover retry decisions, bounds, changed file content and diagnostic privacy. The ARM64 build still needs a physical test of process startup, file seals, library loading and playback. Test the Y button on Device check before pairing.

## Control timeouts in 0.2.1

With setup replies delivered but separate setup and keepalive acknowledgements suppressed, the 0.2 client stopped after 840 ms in a virtual-clock test. The new client completed 12 simulated seconds with fresh presentation events. This test models the display and uses no real decoder. Other tests exercise delayed ACKs after repeated NACKs, mismatched and damaged receipts, stalled presentation and missing controller acknowledgements. A live session is needed to verify what Steam actually sends.

## Changes since the first preview

| Area | Change | Remaining check |
| --- | --- | --- |
| Frozen or interrupted video | The renderer records successful presentations with a monotonic clock. The sender independently checks freshness. A 350 ms stall, lost focus, sleep notification, host lock, video stop or exit gesture invalidates queued frames and resets controls. Resuming requires a new picture and neutral controls. | In a supervised trial check actual suspend and wake, interrupted Wi-Fi and PC lock. A disconnected PC may never receive a final neutral report. |
| Session and media | Only direct UDP is offered. The selected private host must be on a local subnet. Session IDs, mandatory CRC32C, packet limits, channel assignments and negotiated formats are checked. The network prompt defaults to cancel. | Confirm the host supplies these checksums, IDs and negotiated values. Stricter handling may reject incompatible Steam versions. |
| Native code | A separate decoder process gets bounded media over pipes. A root launch switches the worker to UID and GID 65534 with no supplementary groups. It checks privileges, uses no-new-privileges on the decoding thread, limits file descriptors and disables core dumps. Worker startup and requests have time limits. | Verify the card allows unprivileged execution and library reads. Check real-time throughput, latency and memory pressure on the device. |
| Reliability | Early continuations are held provisionally without ACK. Accepted data and recognized duplicates receive ACKs. Matching setup replies retire the associated requests. Only the first NACK accelerates a retry. Setup retries back off to 160 ms. A keepalive can expire while frames are freshly presented. Input reports keep their short retry limit. Unsafe retries and missing controller acknowledgements end the session. | Test loss, jitter and reconnection on the actual network. |
| Handheld input | Joystick hat directions use separate IDs. Raw mapping allows skipping L2, R2 and Menu. Select and Start have a short chord recognition delay. Four simultaneous buttons provide a separate local exit gesture. | Confirm stock button order, analog centers, system hotkeys and both ways to disconnect. |
| Boot and integrity | The build sets Unix modes, verifies each ZIP member, embeds the program digest in the launcher and builds a PIE executable with RELRO and immediate binding. The launcher resets library search paths, checks the app hash and records only a fixed status. The app loads SDL from the stock directory. | Check menu launch and return twice, including a reboot. A ZIP cannot override card mount restrictions. |
| Offline playback | The Y check uses original red and blue baseline H.264 IDR frames and an Opus silence frame. It checks plane sizes and color samples before presentation. | Watch both colors on the real screen and listen to the separate left and right tone test. |

## What the tests establish

The 39 Windows tests passed, including repeated shuffled runs. Statement coverage for the main package was 66.9% on Windows. The suite runs the menu, pairing, stream authorization and UDP session loops using scripted input and in-memory peers. The message fixtures include hand-written wire bytes checked against the [discovery schema](https://github.com/SteamDatabase/Protobufs/blob/master/steam/steammessages_remoteclient_discovery.proto) and [stream schema](https://github.com/SteamDatabase/Protobufs/blob/master/steam/steammessages_remoteplay.proto). Some fixtures use the client's own serialization and protection routines. They cannot establish live compatibility. Linux-specific code was cross-compiled and vetted.

The two 160 × 96 video fixtures were generated locally with FFmpeg using solid colors, libx264 baseline, zero latency, one frame and removal of SEI metadata. Independent FFmpeg decoding produced Y/U/V values of 81/90/240 and 41/240/110. The in-memory pipe test uses a stub decoder. The actual OpenH264 and Opus checks run on the handheld when Y is pressed.

Static comparison with the [official v1.1.1 TG5040 update](https://github.com/trimui/firmware_smartpro/releases/tag/v1.1.1) found the AArch64 interpreter, glibc 2.33, all 40 requested SDL symbols and the imported names from the main program and both codecs. The archive's SHA-256 matched the release metadata. This comparison does not resolve live loader behavior, firmware overlays, device ownership or graphics acceleration.

## Security limits

The legacy direct UDP media protocol supported here has no verified per-packet authentication mode for both audio and video. A checksum detects corruption. It cannot establish the sender's identity. Adding a private packet format would require a corresponding host change. Use a trusted isolated network only. The client requires proof during pairing, retains authorization only in memory and checks protected control bodies separately.

The stock v1.1.1 kernel configuration inspected in the update has seccomp and namespaces disabled. The low-privilege process separates decoding from credentials and session state. It can still use OS resources accessible to its account, including network access. The main UI retains the stock launcher's privileges. Anyone able to rewrite both the program and launcher on the card can replace the digest too. Compare the ZIP against an independently retained hash and keep control of the card.

Keep default power management. No permanent CPU, sleep, wireless or system changes are made. No public binary release is attached to this source preview.
