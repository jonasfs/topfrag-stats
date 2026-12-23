# TFParser

Stats from your own CS2 and CS:GO demos, on your PC. TFParser reads the demos you have, can download
the demos of your new matchmaking matches, and shows your matches, maps, weapons, utility, duels and
rating over time.

**[Download the latest version for Windows](https://github.com/jonasfs/tfparser/releases/latest)**

It's a beta: if something goes wrong, open an issue here. Settings > About > "Show the file" has a debug
file that helps. Read it before you attach it: it can contain folder paths with your user name, and
SteamIDs.

## What's in this repository

- **The releases of TFParser.** The app is free to use, but it isn't open source.
- **The source code of its downloader**, `tfparser-downloader.exe`: the small separate program that logs in
  to Steam, asks for the links of your demos and reads your match history page. It uses
  [SteamKit2](https://github.com/SteamRE/SteamKit), and with this source you can build it with your own
  version of that library.

The downloader gets one command from TFParser on its standard input and answers on its standard output;
`proto/tfparser/download/v1/download.proto` describes both. You log in with a QR code, so it never sees your
password. It writes no files.

## Building the downloader

You need the [.NET 10 SDK](https://dotnet.microsoft.com/download).

```
cd downloader
dotnet run -- selftest
dotnet publish -c Release -r win-x64 --self-contained -p:PublishAot=false -p:PublishSingleFile=true -o out
```

To use your build, quit TFParser and replace `tfparser-downloader.exe` in
`%LOCALAPPDATA%\Programs\TFParser` with the one in `out`.

To build it with a changed SteamKit2, replace its `PackageReference` in `Downloader.csproj` with a
`ProjectReference` to your copy of `SteamKit2.csproj`. TFParser uses the unmodified version 4.0.0-beta.2,
[commit 082594a](https://github.com/SteamRE/SteamKit/tree/082594a0d52fb8b3db112a5ed2e1587b85bab963).

## Licenses

- The source code in this repository: MIT, see [LICENSE](LICENSE). That doesn't include the TFParser app in the
  releases, its name or its logo.
- SteamKit2: LGPL 2.1, see [SteamKit2-LICENSE.txt](SteamKit2-LICENSE.txt).
- Everything else in the app: `LICENSES.txt` in TFParser's folder, or Settings > About > "Show licenses".

TFParser isn't affiliated with or endorsed by Valve. Counter-Strike and Steam are trademarks of Valve
Corporation.
