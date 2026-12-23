# TopFrag Stats

Stats from your own CS2 and CS:GO demos, on your PC. TopFrag Stats reads the demos you have, can download
the demos of your new matchmaking matches, and shows your matches, maps, weapons, utility, duels and
rating over time. Your stats stay on your PC.

**[Download the latest version for Windows](https://github.com/jonasfs/topfrag-stats/releases/latest)**

It's a beta: if something goes wrong, open an issue here. Settings > About > "Show the file" has a debug
file that helps. Read it before you attach it: it can contain folder paths with your user name, and
SteamIDs.

## How it's made

TopFrag Stats is a few programs that work together. In the code it's called `tfparser`, its name up to 0.9.1:

| Folder | Program | What it does |
|---|---|---|
| `ui` | `tfparser-ui`, `tfparser-tray` (Rust, [Iced](https://iced.rs)) | The window, and the tray icon on Windows |
| `core` | `tfparserd` (Go) | The background service: watches your demo folders and keeps the library (SQLite) |
| `core` | `tfparser-worker` (Go, [demoinfocs](https://github.com/markus-wa/demoinfocs-golang)) | Parses one demo and exits, so a broken demo can't take the service down |
| `downloader` | `tfparser-downloader` (C#, [SteamKit2](https://github.com/SteamRE/SteamKit)) | Logs in to Steam, asks for your demos' links and reads your match history page |
| `proto` | | The messages between them |
| `installer` | | The Windows installer, and the list of licenses |

The window talks to the service on `127.0.0.1` only. Your Steam key and login are kept in Windows
Credential Manager, or the Secret Service on Linux; your password is never saved. Map pictures, rank badges and
weapon icons are read from your own CS2 install: none of Valve's art is in this repository.

## Building

You need Go 1.27, a recent stable Rust, and the .NET 10 SDK.

In `core`:

```
go build -o bin/ ./cmd/tfparserd
go build -o bin/ -ldflags "-X google.golang.org/protobuf/reflect/protoregistry.conflictPolicy=ignore" ./cmd/tfparser-worker
```

In `ui`:

```
cargo build --release
```

In `downloader`:

```
dotnet publish -c Release --self-contained -p:PublishAot=false -p:PublishSingleFile=true -o out
```

Put the programs from `core/bin`, `ui/target/release` and `downloader/out` in one folder and start
`tfparser-ui`. It starts the service itself. `--data-dir <folder>` keeps a library apart from your real one.

Tests: `cargo test` in `ui`, and in `core` `go test ./...` with the same `-ldflags`. After changing a `.proto` file, run `buf generate` in
`proto`.

`installer/windows/build.sh` makes the Windows installer on Linux; what it needs is at its top. Updates are
only accepted when they're signed with TopFrag Stats' own key, so if you publish your own version, change the
key in `core/internal/update/update.go` and the addresses in `installer/update-source`.

### The downloader with your own SteamKit2

Replace the `PackageReference` to SteamKit2 in `downloader/Downloader.csproj` with a `ProjectReference` to your
copy of `SteamKit2.csproj`, build it as above with `-r win-x64`, quit TopFrag Stats, and replace
`tfparser-downloader.exe` in `%LOCALAPPDATA%\Programs\TopFrag Stats` (`TFParser` there if you first installed it before 0.9.2). It uses the unmodified version 4.0.0-beta.2,
[commit 082594a](https://github.com/SteamRE/SteamKit/tree/082594a0d52fb8b3db112a5ed2e1587b85bab963).

## License

TopFrag Stats is free software: you can use, share and change it under the
[GNU General Public License, version 3](LICENSE). Copyright (c) 2026 Jonas Ferreira Santos.

- The source in `downloader` and `proto/tfparser/download` is also available under the [MIT license](downloader/LICENSE).
- SteamKit2 is under the LGPL 2.1: [its license](downloader/SteamKit2-LICENSE.txt).
- The fonts in `ui/assets/fonts` are under the SIL Open Font License, beside them.
- Everything else in the app: `LICENSES.txt` in TopFrag Stats' folder, or Settings > About > "Show licenses".

TopFrag Stats isn't affiliated with or endorsed by Valve. Counter-Strike and Steam are trademarks of Valve
Corporation.
