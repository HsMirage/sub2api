import shutil
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest

from deployment_versions import PINS, pin, sync


class DeploymentVersions(unittest.TestCase):
    def setUp(self):
        root = Path(__file__).resolve().parents[2]
        tmp = TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.deploy = self.root / "deploy"
        self.deploy.mkdir()
        self.version = self.root / "backend/cmd/server/VERSION"
        self.version.parent.mkdir(parents=True)
        self.version.write_text("8.1.9\n")
        for filename in PINS:
            shutil.copyfile(root / "deploy" / filename, self.deploy / filename)

    def files(self):
        return {p.name: p.read_bytes() for p in self.deploy.iterdir()}

    def test_refresh_only_template_pins(self):
        (self.deploy / ".env").write_text("SUB2API_VERSION=1.0.0\n")
        original_postgres = next(line for line in self.files()[".env.example"].splitlines()
                                 if line.startswith(b"APPLE_CONTAINER_POSTGRES_IMAGE="))
        pin(self.deploy, "8.16.32")
        first = self.files()
        self.assertEqual(first[".env"], b"SUB2API_VERSION=1.0.0\n")
        for filename, (_, count) in PINS.items():
            self.assertEqual(first[filename].count(b"8.16.32"), count)
        self.assertIn(b"${SUB2API_VERSION:-8.16.32}", first["docker-compose.yml"])
        self.assertIn(original_postgres, first[".env.example"].splitlines())
        pin(self.deploy, "8.16.32")
        self.assertEqual(self.files(), first)

    def test_reject_nonstable_or_incomplete_templates_before_writes(self):
        original = self.files()
        for version in ("latest", "8.16.32-rc1", "8.16.32+build", "v8.16.32"):
            with self.assertRaises(ValueError):
                pin(self.deploy, version)
        self.assertEqual(self.files(), original)
        (self.deploy / "docker-compose.standalone.yml").write_text("services: {}\n")
        before = self.files()
        with self.assertRaises(ValueError):
            pin(self.deploy, "8.16.32")
        self.assertEqual(self.files(), before)

    def test_out_of_order_releases_never_downgrade_either_version(self):
        pin(self.deploy, "8.1.9")
        original = self.files()
        sync(self.root, "8.1.11", multiarch=False)
        self.assertEqual(self.files(), original)
        self.assertEqual(self.version.read_text(), "8.1.11\n")
        sync(self.root, "8.1.10", multiarch=True)
        promoted = self.files()
        for filename, (_, count) in PINS.items():
            self.assertEqual(promoted[filename].count(b"8.1.10"), count)
        self.assertEqual(self.version.read_text(), "8.1.11\n")
        sync(self.root, "8.1.9", multiarch=True)
        self.assertEqual(self.files(), promoted)
        self.assertEqual(self.version.read_text(), "8.1.11\n")

    def test_incomplete_release_does_not_advance_version(self):
        pin(self.deploy, "8.1.9")
        (self.deploy / "docker-compose.yml").write_text("services: {}\n")
        before = self.files()
        with self.assertRaises(ValueError):
            sync(self.root, "8.1.10", multiarch=True)
        self.assertEqual(self.version.read_text(), "8.1.9\n")
        self.assertEqual(self.files(), before)
