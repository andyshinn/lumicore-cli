# Lumicore CLI

`lumicore` controls and sets up [Lumicore](https://github.com/andyshinn/lumicore) LED controllers. It is under development: there is no release yet.

```bash
mise install && mise run build
./lumicore device discover
./lumicore state set --power off --host lumicore.local
./lumicore --help
```

- [Design](docs/DESIGN.md): commands, JSON output, exit codes, milestones
- [CLAUDE.md](CLAUDE.md): working on the code
