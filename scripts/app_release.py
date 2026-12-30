"""Writes what goes beside the installers of a release: latest.json, which the
app reads to know of a new version, and SHA256SUMS, which install.sh checks.

    app_release.py <folder> <version> <address of the release's files> [changelog]

What the app shows as new is the section of the version in CHANGELOG.md.
The Mac may be missing: run again with its files in the folder to add it.
"""

import hashlib
import json
import pathlib
import re
import sys
from datetime import datetime, timezone

# What the app of each platform downloads to update itself.
UPDATES = {
    "windows-x86_64": "Veronica-windows-x64-setup.exe",
    "linux-x86_64": "Veronica-linux-x86_64.AppImage",
    # One package for both processors of the Mac.
    "darwin-x86_64": "Veronica-macos.app.tar.gz",
    "darwin-aarch64": "Veronica-macos.app.tar.gz",
}


CHANGELOG = pathlib.Path(__file__).resolve().parent.parent / "CHANGELOG.md"


def notes_of(version, changelog):
    """The text under "## <version>", up to the next version."""
    text = pathlib.Path(changelog).read_text(encoding="utf-8")
    found = re.search(rf"^## {re.escape(version)}[ \t]*$(.*?)(?=^## |\Z)", text, re.M | re.S)
    if not found or not found[1].strip():
        sys.exit(f"falta escrever a versão {version} no {pathlib.Path(changelog).name}")
    return found[1].strip()


def main(folder, version, base, changelog=CHANGELOG):
    if not re.fullmatch(r"\d{1,6}\.\d{1,6}\.\d{1,6}", version):
        sys.exit(f"versão inválida: {version}")
    notes = notes_of(version, changelog)
    folder = pathlib.Path(folder)
    platforms = {}
    for platform, name in UPDATES.items():
        if platform.startswith("darwin") and not (folder / name).is_file():
            continue
        signature = folder / (name + ".sig")
        if not (folder / name).is_file() or not signature.is_file():
            sys.exit(f"falta {name} ou a assinatura")
        platforms[platform] = {"url": f"{base}/{name}", "signature": signature.read_text().strip()}
    sums = "".join(
        f"{hashlib.sha256(file.read_bytes()).hexdigest()}  {file.name}\n"
        for file in sorted(folder.iterdir())
        if file.name.startswith("Veronica-") and file.suffix != ".sig"
    )
    (folder / "SHA256SUMS").write_text(sums)
    latest = {
        "version": version,
        "notes": notes,
        "pub_date": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "platforms": platforms,
    }
    (folder / "latest.json").write_text(json.dumps(latest, indent=2) + "\n")


if __name__ == "__main__":
    main(*sys.argv[1:])
