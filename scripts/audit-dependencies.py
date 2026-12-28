#!/usr/bin/env python3
"""Looks up known vulnerabilities (osv.dev) of the libraries of the app and of its build.

One in the APK fails the audit. One in the build tools, which never reach a phone, is
only listed. govulncheck covers the Go modules, except for the torrent library: it is a
copy in this repository, which govulncheck has no version for, so it is looked up here.

Usage: audit-dependencies.py FILE   with the output of
  ./gradlew :app:dependencies --configuration releaseRuntimeClasspath
"""
import json
import re
import sys
import time
import urllib.request
import xml.etree.ElementTree as ET
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
TORRENT = "github.com/anacrolix/torrent"


def post(path: str, body: dict | None) -> dict:
    data = json.dumps(body).encode() if body is not None else None
    for attempt in range(4):
        try:
            request = urllib.request.Request("https://api.osv.dev/v1/" + path, data)
            with urllib.request.urlopen(request, timeout=60) as response:
                return json.load(response)
        except OSError:
            if attempt == 3:
                raise
            time.sleep(2 ** (attempt + 1))


def in_app(report: str) -> set[tuple[str, str]]:
    """The versions that Gradle settled on. A line ends in "group:name:asked -> used"."""
    found = set()
    for line in report.splitlines():
        m = re.match(r"^[|+\\ -]+([\w.-]+:[\w.-]+)(?::(\S+))?(?: -> (\S+))?", line)
        if m and "(c)" not in line and (version := m[3] or m[2]) and not version.startswith("{"):
            found.add((m[1], version))
    return found


def in_build() -> set[tuple[str, str]]:
    tree = ET.parse(ROOT / "android-app/gradle/verification-metadata.xml")
    return {(f"{c.get('group')}:{c.get('name')}", c.get("version")) for c in tree.iter() if c.tag.endswith("}component")}


def vulnerabilities(ecosystem: str, packages: list[tuple[str, str]]) -> dict[tuple[str, str], list[str]]:
    found = {}
    for i in range(0, len(packages), 500):
        part = packages[i:i + 500]
        answer = post("querybatch", {"queries": [
            {"package": {"ecosystem": ecosystem, "name": name}, "version": version} for name, version in part]})
        for package, result in zip(part, answer["results"], strict=True):
            if result.get("vulns"):
                found[package] = [v["id"] for v in result["vulns"]]
    return found


def show(found: dict[tuple[str, str], list[str]]) -> None:
    for (name, version), ids in sorted(found.items()):
        for i in ids:
            print(f"  {name} {version}: {i} {post('vulns/' + i, None).get('summary', '')}")


def main() -> int:
    if len(sys.argv) != 2:
        print(__doc__, file=sys.stderr)
        return 2
    app = in_app(Path(sys.argv[1]).read_text())
    if len(app) < 50:
        print(f"error: only {len(app)} libraries in the report", file=sys.stderr)
        return 2
    # An audit that finds nothing has to be able to find something.
    if not vulnerabilities("Maven", [("com.google.guava:guava", "19.0")]):
        print("error: osv.dev does not know a vulnerability that it should", file=sys.stderr)
        return 2
    build = in_build() - app
    torrent = re.search(rf"{TORRENT} v(\S+)", (ROOT / "go-engine/go.mod").read_text())[1]
    bad = vulnerabilities("Maven", sorted(app)) | vulnerabilities("Go", [(TORRENT, torrent)])
    print(f"In the app: {len(app)} Android libraries and {TORRENT} {torrent}, "
          f"{len(bad)} with a known vulnerability")
    show(bad)
    tools = vulnerabilities("Maven", sorted(build))
    print(f"Only in the build: {len(build)} libraries, {len(tools)} with a known vulnerability")
    show(tools)
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
