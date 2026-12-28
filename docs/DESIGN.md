# Lumicore CLI — Design

**First written:** 2026-12-27
**Status:** C0 to C5 are done (2026-12-27). C6 is ready, but nothing is published yet.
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
| `segment get <n>`, `segment set <n> [--effect S] [-p key=value]... [--reset] [--transition-ms N]` | Effect and its parameters. `--reset` sets all others to their defaults |
| `effect list`, `effect show <slug>` | Catalogue; parameters with type, range and default |
| `effect push <file> [--slug S]` **T**, `effect pull <slug> [-o file]`, `effect delete <slug>` **T** | Upload, download, remove |
| `effect dev <file> [--segment n] [--push]` **T** | Run on each save, without storing it (§6.2) |
| `effect timing <slug> <ms\|default>` | The user's transition time for an effect |
| `palette list`, `show <slug>`, `push <file> [--slug S]`, `pull <slug> [-o file]`, `delete <slug>` | Palettes, as the JSON of FW §6.6 (§2.2) |
| `preset list`, `save <name> [--transition-ms N]`, `apply <name> [--transition-ms N]`, `rename <old> <new>`, `delete <name>` | FW §6.7 (§2.3) |
| `relay list`, `relay set <n> <on\|off>` | FW §6.2 |
| `config get [key]`, `config set <key=value>... [--restart]` **T**, `config edit [--restart]` **T**, `config apply <file> [--restart \| --dry-run]` **T** | Device config (§5.3) |
| `device discover [--wait TIME]` | Lists devices found with mDNS (§5.2) |
| `device info`, `device restart` **T** | `restart` ends when the device answers again, after 60 s at most |
| `device update [--version V \| --pre \| --file F]` **T** | Update over Wi-Fi (§5.4) |
| `usb list` | Serial ports |
| `usb flash`, `usb wifi`, `usb token`, `usb log`, `usb setup` | §7 |
| `profile list`, `add <name> --host H`, `use <name>`, `delete <name>` | Devices known to the CLI (§4) |
| `version` | Version, commit and its date, and the firmware of the device if one is chosen |
| `completion <bash\|zsh\|fish\|powershell>` | The completion script (§2.4) |
| `help [command]...` | The same as `--help` after the command |

- `config` is always the device's. The CLI's own settings are only `profile`.
- Commands that change the light take `--transition-ms`, if the endpoint accepts it (FW §6.3).
- `segment set` reads the effect's schema to know the type of each `-p` value (§2.1).
- `effect show` and parameters are generated from the schema. The CLI has no code for any single effect.
- Commands that delete something, replace a profile, a preset or a different local file, or erase flash ask first in a terminal. Without a
  terminal they need `--yes`. `push` does not ask: replacing the version on the device is what it is for.
- The help of the program has only the first words of the commands, and that of a noun has its verbs.
- `lumicore` and a noun without a verb, such as `lumicore usb`, show their help on stdout with exit code 0. A wrong verb or option is still exit code 2,
  and the hint names the help of the command that was given. Help is always text, also with `--json`.
- Aliases are fixed and short: `lumicore d i` is `device info`. None is the start of another name or alias beside it, which a test checks. `list` is
  always `ls` and `delete` always `del`. Commands without a good one have none: `push`, `pull`, `dev`, `log`, `completion`, `help`. The list of commands in the help
  shows them, errors and completion write the full names. They are an interface: scripts may use them, so a new command must not take one over.
- A command that is not built yet is not in the help. Calling it is exit code 2 with the code `not_built`.
- An option with an empty value, such as `--host "$UNSET"`, is an error. Otherwise the default device would be used instead.
  An empty env variable counts as not set.

### 2.1 Values of parameters

- `segment set` gives each value the type in the schema: `count=5`, `reverse=true`, `palette=ocean`, `color=#ff8000`. Lists have
  commas, `center=0.5,1`, which needs no quotes in a shell. `segment get` and `effect show` write values in the same way.
- An unknown key or a wrong type is reported before anything is sent, an unknown key with the valid ones. That is exit code 2, with the codes and keys
  of the device: `unknown_key`, `invalid_type`, `duplicate_key` and `params.count`. Ranges, options and palettes are left to the device, which is exit code 5.
- `--reset` sends the defaults of the schema, with the values of `-p` in their place, in one request. Choosing the effect that runs
  already would keep its values. Without `--effect` it is for the effect that is selected.
- While a live script runs there is no schema (§6.2). A value is then sent as JSON if it is JSON, as a list if it is one with commas, and
  otherwise as a string. If `GET /segments/{n}` shows a string for that key now, it is always sent as one. `--reset` is the error `no_schema`,
  because the defaults are not known, unless `--effect` ends the live script.

### 2.2 Palettes

- `palette pull` writes the object with `name` and `stops` to stdout or to `-o`, and `push` takes exactly that, `-` for stdin with `--slug`.
  On stdout it is the same JSON with and without `--json`. With `-o` the result has `slug`, `hash` and `file`.
  A file that is replaced is only replaced when the new one is complete.
- `push` removes the spaces, because the device counts them too. The slug is the file name without `.json`, or `--slug`.

### 2.3 Presets

- The names of new presets are sent as NFC (FW §6.7). To find a preset, the name counts as it was given first, then as NFC, then any that has the
  same NFC: other clients may have saved it differently, and it must be possible to delete it.
- `preset rename` stores the entry of the list under the new name, with all its fields, and deletes the old one only if the device
  answers with the same preset. If that `DELETE` fails, both are there and the error says so. It needs room for one more preset for a moment. A damaged preset cannot be renamed.
- `preset save` and `rename` look at the list and ask before they replace another preset. The device cannot do that check together with the
  change, so one that somebody saves in the same moment can still be replaced.

### 2.4 Completion

- It proposes commands, options and their fixed values, and names of files where a file is wanted. It never asks the device or reads the config.
- The four scripts are short and never change with the commands: they call `lumicore __complete <word>... +<last word>`, which answers from the grammar
  that also makes the help. So a new command is completed without more work. `__complete` is not in the help and not an interface.
- The values come from Kong's `enum`, or from the tag `values` for those that something else checks, such as the device. Those of `values` are proposals only.
- They were tried on 2026-12-27 in bash 3.2 and 5.3, zsh, fish and PowerShell 7.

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
- `completion` always writes the script, also with `--json`. It is for the start file of a shell, where `LUMICORE_JSON=1` may be set.
- Nothing prompts unless stdin and stderr are both terminals, and never with `--json`.

| Exit code | Meaning |
|---|---|
| 0 | Done |
| 1 | Any other error. Also: another device than the profile's answers (`wrong_device`), an answer that is not Lumicore's, a "no" to a question |
| 2 | Wrong usage, also no host |
| 3 | The device cannot be reached, or the port cannot be opened, or nothing answers on it. Also: there is no network to look for devices in |
| 4 | Token missing or wrong |
| 5 | The device refused the request, or the CLI found out before that it would, with the same `code`. Also: the device could not join the Wi-Fi network |
| 6 | The config was changed by someone else (412) |
| 7 | The update was not confirmed or was rolled back, or the device does not run the new firmware for another reason |
| 130 | Stopped with Ctrl-C. Not `effect dev`, which ends that way (§6.2) |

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
- Without an `id` in the profile, the device that answers the first request of a command with the token is the one for the whole command
  (`KeepDevice` in `internal/api`). If another one has the address later, such as after a restart, a download or an hour in the editor,
  the command ends with `wrong_device`, and that device gets neither the token nor a change.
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

**`device discover`** asks for `_lumicore._tcp` for at least 3 s and at most 10 s, and shows name, `id`, address, host and version (FW §6.1), with a line to
copy for `profile add` for each device.

- The `id` identifies a device. Names and hosts do not: two devices can have the same name, and mDNS then gives one of them a suffix, not
  always the same one. So what each sender says is kept apart, and never joined by name.
- An announcement without a valid `id`, port or IPv4 address is left out, which `--debug` shows. The same `id` at two addresses is
  listed twice, with a warning.
- The line for `profile add` has the address, because it is unique. Its name for the profile has only letters, digits and dashes, because
  the device's name can come from anybody and the line ends up in a shell. No two lines have the same name.
- To find nothing is exit code 0 and `{"devices": []}`. The possible reasons go to stderr, on macOS also the permission for the local
  network. If no question can be sent, that is `unreachable`, exit code 3. macOS should do this without the permission. (unverified)

**`.local` names** go to the system first. If it says no, or nothing for 500 ms, the CLI asks with mDNS itself, on each platform. This is needed
on Linux: without cgo, Go does not use the system's mDNS there.

- Only names with one label before `.local`, as in FW §6.1. Others can be from a DNS server.
- The system gets the name with a dot at the end, so that a search domain cannot turn it into `lumicore.local.example.org`.
- If the system knows several addresses, they are tried in its order, within 5 s together, until one accepts a connection. The `id` is then checked
  on this connection. Nothing that was sent is repeated at the next address.
- An mDNS answer that was used is kept for its TTL, up to 2 minutes and only in memory, because each request with the token is a new connection. If nothing accepts
  a connection there, it is asked for again.
- None of this says who is at the address. The check of the `id` in §4 is on the connection itself, after the name was resolved.

**How it asks.** Each interface with an IPv4 address gets two sockets, except loopback and VPNs, and each question goes out from both, once per second:

- One with a port of its own, to which devices answer directly. It works if port 5353 is not shared, and should get through the Windows firewall. (unverified)
- One on the shared port 5353, where devices answer to all. Firewalls on Linux often let only that through. (unverified)
- Repeating is necessary: in 8 rounds with two boards, single questions were often lost, but both boards had answered within 1.7 s in 7 of them.
  A run asks at least three times, so one lost packet cannot make the list empty. A device that has just restarted can still be missing.
- Questions can also be late. After a burst of about 100 mDNS packets per second for a few seconds, multicast questions reached the board and
  three other devices up to 5 s late, all by the same time. The router answered at once, and a Mac in the 5 GHz Wi-Fi heard them within 0.4 s, so they
  probably wait in the access point's 2.4 GHz radio. The board answered questions sent directly to it within 0.3 s. Measured on 2026-12-27: right
  after a burst made for the test, 3 s found the board in 0 of 4 runs, and the longer time in 4 of 4. Its `.local` name took 5.0 to 5.3 s.
  So `discover` ends after 3 s only if a device was complete before the question at 2 s. Otherwise it goes on until it has asked once more after the
  first complete device, or until 10 s: a first answer at 2.5 s ends it at 4 s, and with none it asks ten times. A `.local` name also gets 10 s.
  If one device answers in time and another one does not, the other one is still missing. `--wait 30s` looks for exactly that time, from 1 s to 10 min,
  whatever answers. Without it, a note after the list says so.
- The time limit of a request starts when it is connected. Finding the address of a `.local` name (10 s) and connecting (5 s) have their own.
- There are no questions over IPv6, because the firmware has no IPv6 address.
- Answers from outside of the networks of this computer are dropped (RFC 6762 §11).

Tried on 2026-12-27: macOS, and the static binary (arm64) in a Linux container with a program that carried the mDNS packets between the container's
network and the real one. Both found a real board and reached it by its `.local` name. Not tried: Linux directly in the network of the
board, Linux with a firewall or a running Avahi, Windows, and macOS without the permission.

**Library** (compared on 2026-12-27). `internal/discover` asks itself, with `github.com/miekg/dns` for the packets and `golang.org/x/net/ipv4` for the
choice of the interface. Both are BSD-3-Clause and need no cgo.

| | Last change | Why not |
|---|---|---|
| `hashicorp/mdns` | 2026-12, MIT | One interface per query. Asks once. Joins records by name and by host, so two devices with the same name become one. No lookup of host names |
| `brutella/dnssd` | 2026-02, MIT | Only port 5353. Joins by name. Asks once. No lookup of host names |
| `grandcat/zeroconf`, `libp2p/zeroconf` | 2023-12, 2025-08, MIT | Hardly maintained. Only port 5353. Joins by name |
| `pion/mdns` | 2026-11, MIT | Looks up names and services, but uses `dnsmessage` of `golang.org/x/net`, which refuses a packet with a dot in the name of a device ("Desk v1.2") |
| `corecloser/go-mdns` | 2026-12, v0.1.0 | New, and without users |

Version 1 of `miekg/dns` only gets fixes; version 2 is on Codeberg. That is enough for packets that have not changed in years, and only one package uses it.

### 5.3 Config

- Every change is read, change, `PUT` with `If-Match` (FW §6.2). A 412 is exit code 6, and nothing is overwritten. An answer without an
  `ETag` is an error, because a change could then overwrite that of someone else.
- All fields are sent back as they came, also those that the CLI does not know.
- `config get <key>` prints one top-level field: a string without quotes, or any JSON value with `--json`. In text, the lines of a relay
  have the names that the device uses in its errors, such as `relays[0].pin`.
- `config set` takes top-level fields and types them like the current value. Relays are changed with `edit` or `apply`.
- `config edit` opens `$VISUAL` or `$EDITOR`, or else `vi`, on Windows `notepad`. If the device refuses the text, the editor opens again
  with the error on top, as a comment. Closing it without a change gives up. The text is never lost: on giving up, on a 412 and on any
  other error its path is printed, and `config apply` takes that file with its comment. The file is only replaced when the new text is complete.
  - `sh` reads the command of the editor, so it can have options and quotes. On Windows the CLI splits it at spaces outside of double quotes.
  - It needs a terminal and does not work with `--json`, because it is a question to the user.
- `config apply` takes the output of `config get --json`, `-` for stdin. It shows the differences first, on stderr. `--dry-run` stops there,
  has them as its result, and needs no token. It cannot find wrong values: only the device checks those, when it gets them.
  - The file replaces the config that the device has at that moment, so a change made after the file was written is among the differences.
  - A field that is twice in the file is an error.
- If `restart_required` is true, the CLI says so. `--restart` then restarts and waits until the device answers, and the result has
  `restart_required` as false. If only the restart fails, the message says that the config was saved.

**Restart.** The CLI sees one by the uptime in `/info`, compared with the time since an earlier answer, and only of the device with the same `id`.
It waits 60 s at most: a request that still runs then is stopped. If the connection breaks at the request, it looks for a restart too, for 6 s, before it reports the error.

### 5.4 Update

`device update` does what `scripts/ota.sh` does, which can then be removed from the firmware.

1. Read `/info`. If the running firmware is not confirmed, stop and say to wait 30 s. Check the token with `GET /auth`: the device can close
   the connection before the client has read why an upload was refused.
2. Get the image: the latest release, `--pre`, `--version`, or `--file`. Check that it is Lumicore's and for the device's chip. The SHA-256 of a
   release is checked against its `manifest.json`. A file has none, but the device checks the one that is in every image.
3. Look at `/info` again, because a download can take long. Upload with a progress bar. Other requests wait on the device during that time (FW §5.4).
4. Wait for the restart, for the build of the image, and for `confirmed`, up to 3 minutes.

- Success is reported only after `confirmed`. A return to the old firmware is "rolled back", exit code 7.
- If the device runs the build of the image already, nothing is sent. The result is `{"updated": false, ...}` with exit code 0. The same
  goes for the latest release if the device runs a newer version. `--version` also installs an older one.
- If the connection breaks, the CLI looks at what the device runs instead of guessing. If the old firmware still answers after 6 s, the image was
  not installed, because the device restarts about a second after that.
- With exit code 7 the `code` says more: `rolled_back`, `not_confirmed` (after 3 minutes), `not_updated` (the connection broke, and the old firmware runs),
  `other_build` (someone else updated the device), `update_unknown` (no answer).
- After Ctrl-C during the wait, the message says that the device goes on by itself.

**Releases** (`internal/release`) come from GitHub without an account. Pre-releases need `--version` or `--pre`.

- The latest one is `releases/latest/download/manifest.json`, and all others `releases/download/v<version>/`. Only `--pre` uses the API of GitHub, which allows
  60 requests per hour and address. It takes the highest version of the last 30 releases.
- Files are cached in `$XDG_CACHE_HOME/lumicore/releases/<version>`, `~/.cache` without it, also on macOS, and `%LocalAppData%` on Windows. A file from the cache is
  checked like a downloaded one. The manifest is always asked for, and the cached one used only if GitHub does not answer, with `--version`.
  A manifest is only stored after it was checked, so a bad answer never replaces a good one.
- Names, versions and sizes in the manifest are checked, because they become paths. The rules for names are those of all systems: no two that
  differ only in case, no `CON` or `nul.bin`, no dot at the end. A file has 32 MB at most, and the manifest 1 MB.
- From a folder, only regular files in it are read (`os.Root`). A link that leads out of it is an error, and so is a file longer than the manifest says,
  before anything of it is read. The same goes for the cache.
- A redirect from https to http is refused. A download that stands still
  for 30 s is an error.
- `HTTPS_PROXY` is used here, unlike for devices.

## 6. Effects

### 6.1 Push

- The slug is the file name without `.lua`, or `--slug`. Built-in slugs cannot be replaced.
- If the catalogue has the same `hash` already, nothing is sent.
- A `script_error` is printed as `fire2.lua:12: message`, with the path as it was given and without `error:` before it, so that
  editors can jump to it. With `--json` the message is the same, and `line` is a field.
- `effect pull` writes the script to stdout byte for byte, or escaped if that is a terminal. With `-o` it asks before it replaces a
  different file, and replaces it only when the new one is complete. What is not a regular
  file, such as a pipe or a device, is refused, except the null device. `--json` has `slug`, `hash` and `source`, or `file` with `-o`.

### 6.2 Dev

`effect dev fire2.lua` runs the script on the segment with `PUT /segments/{n}/live` and again on each save. Nothing is stored
on the device until `effect push`.

- It looks at the file 10 times a second, and reads it when two looks in a row see the same change. So it notices editors that
  replace the file instead of writing to it, does not read one that is still being written, and saves close together count as one. This needs no library,
  and works on network drives. (It was to watch the directory with events of the system.)
- A save without a change does nothing, except after the light was lost (below).
- A refused script leaves the last good version running. Its error is printed in the format of §6.1; the device calls the
  script `live`, so the CLI puts the file name in its place. The session can also start with a broken script.
- The device ends a live script 30 s after the last `PUT`. So the CLI repeats it every 10 s, but **looks first** with
  `GET /segments/{n}`: if somebody has selected something else meanwhile, it does not take the light back. It says so and waits for the next save.
- The session knows one owner of the light at a time: the version that it saw or was told last, or nobody. A `PUT` or `DELETE` for a live script is
  sent only once, also if the device is `busy`, and it looks again before each further try. A new version is sent again
  only if the segment still shows what it showed when the file was saved.
- **Limits.** The API has no conditional `PUT` or `DELETE`, so somebody's change in the few milliseconds between the look and the request
  is overwritten. And two clients with exactly the same script cannot be told apart, because only its hash is known.
- It reads the segment once per second. `live_error` is printed once. A script that failed is not sent again until it changes.
- If the device does not answer for a while, the session goes on, with one warning. If the device cannot be reached at the start, the command fails.
- Values changed with `segment set <n> -p` meanwhile are kept by the device between versions. While a script is live, `effect` is
  `null` and the device has no schema for it, so `segment set` sends the values as JSON types and lets the device check them.
- On Ctrl-C it sends `DELETE`, and the previous effect returns with its values. A request that runs may finish first, for up to 3 s,
  so that it cannot start the script afterwards. The script of somebody else is left alone, also if it is an earlier version of this one.
  After a version that failed nothing has to be ended, and the device forgets its error after 30 s. If the CLI is killed, the device ends the script after 30 s.
- **Ctrl-C is the normal end, so the exit code is 0**, also for `SIGTERM`. It is 130 only before the script was first sent. If the script
  could not be ended or stored, that error gives the exit code.
- `--push` stores the last good version at the end: the last one that was seen to run without an error. If there is none, the
  code is `nothing_to_push`. The name of a built-in effect is refused at the start.
- With `--json` each line has an `event`: `running` (with `hash` and `segment`), `refused` and `failed` (with `error`), `lost` and `ended` (with
  `segment`) and `pushed` (with `effect`). Errors of the script are events on stdout, because they do not end the command.
- Firmware without live scripts is named in the error.

### 6.3 Check (after the first release)

`effect check <file>...` finds syntax, manifest and runtime errors without a device, also in CI. It runs `lumicore-sim.wasm` of a
pinned firmware release (FW §5.8) in wazero, a WebAssembly runtime in pure Go.

- (unverified) The module is built for Emscripten's JavaScript loader. A trial must show which imports it needs and whether
  wazero can supply them. If not, the firmware could build a standalone variant.
- It says nothing about speed on a device.

---

## 7. USB

### 7.1 Flashing

`usb flash [--port P] [--version V | --pre | --dir D] [--erase | --keep]` uses `tinygo.org/x/espflasher` (BSD-3-Clause), v0.10.0.

Tried on 2026-12-26 and 27 on a classic ESP32 (Dig2Go, CH340, macOS):

| | Result |
|---|---|
| Write bootloader, partition table, OTA data and the 1.46 MB app image | Correct; Espressif's esptool 5.7.0 confirmed the app independently |
| Time for all parts | 71 s, against 28 s for the app alone with esptool at 460800 baud |
| Ctrl-C after 18 s of writing, then flashing again | Works. The board also started in between, because the same release was on it before |
| Erase the whole chip, then `usb setup` with flash, Wi-Fi, token and profile | Works, 88 s in all. The device has a new token |
| The same with a release that is downloaded, from a slow local server, and with LEDs | Works. The chip waited 14 s in the loader for the app image |
| Read flash | **Not usable.** Two reads of the same data differed and gave no error. The library ignores the checksum that the chip sends. esptool failed on the same read, but reported it |
| Cross-compile without cgo | macOS, Linux (amd64, arm64, arm) and Windows build. Only macOS was run |

Not tried: ESP32-S3, Windows and Linux.

- The CLI never depends on reading flash. After each part it asks the chip for the MD5 of what is in the flash, and compares it with the
  file. The library does that too, but goes on if it gets no answer.
- All parts, offsets and flash settings come from `manifest.json`, never from constants here. Each file's SHA-256 is checked first.
- **Before anything is erased** the CLI checks the bytes of the parts, whatever the manifest says about them:
  - There are exactly the four parts `bootloader`, `partition-table`, `otadata` and `app`, at places where the chip finds them. Their number and their size
    together, at most `min_flash_size` and 32 MB, are checked before any of them is read.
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
- It installs the latest release, or with `--version`, `--pre` another one, as `device update` (§5.4). `--dir` takes a folder with the files of
  a release, as `scripts/release.py` makes them. The release is looked for before the board is touched. Its files are downloaded when the chip is known, and
  all of them are there and checked before anything is erased. The checks of the parts above are the same for each source.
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
  left out with `--skip flash,wifi,profile,leds`, and a failure says which command goes on from there.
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
  - **LEDs:** pixel type, data pin, LED count and color order, from `--pixel-type`, `--data-pin`, `--clock-pin`, `--led-count` and `--color-order`. In a terminal those
    that are missing are asked for, with the device's current values as defaults. That is at the end, because only the device knows them. In a script they stay as
    they are, and without any of these options the step does nothing.
  - They are sent as in §5.3, followed by a restart if the device wants one. They are sent also without a difference, because the answer says whether an earlier change
    still waits for a restart.
  - The device checks the values. In a terminal its error leads back to the question, and the clock pin is only asked for then, because
    only `apa102` needs one. If the device names another use of the same pin, such as `relays[0].pin` or `button_pin`, the pin of the LEDs is asked for again, not the other.
    In a script it is an error with exit code 5, and the command to go on has `VALUE` for that field. The profile is stored then.
  - Before anything is erased the CLI finds what is wrong for each firmware and chip: no number, a pin below 0, no LEDs, or a color order that is not r, g and b
    once each. Which types and pins there are, only the device knows, so an unknown type is found at the end.
  - This step needs the token, so it reads that and the `id` also with `--skip profile`.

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
internal/discover/   mDNS: devices and .local names. Used by cli and api
internal/serial/     ports, Improv, token line
internal/flash/      wrapper around espflasher
internal/usbtest/    fake board on a serial port for tests
```

- `internal/cli` contains no HTTP or serial code; the other packages print nothing.
- Libraries stay behind our own packages, so that each can be replaced in one place.
- Go 1.27, pinned in `go.mod` and `mise.toml`. `gofmt`, `go vet` and `golangci-lint` in CI.

**Tests**

- The fake device in `internal/apitest` behaves like FW §6: token, `ETag`, error codes, restart, and an update with trial and rollback. It
  has its own clock, so tests of a 3 minute wait take no time.
- `internal/release/releasetest` makes images and releases, and serves them at the addresses of GitHub.
- `LUMICORE_TEST_HOST=<address> go test ./internal/apitest` sends the same requests to a real device, to check that the fake one still behaves like it.
  A config that must be refused goes there with an `If-Match` that never fits, so that it is not saved even if the device takes it.
- Golden files for help, text and JSON output of each command. The commands in the README must exist.
- `scripts/install` runs `install.sh` against a server with made-up releases, also cut off at many places, on macOS and Linux.
- `scripts/test-packages.sh` installs a snapshot in containers: `.deb`, `.rpm`, image, and the script with curl and with BusyBox.
- Improv and the token line are tested on recorded bytes, with a made-up token.
- `internal/usbtest` is a board on a port that takes the place of the library's loader and port, so the `usb` commands run in tests without one.
- `scripts/device-test.sh` runs the built binary against a real board. It restores state and config afterwards. Of the config it
  only changes `led_count`, never a pin, and it puts it back only if nobody else has changed it. The cleanup is done by
  `scripts/put-back`, which checks the `id` of the device on the same connection before each change. With an app image it also tests
  updates: a damaged image, one that crashes (made from it by `scripts/crash-image`), and the image itself, which the board keeps. It uses the
  firmware's `scripts/with-board.sh`, because other threads share the board.
- CI runs the tests on macOS, Linux and Windows.

---

## 9. Releases

A tag `v<version>` runs GoReleaser. CLI versions are independent of firmware versions.

| Platform | Files |
|---|---|
| macOS arm64, amd64 | `.tar.gz`, Homebrew, install script |
| Linux amd64, arm64, armv7 | `.tar.gz`, `.deb`, `.rpm`, container image on GHCR (no armv7), Homebrew (no armv7), install script |
| Windows amd64 | `.zip` with `lumicore.exe` |

- The archives have the completions, the licenses and the README. The packages and Homebrew install the completions, the install script only the program.
- `mise run snapshot` makes all of it in `dist` without publishing, and `mise run packages` also installs it in containers.
- **Homebrew:** the tap `andyshinn/homebrew-lumicore` has one formula. It installs the program of a release, or with `--HEAD` compiles `main`.
  A cask cannot do the second. GoReleaser has deprecated its formulas, so `scripts/formula` writes it from `checksums.txt`, and the workflow
  commits it. A pre-release does not change it. Without a release, `scripts/formula` writes one that only has `--HEAD`.
- **macOS builds are not signed.** Homebrew sets no quarantine mark for a formula, and the install
  script does not set it either. A file downloaded with a browser is blocked at first, which the README explains.
- **`install.sh`** is a file of each release and is run from `releases/latest/download`, so that it fits to the files. It takes the version from the names in
  `checksums.txt`, checks the SHA-256, and tries the program before it replaces an old one. It installs to `~/.local/bin` without `sudo`, unless told otherwise with
  `--dir`, and `--version` chooses another version. All of it is between `{` and `}`, so that a script that is cut off does nothing.
  Its address is fixed, and no variable changes it.
  The checksums come from the same place as the files: they find a broken download, not somebody who can change the release.
- The container is for network commands. mDNS and USB do not work in it without extra options. Its base has the certificates for downloads and a user without rights.
- **Licenses.** `scripts/licenses` collects those of everything that is linked, for all platforms together, and of Go itself. It fails, also in CI, for a module without a
  license or with a text that nobody has read. `reviewed.txt` has a fingerprint of each text that somebody has, without the years of the copyright.
  So a new dependency, or one with another text, needs a look at its license. The error has the line to add. What a module contains without saying so is listed there by hand: the stub of
  `espflasher`, which Espressif has under MIT or Apache 2.0.
- **The workflow** (`release.yml`) refuses a tag that is not `v<version>`, not on `main`, or older than another stable tag. It then runs all of CI, which also makes a snapshot and installs it in
  containers. Only if all of that passes, and the token can write to the tap, the job that publishes goes on: container image, GitHub release (a draft
  until all files are there), formula. These three cannot be done at once:
  - **If it fails before the GitHub release is out**, the run can be started again. It is the same commit, so at most the image is replaced by one with the same program.
    A draft that is left over must be deleted by hand. If the code has to change, release the next version.
  - **If the GitHub release is out**, a second run is refused. Release the next version.
  - Versions are published one after the other, and tags are compared again just before. Otherwise `latest`, the formula and the install script could go back to an older
    version. Tags count, and not only releases, because a version that failed halfway may have moved some of them. So there are no fixes for older versions.
- **Token for the tap:** the token of a workflow only works in its own repository. `HOMEBREW_TAP_TOKEN` is a fine-grained personal access token, only for the repository
  `andyshinn/homebrew-lumicore`, with "Contents: read and write" and nothing else. It expires, after a year at most.
- **Who can release** is decided by the settings of the repository, not by the workflow: a tag brings its own workflow, which could leave out all checks. So the token is a secret of
  the environment `release`, which only takes tags `v*` and **needs the approval of the owner** for each run. A tag ruleset for `v*` lets only the owner create, move and delete them.
  Before approving, look that the tag is on `main` and that CI has passed.
- `lumicore version` also shows the firmware of the device if a host is set. If that does not answer, it is only a warning. A wrong choice of the device is an error. The oldest supported firmware is the first
  release. If an endpoint is missing, the error says that the firmware does not have the function, instead of showing a bare 404.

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
- Only one thread can use a board at a time. C1, C2 and C5 need it briefly; C3 and C4 longest.
- A change in `api` or `output` that others need goes to `main` first, as its own small branch.

---

## 11. Open questions

- **Firmware releases.** There is none yet. `device update`, `usb flash` and C7 need the first one; until then they work with
  `--file` and `--dir`.
- **ESP32-S3.** No board was tried, so flashing one is not promised until it has been.
