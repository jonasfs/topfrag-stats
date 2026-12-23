#!/usr/bin/env python3
"""Writes LICENSES.txt: the license texts of everything the Windows programs contain.

    collect.py <out file>        run by installer/windows/build.sh, with its PATH

The texts come from the exact packages built: Go modules, Rust crates, NuGet packages, and the
runtimes linked in. Packages that ship no license file have theirs in texts/, from the project's own
repository. Stops the build when a package has none, or when the downloader gained a package.
"""
import glob
import json
import os
import re
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(HERE))
HOME = os.path.expanduser("~")
TARGET = "x86_64-pc-windows-gnullvm"
FILE = re.compile(r"(licen[sc]e|copying|notice|unlicense|copyright|patents)", re.I)
APACHE = "+apache"
# Crates without a license file: the text in texts/, "+apache" adds the Apache License 2.0.
CRATES = {
    r"iced_.*": ["iced"], r"lyon(_.*)?": ["lyon"], r"profiling(-procmacros)?": ["profiling"], r"zune-.*": ["zune"],
    r"gpu-alloc(-types)?": ["gpu-alloc", APACHE], r"gpu-descriptor(-types)?": ["gpu-descriptor", APACHE], r"svg_fmt": [APACHE],
    r"clipboard-win": ["clipboard-win"], r"hexf-parse": ["hexf-parse"], r"simd_helpers": ["simd_helpers"], r"spirv": ["spirv"], r"tonic-prost": ["tonic-prost"],
}
NUGET = {"protobuf-net": "protobuf-net", "protobuf-net.core": "protobuf-net", "google.protobuf": "google.protobuf", "zstdsharp.port": "zstdsharp.port"}
BUILD_ONLY = {"grpc.tools", "microsoft.dotnet.ilcompiler", "microsoft.net.illink.tasks"}


# A license's own words: some projects' files only refer to it, which isn't enough.
WHOLE = re.compile(r"permission is hereby granted|redistribution and use|TERMS AND CONDITIONS|permission to use, copy|provided .as.is|unencumbered|"
                   r"Creative Commons Legal|OPEN FONT LICENSE|GNU LESSER GENERAL PUBLIC LICENSE\s+Version|granted, free of charge", re.I)


def run(cmd, cwd, **env):
    return subprocess.run(cmd, cwd=os.path.join(ROOT, cwd), env={**os.environ, **env}, check=True, capture_output=True, text=True).stdout


def read(path):
    with open(path, encoding="utf-8", errors="replace") as f:
        t = f.read().replace("\r\n", "\n").replace("\ufeff", "")
    if path.endswith(".html"):
        t = re.sub(r"<(style|head)\b.*?</\1>", "", t, flags=re.S)
        t = re.sub(r"<[^>]+>", "", t)
        for a, b in (("&lt;", "<"), ("&gt;", ">"), ("&quot;", '"'), ("&#39;", "'"), ("&#x27;", "'"), ("&nbsp;", " "), ("&amp;", "&")):
            t = t.replace(a, b)
        t = re.sub(r"\n\s*\n+", "\n\n", t)
    return t.strip("\n")


def files(folder):
    """The license files of a package: at its top, or in a LICENSES folder. Code isn't one."""
    out = []
    for f in sorted(os.listdir(folder)):
        p = os.path.join(folder, f)
        if not FILE.match(f) or f.endswith((".rs", ".go", ".toml")):
            continue
        out += [p] if os.path.isfile(p) else [q for q in sorted(glob.glob(p + "/**", recursive=True)) if os.path.isfile(q)]
    return out


def one(pattern):
    found = sorted(glob.glob(pattern))
    if not found:
        sys.exit(f"collect.py: nothing at {pattern}")
    return found[-1]


def main():
    parts, missing = [], []  # (section, name, [texts])

    def add(section, name, paths):
        texts = [read(p) for p in paths]
        if any(WHOLE.search(t) for t in texts):
            parts.append((section, name, texts))
        else:
            missing.append(name)

    add("TopFrag Stats", "TopFrag Stats (GPL-3.0-only)", [ROOT + "/LICENSE"])
    add("TopFrag Stats", "Its downloader's source (MIT)", [ROOT + "/downloader/LICENSE"])

    text = lambda n: os.path.join(HERE, "texts", n + ".txt")

    meta = json.loads(run(["cargo", "metadata", "--locked", "--format-version", "1", "--filter-platform", TARGET], "ui"))
    linked = {tuple(l.split()[:2]) for l in run(["cargo", "tree", "--locked", "-e", "normal", "--target", TARGET, "--prefix", "none"], "ui").splitlines() if l.strip()}
    crates = sorted((p for p in meta["packages"] if (p["name"], "v" + p["version"]) in linked and p["name"] != "tfparser-ui"), key=lambda p: p["name"])
    apache = next(f for p in crates for f in files(os.path.dirname(p["manifest_path"])) if f.endswith("LICENSE-APACHE") and "TERMS AND CONDITIONS" in read(f) and "[yyyy]" in read(f))
    for p in crates:
        found = files(os.path.dirname(p["manifest_path"]))
        if not found:
            names = next((v for k, v in CRATES.items() if re.fullmatch(k, p["name"])), [])
            found = [apache if n == APACHE else text(n) for n in names]
        by = ", ".join(re.sub(r"\s*<.*?>", "", a) for a in p["authors"])
        add("The window and the tray (Rust)", f"{p['name']} {p['version']} ({p['license']}){', by ' + by if by else ''}", found)

    mods = run(["go", "list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}\t{{.Dir}}{{end}}{{end}}", "./cmd/tfparserd", "./cmd/tfparser-worker"], "core", GOOS="windows", GOARCH="amd64", CGO_ENABLED="0")
    for line in sorted({l for l in mods.splitlines() if l.strip()}):
        name, folder = line.split("\t")
        add("The background service and the demo parser (Go)", name, files(folder))

    down = "The downloader (.NET)"
    with open(os.path.join(ROOT, "downloader/obj/project.assets.json")) as f:
        assets = json.load(f)
    for key, lib in sorted(assets["libraries"].items()):
        name, version = key.lower().split("/")
        if lib["type"] != "package" or name in BUILD_ONLY or name.startswith("runtime."):
            continue
        folder = os.path.join(HOME, ".nuget/packages", name, version)
        found = files(folder) + [os.path.join(folder, f) for f in sorted(os.listdir(folder)) if f.upper() == "THIRD-PARTY-NOTICES.TXT"]
        if name in NUGET:
            found = [text(NUGET[name])] + ([apache] if name.startswith("protobuf-net") else []) + found
        elif name == "system.io.hashing":
            found = [one(HOME + "/.nuget/packages/microsoft.netcore.app.runtime.win-x64/*/LICENSE.TXT")] + found
        label = f"{key.replace('/', ' ')}"
        if name == "steamkit2":
            label += " (LGPL-2.1-only), unmodified; its source: https://github.com/SteamRE/SteamKit; the downloader's: https://github.com/jonasfs/topfrag-stats"
            found.append(text("lgpl-2.1"))  # its own file only refers to it
        add(down, label, found)
    net = os.path.dirname(one(HOME + "/.nuget/packages/microsoft.netcore.app.runtime.win-x64/*/LICENSE.TXT"))
    add(down, f".NET runtime {os.path.basename(net)}", [net + "/LICENSE.TXT", net + "/THIRD-PARTY-NOTICES.TXT"])

    mingw, rust = one(HOME + "/.local/llvm-mingw-*"), run(["rustc", "--print", "sysroot"], "ui").strip()
    mw = mingw + "/x86_64-w64-mingw32/share/mingw32/COPYING."
    rest = "Fonts, runtimes and the installer"
    add(rest, "Inter font (SIL Open Font License 1.1)", [ROOT + "/ui/assets/fonts/Inter-OFL.txt"])
    add(rest, "Barlow Condensed font (SIL Open Font License 1.1)", [ROOT + "/ui/assets/fonts/BarlowCondensed-OFL.txt"])
    add(rest, "Go standard library and runtime", [run(["go", "env", "GOROOT"], "core").strip() + "/LICENSE"])
    add(rest, "Rust standard library", [rust + "/share/doc/rust/COPYRIGHT-library.html"])
    add(rest, "LLVM libunwind and compiler-rt", [mingw + "/LICENSE.TXT"])
    add(rest, "MinGW-w64 runtime", [mw + "MinGW-w64-runtime.txt", mw + "winpthreads.txt"])
    add(rest, "NSIS, which made the installer", [HOME + "/.local/nsis/usr/share/doc/nsis/copyright"])
    if missing:
        sys.exit("collect.py: no license text for " + ", ".join(missing) + ". Add it to installer/licenses/texts and CRATES or NUGET.")

    # Each text once: packages point at it by number.
    ids, texts = {}, []
    out = ["TopFrag Stats is free software: you can share it and change it under the GNU General Public License,",
           "version 3 (text [1]). It comes with no warranty. Its source: https://github.com/jonasfs/topfrag-stats", "",
           "It contains other open-source software, under licenses of its own. Thank you to everyone who made it.", "",
           "First every component, with the numbers of its license texts; then the texts.", ""]
    section = None
    for sec, name, ts in parts:
        if sec != section:
            section = sec
            out += ["", sec, "-" * len(sec)]
        nums = []
        for t in ts:
            k = " ".join(t.split())
            if k not in ids:
                ids[k] = len(texts) + 1
                texts.append(t)
            if ids[k] not in nums:
                nums.append(ids[k])
        out.append(f"{name}  [{', '.join(map(str, nums))}]")
    for i, t in enumerate(texts, 1):
        out += ["", "", "=" * 78, f"[{i}]", "=" * 78, "", t]
    with open(sys.argv[1], "w", encoding="utf-8-sig", newline="\r\n") as f:
        f.write("\n".join(out) + "\n")
    print(f"licenses: {len(parts)} components, {len(texts)} texts")


main()
