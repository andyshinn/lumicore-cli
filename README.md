# Lumicore CLI

`lumicore` flashes, sets up, controls and updates [Lumicore](https://github.com/andyshinn/lumicore) LED controllers, and
runs effect scripts on them while you write them. It is one program without dependencies, for macOS, Linux and Windows.

## Install

**There is no release yet**, neither of this program nor of the firmware. Until then, install the newest code with Homebrew and
`--HEAD`, or build it yourself. The other ways below are for the first release. `lumicore usb setup` and `lumicore device update`
then need firmware that you built: see `--dir` and `--file` in their help.

**macOS or Linux**, with Homebrew:

```bash
brew install andyshinn/lumicore/lumicore          # the latest release
brew install --HEAD andyshinn/lumicore/lumicore   # or the newest code, which it compiles
```

`brew upgrade --fetch-HEAD lumicore` updates the second one.

**Build it yourself**, with [mise](https://mise.jdx.dev):

```bash
git clone https://github.com/andyshinn/lumicore-cli && cd lumicore-cli
mise trust && mise install && mise run build   # makes ./lumicore
```

**macOS or Linux**, with a script. It checks the SHA-256 of the download and installs to `~/.local/bin`, without `sudo`:

```bash
curl -fsSL https://github.com/andyshinn/lumicore-cli/releases/latest/download/install.sh | sh
```

For another folder or version, end the line with `| sh -s -- --dir ~/bin --version 1.2.3`.

**Files for all systems** are in the [releases](https://github.com/andyshinn/lumicore-cli/releases):

| System | File | Install |
|---|---|---|
| Debian, Ubuntu | `.deb` | `sudo apt install ./lumicore_*.deb` |
| Fedora, openSUSE | `.rpm` | `sudo dnf install ./lumicore_*.rpm`, or `zypper` |
| Linux, macOS | `.tar.gz` | Unpack it, and move `lumicore` to a folder in your `PATH` |
| Windows | `.zip` | Unpack it, and move `lumicore.exe` to a folder in your `PATH` |

The programs are not signed. macOS therefore blocks one that you downloaded with a browser, until you remove the mark of the
browser: `xattr -d com.apple.quarantine lumicore`. This is not needed with Homebrew or the script. Windows can show a warning too.

**Container**, only for commands over the network. mDNS and USB do not work in it, so use the IP address of the device:

```bash
docker run --rm ghcr.io/andyshinn/lumicore-cli state get --host 192.168.1.40
```

The packages and Homebrew install the completion for your shell. Otherwise see `lumicore completion --help`.

## First steps

Connect an ESP32 board over USB. This installs the firmware, connects it to your Wi-Fi, asks about the LEDs, and stores the address and the
token of the device as the profile `desk`:

```bash
lumicore usb setup --name desk
lumicore profile use desk
```

On Linux you may have to be in the group `dialout` or `uucp` to use the port.

If the device is in your network already, find it and store it. The command asks for its token, which `lumicore usb token` shows:

```bash
lumicore device discover
lumicore profile add desk --host 192.168.1.40
lumicore profile use desk
```

A device that is slow or just restarting can be missing from the list. `lumicore device discover --wait 30s` looks for longer.

Control it:

```bash
lumicore state set --power on --brightness 40%
lumicore effect list
lumicore effect show fire
lumicore segment set 0 --effect fire -p cooling=80
lumicore preset save evening
lumicore preset apply evening
```

And look after it:

```bash
lumicore config set led_count=60 --restart
lumicore device update
```

`lumicore` lists the commands, `lumicore state` what one of them can do, and `lumicore state set --help` explains that.
`lumicore help state set` does the same.

Most commands have a short form, which the help shows in parentheses: `lumicore d i` is `lumicore device info`.

## Write effects

```bash
lumicore effect dev myfire.lua
```

This runs the script on the device each time you save it. Errors are shown as `myfire.lua:12: message`.
If the device refuses a script, the last good version goes on. If a script fails while it runs, the old effect comes back until the next save.
Nothing is stored on the device. Ctrl-C brings the old effect back. To store the script:

```bash
lumicore effect push myfire.lua
```

## Choose the device

A command is for one device: that of `--host` or `--profile`, or else of these variables, or else of the profile chosen with `profile use`.
Without any of them it is an error.

| Variable | |
|---|---|
| `LUMICORE_HOST` | Address of the device |
| `LUMICORE_PROFILE` | Name of a profile |
| `LUMICORE_TOKEN` | Token of the device. There is also `--token-file`, but no option for the token itself, because others could see it |
| `LUMICORE_JSON=1` | Like `--json` |
| `LUMICORE_PORT` | Serial port for `lumicore usb` |
| `LUMICORE_WIFI_PASSWORD` | For `lumicore usb setup` and `lumicore usb wifi` |

Profiles are in `~/.config/lumicore/config.toml`, or in `$XDG_CONFIG_HOME/lumicore` if that is set, and on Windows in `%AppData%\lumicore`. The file has the tokens, so keep it to yourself.

## Scripts

With `--json`, stdout has one JSON document, and errors are JSON on stderr: `{"error": {"code": "...", "message": "..."}}`. Commands that go on, such as
`effect dev`, write one object per line. `completion` always writes the script for the shell. Nothing asks questions. Commands that delete something need `--yes`.

| Exit code | |
|---|---|
| 0 | Done |
| 1 | Another error |
| 2 | Wrong usage, or no device was chosen |
| 3 | The device or the port cannot be reached |
| 4 | The token is missing or wrong |
| 5 | The device refused the request |
| 6 | Somebody else changed the config |
| 7 | The update did not work, or the device went back to the old firmware |
| 130 | Stopped with Ctrl-C. Not `effect dev`: Ctrl-C is its normal end, so that is 0 |

## More

- [Firmware](https://github.com/andyshinn/lumicore), with the HTTP API and how to write effects
- [Design](docs/DESIGN.md): all commands, JSON, exit codes and decisions
- [CLAUDE.md](CLAUDE.md): work on the code. `mise install && mise run build` makes `./lumicore`
- [MIT license](LICENSE). The licenses of the libraries are in each release
