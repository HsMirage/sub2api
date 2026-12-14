"""Pin fresh installations to a stable multi-architecture release."""

from pathlib import Path
import re
import sys

VERSION = r"[0-9]+\.[0-9]+\.[0-9]+"
IMAGE = r"ghcr\.io/hsmirage/sub2api:"
PINS = {
    ".env.example": (rf"^(?:SUB2API_VERSION=|APPLE_CONTAINER_SUB2API_IMAGE={IMAGE})", 2),
    "APPLE_CONTAINER.md": (rf"^(?:SUB2API_IMAGE|APPLE_CONTAINER_SUB2API_IMAGE)={IMAGE}", 2),
    "apple-container.sh": (rf"read_env_value APPLE_CONTAINER_SUB2API_IMAGE {IMAGE}", 1),
    **{f"docker-compose{suffix}.yml": (rf"{IMAGE}\$\{{SUB2API_VERSION:-", 1)
       for suffix in ("", ".local", ".standalone")},
}


def pin(directory, version):
    if not re.fullmatch(VERSION, version):
        raise ValueError("expected a stable release version")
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


if __name__ == "__main__":
    pin(Path("deploy"), sys.argv[1])
