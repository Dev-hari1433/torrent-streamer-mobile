#!/usr/bin/env python3
"""Collects the licences of everything inside the APK for the licence screen.

The Go modules and their texts come from the build itself, and the versions of the Android
libraries from the version catalogue.

Usage: licences.py write | check
"""
import json
import os
import re
import subprocess
import sys
import tomllib
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
OUT = ROOT / "android-app/app/src/main/assets/licences.json"
TAGS = "-tags=nosqlite,noboltdb,nowebtorrent"
SOURCE = "https://github.com/Dev-hari1433/torrent-streamer-mobile"

# Name, key in the version catalogue, licence, where the source is.
ANDROID = [
    ("Jellyfin FFmpeg decoder for Media3, with FFmpeg", "jellyfin-ffmpeg", "GPL-3.0",
     "https://github.com/jellyfin/jellyfin-androidx-media"),
    ("AndroidX Media3", "media3", "Apache-2.0", "https://github.com/androidx/media"),
    ("Jetpack Compose and Material 3", "compose-bom", "Apache-2.0", "https://github.com/androidx/androidx"),
    ("AndroidX Core", "core", "Apache-2.0", "https://github.com/androidx/androidx"),
    ("AndroidX Activity", "activity", "Apache-2.0", "https://github.com/androidx/androidx"),
    ("AndroidX Lifecycle", "lifecycle", "Apache-2.0", "https://github.com/androidx/androidx"),
    ("AndroidX DataStore", "datastore", "Apache-2.0", "https://github.com/androidx/androidx"),
    ("Kotlin", "kotlin", "Apache-2.0", "https://github.com/JetBrains/kotlin"),
    ("Kotlin Coroutines", "coroutines", "Apache-2.0", "https://github.com/Kotlin/kotlinx.coroutines"),
    ("Kotlin Serialization", "serialization", "Apache-2.0", "https://github.com/Kotlin/kotlinx.serialization"),
    ("Guava", "guava", "Apache-2.0", "https://github.com/google/guava"),
    ("Okio", None, "Apache-2.0", "https://github.com/square/okio"),
    ("Material Symbols", None, "Apache-2.0", "https://github.com/google/material-design-icons"),
    ("LLVM libc++", None, "Apache-2.0 with LLVM exception", "https://github.com/llvm/llvm-project"),
]


def name_of(text: str) -> str:
    """Every text in the build has to be known here, so that a new kind of licence is noticed."""
    for mark, name in [
        ("Mozilla Public License", "MPL-2.0"),
        ("GNU LESSER GENERAL PUBLIC LICENSE", "LGPL"),
        ("GNU GENERAL PUBLIC LICENSE", "GPL"),
        ("Apache License", "Apache-2.0"),
        ("Permission is hereby granted, free of charge", "MIT"),
        ("Neither the name", "BSD-3-Clause"),
        ("Redistribution and use in source and binary forms", "BSD-2-Clause"),
        ("free and unencumbered software", "Unlicense"),
        ("Permission to use, copy, modify, and/or distribute", "ISC"),
    ]:
        if mark.lower() in text.lower():
            return name
    raise SystemExit(f"error: unknown licence:\n{text[:400]}")


def go_modules():
    env = os.environ | {"GOOS": "android", "GOARCH": "arm64", "CGO_ENABLED": "1"}
    listed = subprocess.run(
        ["go", "list", TAGS, "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}{{end}}",
         "./torrentengine"],
        cwd=ROOT / "go-engine", env=env, check=True, capture_output=True, text=True,
    ).stdout
    for line in sorted(set(listed.split("\n")) - {""}):
        path, version, folder = line.split("\t")
        files = sorted(f for f in Path(folder).iterdir() if re.match(r"(?i)(licen[sc]e|copying|notice)", f.name))
        if not files:
            raise SystemExit(f"error: {path} has no licence file")
        yield path, version, "\n\n".join(f.read_text().strip() for f in files)


def build() -> dict:
    versions = tomllib.loads((ROOT / "android-app/gradle/libs.versions.toml").read_text())["versions"]
    texts: list[str] = []

    def number(text: str) -> int:
        text = text.replace("\r\n", "\n").strip()
        if text not in texts:
            texts.append(text)
        return texts.index(text)

    gpl = number((ROOT / "licences/GPL-3.0.txt").read_text())
    apache = number((ROOT / "licences/Apache-2.0.txt").read_text())
    llvm = number((ROOT / "licences/LLVM-exception.txt").read_text())
    components = [{"name": "Torrent Streamer", "version": "", "licence": "GPL-3.0", "source": SOURCE, "texts": [gpl]}]
    for name, key, licence, source in ANDROID:
        used = {"GPL-3.0": [gpl], "Apache-2.0": [apache]}.get(licence, [llvm, apache])
        components.append(
            {"name": name, "version": versions[key] if key else "", "licence": licence, "source": source, "texts": used})
    go_licence = subprocess.run(["go", "env", "GOROOT"], check=True, capture_output=True, text=True, cwd=ROOT / "go-engine")
    go_version = re.search(r"^go (\S+)", (ROOT / "go-engine/go.mod").read_text(), re.M)[1]
    components.append({"name": "Go", "version": go_version, "licence": "BSD-3-Clause", "source": "https://go.dev",
                       "texts": [number((Path(go_licence.stdout.strip()) / "LICENSE").read_text())]})
    for path, version, text in go_modules():
        ours = path == "github.com/anacrolix/torrent"
        components.append({
            "name": path, "version": version + (", changed by this app" if ours else ""), "licence": name_of(text),
            "source": f"{SOURCE}/tree/main/go-engine/third_party/torrent" if ours else f"https://pkg.go.dev/{path}@{version}",
            "texts": [number(text)],
        })
    return {"components": components, "texts": texts}


def main():
    mode = sys.argv[1] if len(sys.argv) == 2 else ""
    if mode not in ("write", "check"):
        raise SystemExit(__doc__)
    new = json.dumps(build(), ensure_ascii=False, indent=1) + "\n"
    if mode == "write":
        OUT.parent.mkdir(exist_ok=True)
        OUT.write_text(new)
    elif not OUT.exists() or OUT.read_text() != new:
        raise SystemExit("error: the licence list is out of date, run scripts/licences.py write")
    print(f"{len(json.loads(new)['components'])} components, {len(new) // 1024} KB")


main()
