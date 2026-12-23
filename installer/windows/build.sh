#!/bin/sh
# Builds TopFrag Stats' Windows installer on Linux: every Windows binary at the version in
# ui/Cargo.toml, then NSIS. Tools as on the dev VM: Go, Rust with the x86_64-pc-windows-gnullvm
# target and llvm-mingw, the .NET SDK, and NSIS unpacked in ~/.local/nsis.
# The icon: ui/assets/icon (tfparser.ico, made from tfparser.svg by ui/examples/make_icon.rs).
# Output: installer/windows/out/TopFrag Stats-<version>-setup.exe
# --programs-only: only the programs in installer/windows/out/stage, no installer.
# Without the update signing key (~/.config/tfparser/update-signing-key) the installer is made, but not
# the files the update check reads.
set -eu
programs_only=false
[ "${1:-}" = "--programs-only" ] && programs_only=true
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
version=$(sed -n 's/^version = "\(.*\)"$/\1/p' "$root/ui/Cargo.toml" | head -n1)
out="$here/out"
stage="$out/stage"
mingw=$(ls -d "$HOME"/.local/llvm-mingw-* | head -n1)
export PATH="$HOME/.local/go/bin:$HOME/.cargo/bin:$mingw/bin:$PATH"
rm -rf "$stage" && mkdir -p "$stage"

echo "TopFrag Stats $version"
ldflags="-X topfrag.org/tfparser/core/internal/config.Version=$version"
# Where installed copies look for new versions: the folder with latest.json, and the page for
# people. installer/update-source has both, one per line; without it the app has no update check.
if [ -f "$root/installer/update-source" ]; then
	{ read -r update_url; read -r update_page; } <"$root/installer/update-source"
	ldflags="$ldflags -X topfrag.org/tfparser/core/internal/update.URL=$update_url -X topfrag.org/tfparser/core/internal/update.Page=$update_page"
else
	echo "no installer/update-source: this build doesn't look for updates"
fi
# The icon in the Go programs: a resource object Go links from the package folder, removed after.
syso="$root/core/cmd/tfparserd/icon_windows_amd64.syso $root/core/cmd/tfparser-worker/icon_windows_amd64.syso"
trap 'rm -f $syso' EXIT
for f in $syso; do
	x86_64-w64-mingw32-windres -D "APP_VERSION=$(echo "$version" | tr . ,),0" -O coff -I "$root/ui/assets/icon" -i "$root/ui/assets/icon/tfparser.rc" -o "$f"
done
(cd "$root/core" &&
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "$ldflags" -o "$stage/tfparserd.exe" ./cmd/tfparserd &&
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build \
		-ldflags "$ldflags -X google.golang.org/protobuf/reflect/protoregistry.conflictPolicy=ignore" \
		-o "$stage/tfparser-worker.exe" ./cmd/tfparser-worker)
(cd "$root/ui" && cargo build -q --release --target x86_64-pc-windows-gnullvm)
cp "$root/ui/target/x86_64-pc-windows-gnullvm/release/tfparser-ui.exe" \
	"$root/ui/target/x86_64-pc-windows-gnullvm/release/tfparser-tray.exe" \
	"$mingw/x86_64-w64-mingw32/bin/libunwind.dll" "$stage/"
(cd "$root/downloader" && "$HOME/.dotnet/dotnet" publish -c Release -r win-x64 --self-contained \
	-p:PublishAot=false -p:PublishSingleFile=true -o "$out/downloader" --nologo -v q)
cp "$out/downloader/tfparser-downloader.exe" "$stage/"
python3 "$root/installer/licenses/collect.py" "$stage/LICENSES.txt"
if ! $programs_only && ! grep -q "^## $version\b" "$root/CHANGELOG.md"; then
	echo "CHANGELOG.md has nothing about $version" >&2
	exit 1
fi
if $programs_only; then
	echo "$stage"
	exit 0
fi

NSISDIR="$HOME/.local/nsis/usr/share/nsis" NSISCONFDIR="$HOME/.local/nsis/etc" \
	"$HOME/.local/nsis/usr/bin/makensis" -V2 -DVERSION="$version" -DSRC="$stage" -DICON="$root/ui/assets/icon/tfparser.ico" \
	-DOUT="$out/TopFragStats-$version-setup.exe" "$here/tfparser.nsi"
echo "$out/TopFragStats-$version-setup.exe"
if [ ! -f "$HOME/.config/tfparser/update-signing-key" ]; then
	echo "no update signing key: no latest.json"
	exit 0
fi
# What installed copies read: publish latest.json and latest.json.sig beside the installer.
(cd "$root/core" && go run ./cmd/signupdate -version "$version" -changelog "$root/CHANGELOG.md" "$out/TopFragStats-$version-setup.exe")
echo "$out/latest.json, $out/latest.json.sig"
