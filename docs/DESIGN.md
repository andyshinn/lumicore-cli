# Lumicore CLI — Design

**First written:** 2026-12-27
**Status:** C0 is done (2026-12-27).
**Goal:** One binary, `lumicore`, to flash, set up, control and update a Lumicore LED controller and to develop
effects for it, for people, scripts and agents.

The firmware is in `andyshinn/lumicore`. Its `docs/DESIGN.md` is the source of truth for device behaviour and the
HTTP API; "FW §n" and milestones such as "M9" refer to that file.

---

## 1. Decisions

**Agreed** came out of the design questions on 2026-12-26 and 27. **Proposed** is a default chosen while writing this
document: change it if you disagree.

| # | | Decision | Rationale |
|---|---|---|---|
| D1 | Agreed | **Go with Kong.** One static binary for each platform. | Env variables and help come from struct tags. The flashing library works (§7.1). |
| D2 | Agreed | **The first release covers** light control, effect development, device admin, and flashing and Wi-Fi setup over USB. | |
| D3 | Agreed | **Start now, on today's API.** Several segments (M8) and `/ws` (M9) follow when the firmware has them. | The CLI also exercises the API before the desktop app needs it. |
| D4 | Agreed | **Strict nouns and verbs.** One way to do each thing, no shortcuts. | |
| D5 | Agreed | **One device per command**, from flags, env variables or a named profile (§4). | |
| D6 | Agreed | **No host is an error.** The CLI never picks a device by itself; `device discover` lists them. | A script must not change the wrong light. |
| D7 | Agreed | **Text by default, JSON with `--json`.** Never JSON just because the output is a pipe. | |
| D8 | Agreed | **`effect dev` runs live scripts** (FW §5.9), which write no flash. | It was to upload on each save until the firmware had them. They arrived on 2026-12-27, before any firmware release, so that step is not needed. |
| D9 | Agreed | **Offline `effect check` comes after the first release** (§6.3). | It needs a trial first. |
| D10 | Agreed | **Install** through a Homebrew tap, an install script, `.deb`, `.rpm`, a container image, and a Windows `.exe`. No signed macOS builds. | |
| D11 | Proposed | **Public repository, MIT licence**, module `github.com/andyshinn/lumicore-cli`. | Same as the firmware. |
| D12 | Proposed | **The token has no flag.** | Flags are visible in the process list and shell history. |
| D13 | Proposed | **Built with `CGO_ENABLED=0`.** | Cross-compiles from one machine. The cost is in §5.2 and §7.2. |

### 1.1 Not in the first release

Commands for several devices at once, a full-screen interface, playlists, plugins, reading flash, a stable public Go library.

---

## 2. Commands

`<x>` is required, `[x]` optional. **T** needs the token.

| Command | Does |
|---|---|
| `state get` | Power, brightness, target FPS, transitions |
| `state set [--power on\|off] [--brightness 0-255\|N%] [--fps N] [--switch-ms N] [--value-ms N] [--interrupt X] [--dither X] [--transition-ms N]` | Changes only what is given, in one request |
| `segment get <n>`, `segment set <n> [--effect S] [-p key=value]... [--reset]` | Effect and its parameters. `--reset` goes back to the defaults first |
| `effect list`, `effect show <slug>` | Catalogue; parameters with type, range and default |
| `effect push <file> [--slug S]` **T**, `effect pull <slug> [-o file]`, `effect delete <slug>` **T** | Upload, download, remove |
| `effect dev <file> [--segment n] [--push]` **T** | Run on each save, without storing it (§6.2) |
| `effect timing <slug> <ms\|default>` | The user's transition time for an effect |
| `palette list`, `show`, `push <file>`, `pull <slug>`, `delete <slug>` | User palettes, as the JSON of FW §6.6 |
| `preset list`, `save <name>`, `apply <name>`, `rename <old> <new>`, `delete <name>` | FW §6.7 |
| `relay list`, `relay set <n> <on\|off>` | FW §6.2 |
| `config get [key]`, `config set <key=value>...` **T**, `config edit` **T**, `config apply <file>` **T** | Device config (§5.3) |
| `device discover` | Lists devices found with mDNS |
| `device info`, `device restart` **T** | |
| `device update [--version V \| --file F]` **T** | Update over Wi-Fi (§5.4) |
| `usb list` | Serial ports |
| `usb flash`, `usb wifi`, `usb token`, `usb log`, `usb setup` | §7 |
| `profile list`, `add <name> --host H`, `use <name>`, `delete <name>` | Devices known to the CLI (§4) |
| `version`, `completion <shell>` | |

- `config` is always the device's. The CLI's own settings are only `profile`.
- Commands that change the light take `--transition-ms`, if the endpoint accepts it (FW §6.3).
- `segment set` reads the effect's schema to know the type of each `-p` value. An unknown key or a wrong type is
  reported before anything is sent, with the valid ones. The device still has the last word.
- `effect show` and parameters are generated from the schema. The CLI has no code for any single effect.
- Commands that delete something, replace a profile or erase flash ask first in a terminal. Without a terminal they need `--yes`.
- A command that is not built yet is not in the help. Calling it is exit code 2 with the code `not_built`.
- An option with an empty value, such as `--host "$UNSET"`, is an error. Otherwise the default device would be used instead.
  An empty env variable counts as not set.

---

## 3. Output

- Results go to stdout. Progress, prompts and warnings go to stderr.
- **Text:** tables, colour and progress bars in a terminal; no colour or bars in a pipe or with `NO_COLOR`.
- **`--json`** or `LUMICORE_JSON=1`: exactly one JSON document, with the device's own field names and unknown fields kept.
  Commands that run on, such as `effect dev` and `usb log`, print one object per line.
- **Errors with `--json`** are `{"error": {"code": "...", "message": "...", "key": "..."}}` on stderr. `code` is the device's
  if it sent one, and then `line` can be there too. Commands of the CLI have codes such as `usage`, `no_host`, `no_token`, `unreachable`, `wrong_device`.
- **Warnings with `--json`** are lines of their own on stderr, `{"warning": {"message": "..."}}`. Hints and notes for people are left out.
  `--debug` lines are plain text and start with `debug: `.
- A command without a result of the device still prints a document, such as `{"deleted": "desk"}`.
- Nothing prompts unless stdin and stderr are both terminals, and never with `--json`.

| Exit code | Meaning |
|---|---|
| 0 | Done |
| 1 | Any other error. Also: another device than the profile's answers (`wrong_device`), an answer that is not Lumicore's, a "no" to a question |
| 2 | Wrong usage, also no host |
| 3 | The device cannot be reached, or the port cannot be opened, or nothing answers on it |
| 4 | Token missing or wrong |
| 5 | The device refused the request, or could not join the Wi-Fi network |
| 6 | The config was changed by someone else (412) |
| 7 | The update was not confirmed or was rolled back |
| 130 | Stopped with Ctrl-C |

Commands, JSON fields and exit codes are an interface: tests cover them, and they change only with a note in the release.
Fields can be added.

- Device names, error texts and script metadata come from the network. In text output, control characters are escaped, so
  they cannot send terminal sequences. So are characters that change the direction of text. JSON has them as `\u` escapes.

---

## 4. Choosing the device

```toml
# ~/.config/lumicore/config.toml
default = "desk"

[profiles.desk]
host = "lumicore.local"
token = "..."

[profiles.shelf]
host = "192.168.1.40"
```

The first of these that is set decides the **host**:

1. `--host`
2. `--profile`
3. `LUMICORE_HOST`
4. `LUMICORE_PROFILE`
5. `default` in the file

The **token** comes from `--token-file <path>` (`-` is stdin), then `LUMICORE_TOKEN`, then the profile.

- **A profile's token is only used if that profile also gave the host.** Otherwise `--host` or `LUMICORE_HOST` would send one
  device's token to another. One exception to the order: with `--profile`, the profile's own token wins over
  `LUMICORE_TOKEN`.
- Giving both `--host` and `--profile` is an error, and so is a profile that does not exist.
- Kong applies config resolvers after env variables, so a file would win over them. The CLI therefore resolves host and
  token in its own code, and does not use `kong.Configuration` for them.
- `LUMICORE_TOKEN` is used with any host, also that of a profile, because the user has set it for this command.
- Saving the file keeps fields that the CLI does not know, but not comments. An error in the file is reported with its line, never with its text.
- A change locks `config.toml.lock`, reads the file again and writes it. If the profile itself was changed since the user was asked, the
  command fails with `profile_changed`.
- The file is written atomically with mode 0600. The CLI warns if others can read it. `$XDG_CONFIG_HOME` is followed on
  macOS too, and Windows uses `%AppData%`.
- `profile add` asks for the token, or takes `--token-file`, and checks it with `GET /auth`. It also stores the device's `id`.
  `profile list` shows whether there is a token, never the token itself.
  - The device must be given with `--host`, and `LUMICORE_TOKEN` is not stored: what is in the environment could belong to another device.
  - Without a terminal and `--token-file` it stores a profile without a token. If the device cannot be reached or refuses the token, nothing is stored.
  - It does not make the new profile the default, also not the first one (D6). It prints the command for that.
- If a profile has an `id`, commands with the token first compare it with `GET /info`. An address can move to another
  device, which must not get the token. This also applies to a token from `--token-file` or `LUMICORE_TOKEN`.
  The token only goes over a connection on which the device has just told its `id`, so each request with it has a `GET /info` before it.
- `401` never deletes a stored token.
- The API is plain HTTP, so a sniffer on the network can read the token. `profile add` says so.

---

## 5. Device over the network

### 5.1 Client

One package, `internal/api`, is the only code that speaks HTTP to a device.

- One request at a time: the device has one server task and few sockets.
- IPv4 first. `scripts/ota.sh` in the firmware forces it.
- `busy` (503) means that nothing changed, so it is tried again up to 3 times. Broken connections are retried for reads only.
- Redirects are refused and `HTTP_PROXY` is ignored, so that the token cannot be sent elsewhere.
- If a connection breaks during a change, the error says that the change may have been made.
- An answer without the fields that the CLI needs is an error, `bad_answer`, and not a result with zeros.
- `--debug` logs requests to stderr, without the token.
- Lists are sent in parts. A body that breaks off is an error, never a shorter list.

### 5.2 Discovery and `.local` names

- `device discover` browses `_lumicore._tcp` for 3 s and shows name, address, version and `id` (FW §6.1), with a line to copy
  for `profile add`.
- Without cgo, Go's resolver on Linux does not use the system's mDNS, so `lumicore.local` would fail there. The
  CLI resolves `.local` names itself if the system cannot. (unverified on each platform)
- macOS may ask for local network permission for the terminal. If nothing is found, the text says so.
- The mDNS library is chosen in C5, after a trial on macOS, Linux and Windows.

### 5.3 Config

- Every change is read, change, `PUT` with `If-Match` (FW §6.2). A 412 is exit code 6, and nothing is overwritten.
- `config set` takes top-level fields and types them like the current value. Relays are changed with `edit` or `apply`.
- `config edit` opens `$VISUAL` or `$EDITOR`. If the device refuses the text, the editor opens again with the error on top. The
  text is never lost: on giving up, its path is printed.
- `config apply` takes the output of `config get --json`, `-` for stdin. It shows the differences first. `--dry-run` stops there.
- If `restart_required` is true, the CLI says so. `--restart` restarts and waits until the device answers.

### 5.4 Update

`device update` does what `scripts/ota.sh` does, which can then be removed from the firmware.

1. Read `/info`. If the running firmware is not confirmed, stop and say to wait 30 s.
2. Get the image: the latest release, `--version`, or `--file`. Check its SHA-256 against `manifest.json`, and that
   it is for the device's chip.
3. Upload with a progress bar. Other requests wait on the device during that time (FW §5.4).
4. Wait for the restart, for the build of the image, and for `confirmed`, up to 3 minutes.

- Success is reported only after `confirmed`. A return to the old firmware is "rolled back", exit code 7.
- If the connection breaks, the CLI looks at what the device runs instead of guessing.
- Releases come from GitHub without an account and are cached. Pre-releases need `--version` or `--pre`.

---

## 6. Effects

### 6.1 Push

- The slug is the file name without `.lua`, or `--slug`. Built-in slugs cannot be replaced.
- If the catalogue has the same `hash` already, nothing is sent.
- A `script_error` is printed as `fire2.lua:12: message`, so that editors can jump to it.

### 6.2 Dev

`effect dev fire2.lua` runs the script on the segment with `PUT /segments/{n}/live` and again on each save. Nothing is stored
on the device until `effect push`.

- It watches the directory, because many editors replace the file instead of writing to it. Saves close together count as one.
- A refused script leaves the last good version running. Its error is printed in the format of §6.1; the device calls the
  script `live`, so the CLI puts the file name in its place.
- The device ends a live script 30 s after the last `PUT`. So the CLI repeats it every 10 s, but **looks first** with
  `GET /segments/{n}`: if somebody has selected something else meanwhile, it does not take the light back. It says so and waits for the next save.
- It reads the segment once per second. `live_error` is printed once. A script that failed is not sent again until it changes.
- Values changed with `segment set <n> -p` meanwhile are kept by the device between versions. While a script is live, `effect` is
  `null` and the device has no schema for it, so `segment set` sends the values as JSON types and lets the device check them.
- On Ctrl-C it sends `DELETE`, and the previous effect returns with its values. If the CLI is killed, the device does that after 30 s.
- `--push` stores the last good version at the end.

### 6.3 Check (after the first release)

`effect check <file>...` finds syntax, manifest and runtime errors without a device, also in CI. It runs `lumicore-sim.wasm` of a
pinned firmware release (FW §5.8) in wazero, a WebAssembly runtime in pure Go.

- (unverified) The module is built for Emscripten's JavaScript loader. A trial must show which imports it needs and whether
  wazero can supply them. If not, the firmware could build a standalone variant.
- It says nothing about speed on a device.

---

## 7. USB

### 7.1 Flashing

`usb flash [--port P] [--version V | --dir D] [--erase | --keep]` uses `tinygo.org/x/espflasher` (BSD-3-Clause), v0.10.0.

Tried on 2026-12-26 and 27 on a classic ESP32 (Dig2Go, CH340, macOS):

| | Result |
|---|---|
| Write bootloader, partition table, OTA data and the 1.46 MB app image | Correct; Espressif's esptool 5.7.0 confirmed the app independently |
| Time for all parts | 71 s, against 28 s for the app alone with esptool at 460800 baud |
| Ctrl-C after 18 s of writing, then flashing again | Works. The board also started in between, because the same release was on it before |
| Erase the whole chip, then `usb setup` with flash, Wi-Fi, token and profile | Works, 88 s in all. The device has a new token |
| Read flash | **Not usable.** Two reads of the same data differed and gave no error. The library ignores the checksum that the chip sends. esptool failed on the same read, but reported it |
| Cross-compile without cgo | macOS, Linux (amd64, arm64, arm) and Windows build. Only macOS was run |

Not tried: ESP32-S3, Windows and Linux.

- The CLI never depends on reading flash. After each part it asks the chip for the MD5 of what is in the flash, and compares it with the
  file. The library does that too, but goes on if it gets no answer.
- All parts, offsets and flash settings come from `manifest.json`, never from constants here. Each file's SHA-256 is checked first.
- **Before anything is erased** the CLI checks the bytes of the parts, whatever the manifest says about them:
  - There are exactly the four parts `bootloader`, `partition-table`, `otadata` and `app`, at places where the chip finds them.
  - The headers of bootloader and app are for this chip, with the flash settings of the manifest, which the library must know for this chip.
  - OTA data and app are in their own partitions, and no part touches another one, such as NVS or LittleFS. All partitions fit into `min_flash_size`, and that
    into the flash of the board. A flash of unknown size is refused.
  - It knows the chips `esp32` and `esp32s3`. Firmware for another one needs a new version of the CLI.
  - This is about the partition table of the release. What table is on the board now is not known (`--keep`).
- **The board must stay the same.** The library opens the port again when it is gone after a reset, and could take that of another board. So it only gets
  to know the chosen port, and with another name, or on Linux and Windows with another USB ID or serial number, it is refused (`port_changed`). macOS only has the name.
- **Boards that cannot be flashed at once:** those whose running program uses the USB-OTG of the chip (vendor `303a`, product other than `1001`). They come back under another
  port after a reset, which nobody can tell from another board. Hold BOOT, press RESET, and choose the port that appears then. (Not tried)
- The library rewrites the flash size in image headers to the detected one. The CLI passes the manifest's settings
  explicitly, so that what is written is what was released.
- `--dir` takes a folder with the files of a release, as `scripts/release.py` makes them.
- **Erase or keep.** Other firmware can leave a file system that Lumicore cannot use (FW §5.4). `--keep` keeps Wi-Fi, token and
  settings. With neither, the CLI asks in a terminal and stops in a script. `--erase` in a script also needs `--yes`.
- The result has the `id` of the device, which the chip knows without firmware.
- **Speed.** At 115200 baud the chip is found in 7 s, of which 6 s are a question that a classic ESP32 does not answer. The 1.0 MB of compressed app then
  take 60 s: 44 s on the wire, 6 s of fixed pauses, one ms for each 256 bytes, and the rest is the flash. The library caps the classic ESP32 at 230400
  baud, because the chip loses bytes that arrive while it writes, and there is no option for that. Starting at 460800 baud, which would go around the cap,
  does not work: the chip does not answer. So only a change to the library can help, an option for the cap.

### 7.2 Ports

- With one candidate port, `--port` or `LUMICORE_PORT` is not needed. With several, the CLI lists them and stops with exit code 2.
- `--host`, `--profile` and `--token-file` are errors with `usb` commands, because the board on the port can be another device. The env variables
  for these are ignored.
- Without cgo, macOS gives port names but no USB vendor IDs. The list there goes by name (`usbserial`, `usbmodem`, `wchusbserial`, `SLAB_USBtoUART`).
- Opening a port does not reset the board. For that both control lines are turned off in one step. (pyserial does it one after the other, and resets it.)
- S3 boards with only native USB disappear and return on a reset. The CLI waits up to 10 s for them. On macOS it cannot tell such a port from a USB chip, so
  for `usbmodem` ports the library tries both ways to reset. (unverified)
- On Linux, a permission error names the `dialout` or `uucp` group. (unverified)

### 7.3 Wi-Fi and token

- `usb wifi [--ssid S]` joins through Improv: scan, choose, connect, and print the address. The password is asked for, or comes from
  `LUMICORE_WIFI_PASSWORD` or stdin. It has no flag, and is never logged or stored. For a network without a password a script sends an
  empty line; no line at all is an error.
- If nothing answers, `usb wifi` resets the board once. Firmware that has Improv but is not Lumicore is refused.
- With a wrong password the device keeps the network that it had. In a terminal the CLI asks again, three times in all.
- `usb token` prints the token. It resets the board and reads the line `API token: ` (FW §6), or with `--no-reset` waits a minute for a long
  press of the button. The token is the only thing on stdout.
- `usb log` shows the serial log, with the token hidden unless `--show-token` is given. `--reset` shows it from the start. The first line is left out
  if its start is missing, because it could be the end of a token. Also hidden is any other hex number of 24 digits or more, in case the
  text before the token is damaged.
- **`usb setup`** does all of it: flash, Wi-Fi, token, a profile with host, `id` and token, and the LEDs. Each step can be
  left out with `--skip flash,wifi,profile`, and a failure says which command goes on from there.
  - What can be asked before the work starts is asked then: the name of the profile, and erase or keep. In a script everything that is missing is
    an error before the board is touched.
  - **The password only goes to the same board.** When the port is opened again after the loader, its USB ID and serial number must be those from the start,
    if the system tells them. That is not so on macOS, and USB chips such as the CH340 often have no serial number. So the CLI also compares the `id` from the chip with
    the address that ESP-IDF writes into the log (`wifi:mode : sta (...)`, also written by an erased classic ESP32). What remains: without a USB ID or serial number, and if that line was missed,
    a board that takes the same port name within these seconds, and runs Lumicore, would get the password. The token is safe also then.
  - After flashing it does not reset the board, because the first start makes the file system. It waits up to a minute for an answer, and takes the token from the
    line that comes 10 s after the start. The port can be gone for up to 10 s.
  - The `id` from the chip must be the one at the new address before that gets the token. The firmware does not tell its `id` on the port, so with
    `--skip flash` the CLI asks the chip through its loader, which restarts the device.
  - As with `profile add`, the new profile is not made the default.
  - **LEDs (not built yet, needs C3):** pixel type, data pin, LED count and colour order, with the device's current values as defaults. They are sent as in
    §5.3, followed by a restart. The device checks the pins, and its error leads back to the question.
  - Without a terminal the values come from `--pixel-type`, `--data-pin`, `--led-count` and `--color-order`. What is not given stays
    as it is.

---

## 8. Code

```
cmd/lumicore/        main: version, exit code
internal/cli/        one file per noun: state.go, segment.go, effect.go, ...
internal/api/        HTTP client and types
internal/apitest/    fake device for tests
internal/profile/    config file, choice of host and token
internal/output/     tables, JSON, errors, prompts
internal/release/    firmware releases: download, checksums, cache
internal/discover/   mDNS
internal/serial/     ports, Improv, token line
internal/flash/      wrapper around espflasher
internal/usbtest/    fake board on a serial port for tests
```

- `internal/cli` contains no HTTP or serial code; the other packages print nothing.
- Libraries stay behind our own packages, so that each can be replaced in one place.
- Go 1.27, pinned in `go.mod` and `mise.toml`. `gofmt`, `go vet` and `golangci-lint` in CI.

**Tests**

- The fake device in `internal/apitest` behaves like FW §6: token, `ETag`, error codes, restart, and an update with trial and rollback.
- `LUMICORE_TEST_HOST=<address> go test ./internal/apitest` sends the same requests to a real device, to check that the fake one still behaves like it.
- Golden files for help, text and JSON output of each command.
- Improv and the token line are tested on recorded bytes, with a made-up token.
- `internal/usbtest` is a board on a port that takes the place of the library's loader and port, so the `usb` commands run in tests without one.
- `scripts/device-test.sh` runs the built binary against a real board. It restores state and config afterwards. It uses the
  firmware's `scripts/with-board.sh`, because other threads share the board.
- CI runs the tests on macOS, Linux and Windows.

---

## 9. Releases

A tag `v<version>` runs GoReleaser. CLI versions are independent of firmware versions.

| Platform | Files |
|---|---|
| macOS arm64, amd64 | `.tar.gz`, Homebrew tap |
| Linux amd64, arm64, armv7 | `.tar.gz`, `.deb`, `.rpm`, container image on GHCR (no armv7), install script |
| Windows amd64 | `.zip` with `lumicore.exe` |

- GoReleaser has deprecated Homebrew formulas for prebuilt binaries, so the tap, `andyshinn/homebrew-lumicore`, has a cask.
- **macOS builds are not signed.** The cask removes the quarantine mark after the install, as GoReleaser documents. The install
  script does not set it. A file downloaded with a browser is blocked at first, which the README explains.
- The install script checks the SHA-256 and installs to `~/.local/bin` without `sudo`, unless told otherwise.
- The container is for network commands. mDNS and USB do not work in it without extra options.
- `lumicore version` also shows the firmware of the device if a host is set. If that does not answer, it is only a warning. A wrong choice of the device is an error. The oldest supported firmware is the first
  release. If an endpoint is missing, the error names the firmware version instead of showing a bare 404.

---

## 10. Milestones

Each ends in something that can be shown. C0 comes first and alone. C1 to C5 then run in parallel, each in its own worktree.

| # | Name | Work | Observable | Needs |
|---|---|---|---|---|
| C0 | Foundation | Module, Kong skeleton with a stub file for every noun, `api`, `apitest`, `profile`, `output`, exit codes, CI, `CLAUDE.md`. `device info`, `state get`, `state set` and `profile` as the pattern for the rest | `lumicore state set --power off` turns the strip off. The same command without a host is exit code 2 | |
| C1 | Light | `segment`, `preset`, `palette`, `relay`, `effect list`, `effect show`, `effect timing` | Pick an effect, set parameters, save it as a preset, and apply it again | C0 |
| C2 | Effect development | `effect push`, `pull`, `delete`, `dev` | Break and fix a script in an editor while the strip follows. Ctrl-C brings the old effect back | C0 |
| C3 | Admin | `config`, `device restart`, `device update`, `release` | An update reports success. A second one with a bad image reports the rollback. Two editors do not overwrite each other | C0 |
| C4 | USB | `usb` commands | An erased Dig2Go becomes a working device with one `usb setup` | C0, `release` and `config` from C3 |
| C5 | Discovery | `device discover`, `.local` names | Finds the board from macOS and Linux with the static binary | C0 |
| C6 | First release | GoReleaser, tap, packages, install script, completion, README | `brew install` and the install script give a working binary on a clean machine | C1 to C5 |
| C7 | Offline check | Trial with wazero, then `effect check` (§6.3) | A broken script fails in CI without a device | C2 |
| C8 | New firmware | Segment layout and names, a `watch` command over `/ws` | One part after each of M8 and M9 | Firmware |

**Working in parallel**

- C0 registers every noun and leaves a stub file for each, so later threads rarely touch the same lines. `effect` and `device` are shared, so
  each of their verbs is registered too. A stub leaves the help and its `Stub` field at the same time, so nobody edits `cli.go`.
- `effect.go` is C1's. C2 uses `effect_dev.go` and `effect_files.go`. `device.go` is C0's, and C3 and C5 add their own files.
- C4 starts with `--dir` and adds downloads and the LED step of `usb setup` when C3 is merged.
- Only one thread can use a board at a time. C1, C2 and C5 need it briefly; C3 and C4 longest.
- A change in `api` or `output` that others need goes to `main` first, as its own small branch.

---

## 11. Open questions

- **Firmware releases.** There is none yet. `device update`, `usb flash` and C7 need the first one; until then they work with
  `--file` and `--dir`.
- **ESP32-S3.** No board was tried, so flashing one is not promised until it has been.
