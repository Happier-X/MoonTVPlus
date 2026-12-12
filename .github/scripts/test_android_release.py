"""Offline migration rehearsal. Never contact a remote or use a real APK."""
import contextlib
import hashlib
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest import mock

import android_release as release


class AndroidReleaseTest(unittest.TestCase):
    def test_migration(self):
        with tempfile.TemporaryDirectory() as directory, contextlib.chdir(directory):
            self.rehearse()

    def rehearse(self):
        git = release.git
        git("init", "-q", "-b", "main")
        git("config", "user.name", "Fixture")
        git("config", "user.email", "fixture@example.invalid")
        git("config", "commit.gpgsign", "false")
        old = release.LEGACY_APP
        old.mkdir(parents=True)
        (old / "mygo.json").write_text(
            '{"version": "1.9.53", "android": {"versionCode": 65, "minSdk": 26}}', encoding="utf-8")
        (old / "README.md").write_text("版本 1.9.53（versionCode 65）", encoding="utf-8")
        (old / "home.go").write_text("package main\n", encoding="utf-8")
        git("add", "apps")
        git("commit", "-qm", "old release")
        git("tag", "client-v1.9.53")
        git("mv", old.as_posix(), release.APP.as_posix())
        git("commit", "-qm", "rename")
        self.assertEqual(release.config("client-v1.9.53"), ("1.9.53", 65))
        self.assertEqual(release.app_changes("client-v1.9.53", "HEAD", code_only=True), "")
        (release.APP / "player.go").write_text("package main\n", encoding="utf-8")
        git("add", "apps")
        git("commit", "-qm", "update player")
        head = git("rev-parse", "HEAD")
        self.assertEqual(release.app_changes("client-v1.9.53", head), "player.go")
        refs = {release.MAIN: head}
        pending = release.PENDING + "123"
        tag = "client-v1.9.54"
        released = {}
        commands = []
        local = release.command

        def command(tool, *args):
            if tool == "git":
                if args[0] == "ls-remote":
                    self.assertIn(release.LEGACY_PENDING + "*", args)
                    return ""
                if args[0] == "fetch":
                    return ""
                if args[0] == "push":
                    if "--atomic" in args:
                        self.assertTrue(released["isDraft"])
                        self.assertEqual(len(released["assets"]), 3)
                        refs[release.MAIN] = refs["refs/tags/" + tag] = refs[pending]
                    elif args[-1] == ":" + pending:
                        del refs[pending]
                    else:
                        refs[pending] = git("rev-parse", "HEAD")
                    return ""
                return local(tool, *args)
            self.assertEqual(tool, "gh")
            self.assertEqual(args[0], "release")
            commands.append(args[1])
            if args[1] == "list":
                return '[{"tagName":"client-v1.9.53","publishedAt":"2026-01-01"}]'
            self.assertEqual(args[2], tag)
            if args[1] == "create":
                self.assertIn("--draft", args)
                self.assertIn("更新播放和换源", args[-1])
                self.assertNotIn("更新首页和推荐", args[-1])
                released.update(isDraft=True, isPrerelease=False, targetCommitish=refs[pending],
                                url="offline", assets=[])
            elif args[1] == "upload":
                for path in map(Path, args[3:]):
                    released["assets"].append(dict(name=path.name, url=path.name, state="uploaded",
                                                   digest="sha256:" + release.digest(path), size=path.stat().st_size))
            else:
                self.assertEqual(args[1], "edit")
                self.assertIn("--latest=false", args)
                released["isDraft"] = False
            return ""

        env = dict(GITHUB_REF=release.MAIN, GITHUB_SHA=head, GITHUB_OUTPUT="out",
                   GITHUB_SERVER_URL="https://example.invalid", GITHUB_REPOSITORY="test/app", GITHUB_RUN_ID="123")
        with mock.patch.dict(os.environ, env), mock.patch.object(release, "command", command), \
                mock.patch.object(release, "ref", lambda name: refs.get(name, "")), \
                mock.patch.object(release, "release", lambda *a, **kw: released.copy() or None):
            release.prepare(pending)
            commit = refs[pending]
            release.prepare(pending)
            self.assertEqual(refs[pending], commit)
            self.assertEqual(release.config(commit), ("1.9.54", 66))
            self.assertIn("1.9.54（versionCode 66）", release.README.read_text(encoding="utf-8"))
            release.DIST.mkdir()
            apk = release.DIST / "moontvplus-phone-1.9.54-release-signed.apk"
            apk.write_bytes(b"mock" * 70000)
            sha = release.digest(apk)
            meta = dict(Version="1.9.54", VersionCode=66, Size=apk.stat().st_size,
                        SHA256=sha, PrefixSHA256=hashlib.sha256(apk.read_bytes()[:262144]).hexdigest())
            apk.with_suffix(".apk.json").write_text(json.dumps(meta), encoding="utf-8")
            (release.DIST / "SHA256SUMS").write_text(f"{sha}  {apk.name}", encoding="utf-8")
            release.publish(pending, commit, tag)
            self.assertEqual(commands, ["list", "create", "upload", "edit"])
            self.assertEqual(refs[release.MAIN], commit)
            latest = dict(version="1.9.54", versionCode=66, apk=dict(
                name="moontvplus-phone-latest.apk", url=release.SITE + "/moontvplus-phone-latest.apk",
                size=meta["Size"], sha256=sha))
            (release.DIST / "latest.json").write_text(json.dumps(latest), encoding="utf-8")
            with mock.patch.object(release, "download"):
                release.verify(pending, commit, tag)
            self.assertNotIn(pending, refs)


if __name__ == "__main__":
    unittest.main()
