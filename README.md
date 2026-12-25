# Remote Play for the TrimUI Smart Pro

**Personal preview 0.2.4 · original TG5040 · stock Linux**

[Build instructions](#build-and-verification) · [Device check](check.png) · [Settings](settings.png) · [Host selection](hosts.png)

This independent client targets Steam Remote Play on a trusted home network. Steam on your PC handles pairing and hosting. The client needs no Sunshine, Moonlight, Flatpak, firmware replacement or additional PC service.

**Experimental source preview.** A tester reported successful pairing and brief streaming on 0.2, followed by a control timeout. Version 0.2.1 addressed a matching failure in offline tests. After a decoder launch failure was reported, 0.2.2 added a restricted in-memory fallback and startup diagnostics. Version 0.2.3 addresses a controller timeout reported before any button was pressed. Version 0.2.4 handles missing gamepad setup receipts when Steam has advanced to input reporting. The updated behavior needs a hardware trial. This is an unofficial project. No installable release is published here.

![Home screen rendered by the Windows preview harness](home.png)

### Readiness

Static inspection of TrimUI's [TG5040 v1.1.1 image](https://github.com/trimui/firmware_smartpro/releases/tag/v1.1.1) found the requested loader, glibc 2.33 and all 40 SDL2 functions looked up by this client. The launcher now sets explicit stock library paths. Other firmware revisions and card mount permissions may differ. The Windows tests use simulated messages and stubbed hardware.

The client sends neutral controls on a stale picture, loss of focus, host lock or video stop. The user must release the controls after a fresh frame. This works in simulation. The direct UDP media path still lacks independent packet authentication. Use an isolated, trusted network for a future supervised trial and keep personal accounts out of early testing. See [security changes and remaining checks](VERIFICATION.md).

## Install and check the device

When upgrading from 0.2, back up the app, then merge the new package into the existing folder. Replace the packaged files together, including `launch.sh` and `bin/remoteplay`. Keep `preferences.json`. Pair again after restarting. On the tested stock button layout, physical A now selects and B goes back in local menus. This leaves streamed game controls unchanged. Existing custom A/B assignments take precedence. Try streaming for a minute, first with no input and then with the controller. If a timeout appears, record the full text. Controller errors indicate idle, input or release and show controller receipts versus reports sent (pad). ACK counts all matched receipts and NACK counts negative replies. Gamepad setup errors name the step and show whether input reporting started (start 1). Other timeout messages show ignored checksum-free ACK packets (bare). These are local session counters.

1. Build the preview using the instructions below. Its ZIP is written to `dist/RemotePlay-TG5040-preview.zip`. Confirm the handheld is the original Smart Pro TG5040. Record its firmware version. Use a separate backed-up test card. Shut down before removing the card.
2. Extract the ZIP to a temporary folder on the PC. Copy only the extracted `Apps/RemotePlay` directory into the card's existing `Apps` directory. Preserve other apps. If a folder called RemotePlay already exists, back it up separately first. Check for `Apps/RemotePlay/config.json` on the card.
3. Eject the card, insert it and start the handheld. With Wi-Fi off, open **Apps → Remote Play**. Use the D-pad to choose **Check display, sound and controls** and press **A**. The app waits for a button release at startup.
4. Try the checks below. Press **B** to go home and **B** again to exit. Open it a second time. If it crashes, immediately returns to the stock menu or fails a check, stop here and record the firmware version, step and error text. Leave the firmware and system libraries alone.

| Control | Expected behavior on Device check |
| --- | --- |
| Buttons and sticks | The on-screen indicators follow your input. Verify Select and Start separately. |
| A | A stereo test plays. Start at low volume. |
| X | Colored bars appear for about one second through the video display path. |
| Y | A separate decoder checks the library hashes, decodes Opus silence and two H.264 frames. Expect red, then blue, followed by a pass message. |
| B | Return home. |

If controls are swapped, open **Settings → Map controller buttons**. A shortcut from Home is to hold three buttons together for just over two seconds. Release them and tap one distinct physical button for each prompt. The raw joystick path also asks for L2, R2 and Menu. Tap the newly mapped A button to skip each unavailable optional control. Wait 20 seconds without input to cancel. If you cannot navigate after saving, power off and remove only `Apps/RemotePlay/preferences.json` from the card to restore defaults.

### If it closes immediately

Power off before checking `Apps/RemotePlay/startup.txt`. The launcher writes a single fixed status on writable cards. A missing file can mean the launcher never ran or the card is read-only. A previous status can survive a failed launch.

| Status | What to check |
| --- | --- |
| `integrity` | Verify the ZIP digest and recopy the entire app from a clean extraction. The stock checksum utility must be present. |
| `permissions`, `loader` | Check the card format, executable permissions and model. Keep the original firmware and system libraries intact. |
| `sdl`, `display`, `renderer` | Record the exact firmware and which step failed. |
| `starting`, `interrupted` | Startup began or the process ended unexpectedly. Stop testing if this repeats. |
| `closed` | The client returned normally. |

For a decoder startup error, use **Check display, sound and controls** and press **Y** (mapped button) to test both codecs without pairing. Record the exact error, including the stage and errno. If card access fails, the app can retry using sealed RAM copies of the running executable and verified libraries. The worker still runs unprivileged. A low-memory or busy error after the automatic retry calls for a full handheld restart. Leave the firmware and card permissions unchanged.

## Planned live test after offline validation

1. Put the handheld and PC on the same trusted home network. Pairing needs internet access and an accurate date and time on the TrimUI. Make sure Steam is running on the unlocked PC. Enable **Steam → Settings → Remote Play**. Close private windows first. [Valve explains how Remote Play can expose your desktop](https://help.steampowered.com/en/faqs/view/0689-74B8-92AC-10F2).
2. Choose **Pair with Steam** on the handheld. Review the network warning. The default selection returns home. Use **Pair Steam Link** under Remote Play on the PC to enter the four-digit PIN shown on the handheld. Keep it private. The app never needs your Steam password, Steam Guard code or account cookie.
3. After pairing, choose **Find a PC**. Check the advertised machine name and IP address against your PC before pressing **A**. Discovery names can be misleading. If the PC is missing, try **Enter address manually**. Left and right select a number, up and down change it, and A connects. Only private IPv4 hosts on a directly connected subnet are supported. Leave router port forwarding off.
4. Check for an approval prompt on that PC. Try the default **640 × 360 at 30 fps, 3 Mbps** first. Confirm the first picture, audio, both sticks, triggers and buttons. Only try 960 × 540 at 5 Mbps or 1280 × 720 at 8 Mbps if the first profile is stable. All profiles request 30 fps and use software decoding. These are requests, not measured performance.
5. **Hold Select + Start for at least 1.2 seconds** to disconnect. Holding four physical buttons for the same interval provides an emergency exit independent of the mapping. B also cancels while waiting for a picture. Check on the PC that streaming has stopped. You can choose the PC again until you exit the app. Exiting requires fresh pairing next time.

## Privacy, limitations and removal

- The client contacts Steam after you choose to pair. It uses HTTPS and secure WebSockets for pairing, with certificate chain, hostname and time checks. A stale clock, an outdated CA bundle or a host that omits the required pairing proof can prevent pairing. Correct the clock first. There is no insecure fallback.
- Pairing uses temporary credentials in process memory. **Forget pairing on handheld** drops local access. Steam can retain an authorization on the PC after you exit or forget it. Remove the matching device under Steam's Remote Play settings on the PC to revoke it. Repeated pairing can leave multiple entries.
- Preferences contain video, audio, codec and controller settings. The launcher disables core dumps where supported and discards console output. The app has no packet capture, automatic connection or updater. Only the latest launcher status is recorded. If reporting a failure, share the step and redacted error text. Keep PINs, account details and screen contents private.
- Discovery uses UDP 27036. The stream uses the selected PC and its negotiated port. Media traffic does not have the same guarantees as the TLS pairing connection. Use a trusted LAN. Treat anyone with write access to the SD card as able to replace the app. File hashes help detect changes but cannot secure a compromised card.
- To uninstall, exit, power down and remove only `Apps/RemotePlay` from the card. Revoke the PC authorization separately. The launcher makes no boot, firmware, CPU policy or wireless configuration changes.

## Build and verification

Use Windows x64, PowerShell 7, `tar.exe` and Go 1.27.5. Run from this directory. The current workspace has a local toolchain and dependency cache in `.tools`. A fresh checkout needs the pinned Go version available on PATH.

```powershell
# Rebuild from an existing cache, with Go module downloads disabled
./build.ps1

# For a clean cache, fetch the independent dependencies over HTTPS
./build.ps1 -Fetch

# Record the digest of the local output
Get-FileHash -Algorithm SHA256 ./dist/RemotePlay-TG5040-preview.zip
```

The script verifies pinned inputs and Go modules, runs the offline tests and the Windows preview renderer, vets both targets, cross-compiles the Linux ARM64 tests and client, packages an explicit file list, and verifies every ZIP entry, Unix mode, ARM64 architecture, RELRO segment and non-executable stack. The launch script in the source tree is a template. Only the packaged launcher contains the correct executable digest. The ARM tests are compiled only. `dist/remoteplay.debug` is a separate unstripped build for debugging. Keep it off the card. The ZIP includes `SHA256SUMS.txt` and dependency notices.

The offline tests cover simulated pairing and host negotiation, malformed data, replay and tamper rejection, packet ordering and rollover, video recovery, input, settings and worker shutdown. They use synthetic fixtures. A pass cannot establish compatibility with current Steam servers, stock SDL or the native decoders.

The target needs an AArch64 Linux loader, compatible SDL2, glibc including the GLIBC_2.29 symbols used by this Opus build, libstdc++, libgcc and access to /proc/self/fd. The [TrimUI SDK](https://github.com/trimui/toolchain_sdk_smartpro/releases) and [firmware notes](https://github.com/trimui/firmware_smartpro/releases) inform the target. The runtime on an individual device is still unverified. A launch that immediately returns to the stock menu can indicate a loader or SDL mismatch.

## Source map and provenance

| Files | Responsibility |
| --- | --- |
| [app.go](app.go), [ui.go](ui.go), [preferences.go](preferences.go) | Screens, cancel and disconnect, settings and controller mapping |
| [platform_linux.go](platform_linux.go), [pattern.go](pattern.go) | SDL2 bindings, input, display and offline media tests |
| [pair.go](pair.go), [lan.go](lan.go) | Steam service access, temporary device authorization, discovery and host selection |
| [wire.go](wire.go), [transport.go](transport.go), [control.go](control.go) | Message encoding, transport, session negotiation and gamepad data |
| [media.go](media.go), [codecs_linux.go](codecs_linux.go), [worker_linux.go](worker_linux.go), [codecpipe.go](codecpipe.go) | Bounded audio and video queues, recovery and hash-checked native codec loading |
| [safety.go](safety.go), [network.go](network.go) | Input interlocks, emergency exit and local subnet checks |
| [selfcheck.go](selfcheck.go), [testdata](testdata) | Offline color and codec checks |
| [client_test.go](client_test.go), [pipeline_test.go](pipeline_test.go), [network_test.go](network_test.go), [safety_test.go](safety_test.go), [ui_windows_test.go](ui_windows_test.go) | Synthetic offline tests |
| [build.ps1](build.ps1), [packager](internal/packagezip), [stock](stock) | Build, launcher, app entry and notices |

Static protocol observations informed this Go implementation. The reference project's source, build scripts and binaries were kept inert. Its [attribution](stock/licenses/REFERENCE.txt) is included. The upstream MIT notice applies to the cited project. No separate license has been selected for the new code.

OpenH264 Video Codec provided by Cisco Systems, Inc. The build uses [OpenH264 2.7.0](https://github.com/cisco/openh264/releases/tag/v2.7.0), [Debian's arm64 Opus package](https://packages.debian.org/bookworm/arm64/libopus0/download) and [Mozilla CA data from curl](https://curl.se/docs/caextract.html). OpenH264 can be disabled in Settings, which also disables streaming. This package was prepared for personal testing. Review the [Cisco binary terms](https://www.openh264.org/BINARY_LICENSE.txt) and bundled notices before redistribution. For maintenance, review new dependency releases and CA data, update the pinned hashes and repeat offline and hardware checks.
