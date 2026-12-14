"""Pin fresh installations to a stable multi-architecture release."""

import argparse
from pathlib import Path
import re

VERSION = r"[0-9]+\.[0-9]+\.[0-9]+"
IMAGE = r"ghcr\.io/hsmirage/sub2api:"
PINS = {
    ".env.example": (rf"^(?:SUB2API_VERSION=|APPLE_CONTAINER_SUB2API_IMAGE={IMAGE})", 2),
    "APPLE_CONTAINER.md": (rf"^(?:SUB2API_IMAGE|APPLE_CONTAINER_SUB2API_IMAGE)={IMAGE}", 2),
    "apple-container.sh": (rf"read_env_value APPLE_CONTAINER_SUB2API_IMAGE {IMAGE}", 1),
    **{f"docker-compose{suffix}.yml": (rf"{IMAGE}\$\{{SUB2API_VERSION:-", 1)
       for suffix in ("", ".local", ".standalone")},
}


def version_key(version):
    if not re.fullmatch(VERSION, version):
        raise ValueError("expected a stable release version")
    return tuple(map(int, version.split(".")))


def pin(directory, version):
    version_key(version)
    updates = {}
    for filename, (prefix, expected) in PINS.items():
        path = directory / filename
        source = path.read_text(encoding="utf-8")
        pattern = rf"({prefix})({VERSION})(?=$|[ )}}])"
        updated, count = re.subn(pattern, rf"\g<1>{version}", source, flags=re.M)
        if count != expected:
            raise ValueError(f"{filename}: expected {expected} image pins, found {count}")
        if updated != source:
            updates[path] = updated
    for path, updated in updates.items():
        path.write_text(updated, encoding="utf-8")


def sync(root, version, multiarch):
    """Advance the binary and multi-architecture pins independently."""
    target = version_key(version)
    version_file = root / "backend/cmd/server/VERSION"
    current = version_key(version_file.read_text(encoding="utf-8").strip())
    if multiarch:
        deploy = root / "deploy"
        env = (deploy / ".env.example").read_text(encoding="utf-8")
        pins = re.findall(rf"^SUB2API_VERSION=({VERSION})$", env, re.M)
        if len(pins) != 1:
            raise ValueError("expected exactly one SUB2API_VERSION")
        if target >= version_key(pins[0]):
            pin(deploy, version)
    if target > current:
        version_file.write_text(version + "\n", encoding="utf-8")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("version")
    parser.add_argument("--sync", choices=("true", "false"), metavar="MULTIARCH")
    args = parser.parse_args()
    if args.sync is None:
        pin(Path("deploy"), args.version)
    else:
        sync(Path("."), args.version, args.sync == "true")
