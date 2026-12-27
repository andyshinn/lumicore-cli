# CLAUDE.md

`lumicore` is a command-line program for Lumicore LED controllers, in Go with Kong.

`docs/DESIGN.md` is the source of truth for commands, output, exit codes and milestones. Read the sections you
touch, and update it when a decision changes. The firmware is in `andyshinn/lumicore`: §6 of its `docs/DESIGN.md`
is the API, and `components/lc_http/src/http_api.cpp` is the code behind it.

## Commands

```bash
mise install                          # Go, golangci-lint, shellcheck, actionlint, GoReleaser
mise run check                        # what CI checks: lint, test, cross and licenses at the same time
mise run build                        # ./lumicore
mise run packages                     # the files of a release, installed in containers. Publishes nothing. CONTAINER=podman without Docker
go test ./internal/cli -run State     # some tests
go test ./internal/cli -update        # write the golden files. Read their diff before you commit it
LUMICORE_TEST_HOST=<address> go test -count=1 ./internal/apitest    # is the fake device still like a real one?
../lumicore/scripts/with-board.sh scripts/device-test.sh <address>  # the built binary with a real device
```

- Always use `with-board.sh` of the firmware for a test board, because other threads share it. Keep holds short, and
  brightness at 40 or lower.
- `scripts/device-test.sh` also tests `usb` if `LUMICORE_PORT` is set, and flashes a release from `LUMICORE_TEST_RELEASE`.
- When you try the binary by hand, set `XDG_CONFIG_HOME` to a temporary folder. Never touch the user's config file.

## Layout

- `cmd/lumicore/`: main, nothing else
- `internal/cli/`: the commands, one file per noun. No HTTP and no serial code
- `internal/api/`: the only HTTP client for devices, one file per endpoint group
- `internal/apitest/`: the fake device, one file per endpoint group
- `internal/discover/`: the only mDNS client. Its answers are from anybody, so they never prove what a device is
- `internal/profile/`: the config file, and the choice of host and token
- `internal/serial/`: ports, the log with the token, Improv. `internal/flash/`: the only user of espflasher. `internal/usbtest/`: a fake
  board for both; in `internal/cli` tests use `board(t)`
- `internal/release/`: releases of the firmware: manifest, checksums, downloads, cache. `releasetest/` makes some for tests
- `internal/output/`: results, errors, exit codes, questions, progress. The other packages print nothing
- `scripts/licenses/`: the licenses of what is linked. Read that of a new dependency, then add it to `reviewed.txt`

A release is a tag `v<version>` on `main`: `.goreleaser.yaml`, `install.sh` and §9 of the design.

## Add a command

1. **`internal/api/<group>.go`**: types with the device's field names, and a method on `Client` that returns `Result[T]`.
   A field is required in the answer unless it is
   a pointer or has `omitempty`. Use `get` and `sendJSON`, or `c.Do` for other bodies. `Path("presets", name)` encodes names. Set `Auth: true` if the
   firmware wants the token: `Do` then checks the device's `id` first. Retries, redirects and errors are done there too.
2. **`internal/apitest/<group>.go`**: a function that returns its routes, added to `New`, and the state as a field of `Device` below the
   comment of your milestone. `route.auth` checks the token, `route.limit` the size. Read bodies with `parseObject` and
   `field`. Add requests to `contract_test.go` and run it against a board.
3. **`internal/cli/<noun>.go`**: replace `Stub` in the struct with the verbs or fields. The command then appears in the help of its noun by
   itself; do not edit `cli.go`. `Run(app *App) error` is always the same:

   ```go
   client, err := app.Client()       // or app.TokenClient(), first of all, if it needs the token
   ...
   result, err := client.Something(app.Ctx)
   ...
   return app.Out.Result(result.Raw, func(t *output.Text) { t.Field("Name", "%s", result.Value.Name) })
   ```

   Completion follows from this struct. Fixed values that the device checks go into the tag `values:"a,b"`, and an argument that is a file has the name
   `file` or the placeholder `FILE`, `PATH` or `FOLDER`.

4. **Tests** in `<noun>_test.go` with `on(t, device)` and `golden`, `must` or `fails`. Then `-update` for the help.
5. A part in `scripts/device-test.sh` that restores what it changes.

`state.go` in each of the three packages is the example.

## Rules

- `Out.Result` once per command: stdout has the result and nothing else. Give it the device's `Raw`, so that no field is lost.
  Commands that run on use `Out.Event`. `Note`, `Warn` and `Progress` go to stderr.
- `Text` and the messages escape what they get, so pass texts of the device as they are. Never write to stdout or stderr around `output`.
- Wait with `app.clock`, never with `time`. In tests it moves the clock of the fake device. `restart` in `wait.go` restarts and waits.
- `Out.File` is for a file of the device on stdout. An error in a file has `Located: true`, so that it starts with `file:line:`.
- `app.TokenClient` keeps to the device that answers first. Set `SameDevice` for a read that a later change depends on.
- Wait for a device with `app.poll`, which also ends a request that hangs. Pass on the context that it gives.
- Return errors as they are; `internal/cli/errors.go` gives them their exit code. Use `output.Usage` for wrong usage, and
  `&output.Error{...}` if the command knows better. Codes and exit codes are an interface.
- `app.Confirm` before deleting something. Change the config file only with `app.ChangeProfiles`, after all questions and requests.
- Let the device check values. Only check here what the device cannot, and never have a list of effects or their parameters.
- **The token** has the type `api.Token`, which prints as `[hidden]`. Never put `string(token)` into a message, and never ask for it
  with a flag. `session.run` in the tests fails if a command shows it. The token of a real board never goes into files of the
  repository, commits or reports.
- Few dependencies. Each stays behind one of our packages; `.golangci.yml` checks that.
