import hashlib
import json
import os
import re
import subprocess
import sys
import time
from pathlib import Path

APP = Path("apps/client")
# Published tags before the directory migration retain the old tree.
LEGACY_APP = Path("apps/android-mygo")
CONFIG = APP / "mygo.json"
README = APP / "README.md"
DIST = Path("dist")
SITE = "https://tv.370125.xyz/downloads"
MAIN = "refs/heads/main"
PENDING = "refs/heads/automation/android-release/"
LEGACY_PENDING = "refs/heads/automation/android-mygo-release/"
RELEASE_FIELDS = "assets,isDraft,isPrerelease,tagName,targetCommitish,url"


def command(*args):
    result = subprocess.run(args, capture_output=True, text=True, encoding="utf-8")
    if result.returncode:
        raise RuntimeError(f"{' '.join(map(str, args[:3]))}: {result.stderr.strip()}")
    return result.stdout.strip()


def git(*args):
    return command("git", *args)


def ref(name):
    return git("ls-remote", "origin", name).partition("\t")[0]


def release(tag, optional=False):
    result = subprocess.run(
        ["gh", "release", "view", tag, "--json", RELEASE_FIELDS],
        capture_output=True, text=True, encoding="utf-8",
    )
    if optional and result.returncode and result.stderr.strip() == "release not found":
        return None
    if result.returncode:
        raise RuntimeError(f"Cannot read release {tag}: {result.stderr.strip()}")
    return json.loads(result.stdout)


def app_at(commit):
    if git("ls-tree", "--name-only", commit, CONFIG.as_posix()):
        return APP
    return LEGACY_APP


def app_changes(previous, head, *, code_only=False):
    # Compare relative names inside the two trees. A directory move on its
    # own must not count as changing every Android feature.
    before = f"{previous}:{app_at(previous).as_posix()}"
    after = f"{head}:{app_at(head).as_posix()}"
    exclude = (":(exclude)mygo.json", ":(exclude)README.md") if code_only else ()
    return git("diff", "--name-only", before, after, "--", *exclude)


def config(commit):
    data = json.loads(git("show", f"{commit}:{app_at(commit).as_posix()}/mygo.json"))
    return data["version"], data["android"]["versionCode"]


def outputs(**values):
    with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as stream:
        for key, val in values.items():
            print(f"{key}={val}", file=stream)


def next_version(version):
    match = re.fullmatch(r"(\d+\.\d+\.)(\d+)", version)
    if not match:
        raise RuntimeError(f"Unexpected Android version {version}")
    return match[1] + str(int(match[2]) + 1)


def validate_release(info, commit):
    if info["isPrerelease"] or info["targetCommitish"] != commit:
        raise RuntimeError("Release exists with a different commit or channel")


def prepare(pending):
    if os.environ["GITHUB_REF"] != MAIN:
        raise RuntimeError("Dispatch this workflow on main")
    head = ref(MAIN)
    commit = ref(pending)
    if commit:
        git("fetch", "--no-tags", "origin", pending)
        parent = git("rev-parse", f"{commit}^")
        version, code = config(commit)
        previous, previous_code = config(parent)
        if head not in (parent, commit) or version != next_version(previous) or code != previous_code + 1:
            raise RuntimeError("Pending release no longer matches main or its parent version")
    else:
        if head != os.environ["GITHUB_SHA"]:
            raise RuntimeError("main advanced after dispatch. Start from the current main.")
        if git("ls-remote", "origin", PENDING + "*", LEGACY_PENDING + "*"):
            raise RuntimeError("A release is pending. Rerun that release before starting another.")
        entries = json.loads(command(
            "gh", "release", "list", "--limit", "100", "--exclude-drafts",
            "--exclude-pre-releases", "--json", "tagName,publishedAt",
        ))
        latest = max((item for item in entries if item["tagName"].startswith("client-v")),
                     key=lambda item: item["publishedAt"])["tagName"]
        previous, previous_code = config(head)
        if latest != f"client-v{previous}":
            raise RuntimeError("main version differs from the latest public Android release")
        git("merge-base", "--is-ancestor", latest, head)
        changes = app_changes(latest, head, code_only=True)
        if not changes:
            raise RuntimeError("No Android app changes since the last release")
        version, code = next_version(previous), previous_code + 1
        if code > 2100000000:
            raise RuntimeError("Android versionCode would exceed the store limit")
        if ref(f"refs/tags/client-v{version}") or release(f"client-v{version}", optional=True):
            raise RuntimeError("Next Android tag or release already exists")
        CONFIG.write_text(
            CONFIG.read_text(encoding="utf-8")
            .replace(f'"version": "{previous}"', f'"version": "{version}"', 1)
            .replace(f'"versionCode": {previous_code},', f'"versionCode": {code},', 1),
            encoding="utf-8",
        )
        README.write_text(re.sub(
            r"版本 \d+\.\d+\.\d+（versionCode \d+）",
            f"版本 {version}（versionCode {code}）", README.read_text(encoding="utf-8"), count=1,
        ), encoding="utf-8")
        git("add", "--", CONFIG.as_posix(), README.as_posix())
        git("-c", "user.name=github-actions[bot]", "-c",
            "user.email=41898282+github-actions[bot]@users.noreply.github.com",
            "commit", "-m", f"Release Android {version}")
        commit = git("rev-parse", "HEAD")
        if config(commit) != (version, code) or ref(MAIN) != head:
            raise RuntimeError("Release version did not update or main advanced during preparation")
        git("push", f"--force-with-lease={pending}:", "origin", f"{commit}:{pending}")

    tag = f"client-v{version}"
    info = release(tag, optional=True)
    if info:
        validate_release(info, commit)
    published = bool(info and not info["isDraft"])
    outputs(commit=commit, tag=tag, published=str(published).lower())


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def verify_assets(info, version, code, local=False):
    name = f"moontvplus-phone-{version}-release-signed.apk"
    expected = (name, f"{name}.json", "SHA256SUMS")
    assets = {asset["name"]: asset for asset in info["assets"]}
    if set(assets) - set(expected):
        raise RuntimeError("Unexpected assets on release")
    if local:
        apk = DIST / name
        sha = digest(apk)
        with apk.open("rb") as stream:
            prefix = hashlib.sha256(stream.read(262144)).hexdigest()
        manifest = json.loads((DIST / f"{name}.json").read_text(encoding="utf-8"))
        if manifest != {"Version": version, "VersionCode": code, "Size": apk.stat().st_size,
                        "SHA256": sha, "PrefixSHA256": prefix}:
            raise RuntimeError("Signed APK does not match its CI manifest")
        if (DIST / "SHA256SUMS").read_text(encoding="utf-8").strip() != f"{sha}  {name}":
            raise RuntimeError("Signed APK does not match SHA256SUMS")
        for filename, asset in assets.items():
            path = DIST / filename
            if asset["state"] != "uploaded" or asset["size"] != path.stat().st_size or (
                asset["digest"] != f"sha256:{digest(path)}"
            ):
                raise RuntimeError(f"Draft contains a different asset: {filename}")
    return expected, assets


def release_notes(commit, version, code):
    parent = git("rev-parse", f"{commit}^")
    previous, _ = config(parent)
    subjects = git("log", "--no-merges", "--format=%h %s", f"client-v{previous}..{parent}",
                   "--", APP.as_posix(), LEGACY_APP.as_posix())
    notes = [
        f"MoonTVPlus Android {version}，versionCode {code}。包名为 `com.moontvplus.phone`，"
        "支持 Android 8.0 及以上，包含 arm64-v8a 和 x86_64。", "",
        "### Android 更新内容", "",
    ]
    paths = app_changes(f"client-v{previous}", parent)
    for pattern, label in (
        (r"(?m)^home", "首页和推荐"), (r"(?m)^(?:watch|player|screen_awake|source_recovery)", "播放和换源"),
        (r"(?m)^(?:source_search|catalog)", "寻片和目录"), (r"(?m)^(?:update|release_update|MoonUpdate)", "应用内更新"),
    ):
        if re.search(pattern, paths):
            notes.append(f"- 更新{label}。")
    if subjects:
        notes.extend(["", "相关提交", "", *(f"- {line}" for line in subjects.splitlines())])
    notes.extend([
        "", "同名 .apk.json 用于应用内更新，SHA256SUMS 用于校验下载。", "",
        f"[正式签名构建]({os.environ['GITHUB_SERVER_URL']}/{os.environ['GITHUB_REPOSITORY']}"
        f"/actions/runs/{os.environ['GITHUB_RUN_ID']})",
    ])
    return "\n".join(notes)


def publish(pending, commit, tag):
    if ref(pending) != commit:
        raise RuntimeError("Release ref missing or changed")
    git("fetch", "--no-tags", "origin", pending)
    parent = git("rev-parse", f"{commit}^")
    version, code = config(commit)
    if tag != f"client-v{version}":
        raise RuntimeError("Tag does not match the signed commit")
    tag_ref = f"refs/tags/{tag}"
    head, tagged = ref(MAIN), ref(tag_ref)
    if (head, tagged) not in ((parent, ""), (commit, commit)):
        raise RuntimeError("main or release tag changed during the build")
    info = release(tag, optional=True)
    if info:
        validate_release(info, commit)
    if info and not info["isDraft"]:
        if (head, tagged) != (commit, commit):
            raise RuntimeError("Public release is missing its matching main and tag")
        print(info["url"])
        return
    expected, assets = verify_assets(info or {"assets": []}, version, code, local=True)
    if info is None:
        command("gh", "release", "create", tag, "--draft", "--latest=false", "--target", commit,
                "--title", f"MoonTVPlus Android {version}", "--notes", release_notes(commit, version, code))
    missing = [str(DIST / name) for name in expected if name not in assets]
    if missing:
        command("gh", "release", "upload", tag, *missing)
    info = release(tag)
    validate_release(info, commit)
    _, uploaded = verify_assets(info, version, code, local=True)
    if not info["isDraft"] or set(uploaded) != set(expected):
        raise RuntimeError("Complete verified draft required before changing main")
    if (head, tagged) == (parent, ""):
        git("push", "--atomic", f"--force-with-lease={MAIN}:{parent}",
            f"--force-with-lease={tag_ref}:", "origin", f"{commit}:{MAIN}", f"{commit}:{tag_ref}")
    elif ref(MAIN) != commit or ref(tag_ref) != commit:
        raise RuntimeError("Published refs changed before opening the draft")
    command("gh", "release", "edit", tag, "--draft=false", "--prerelease=false", "--latest=false")
    print(release(tag)["url"])


def download(url, path):
    command("curl", "--fail", "--silent", "--show-error", "--location",
            "--max-time", "120", "--retry", "3", "--retry-all-errors", url, "--output", str(path))


def verify(pending, commit, tag):
    info = release(tag)
    validate_release(info, commit)
    if info["isDraft"] or ref(f"refs/tags/{tag}") != commit:
        raise RuntimeError("Expected a public release at the signed commit")
    version = tag.removeprefix("client-v")
    expected, assets = verify_assets(info, version, None)
    if set(assets) != set(expected) or any(asset["state"] != "uploaded" for asset in assets.values()):
        raise RuntimeError("Public release assets are incomplete")
    DIST.mkdir(exist_ok=True)
    apk, manifest_name, sums = expected
    for name in (manifest_name, sums):
        download(assets[name]["url"], DIST / name)
        if assets[name]["digest"] != f"sha256:{digest(DIST / name)}":
            raise RuntimeError(f"Public asset hash mismatch: {name}")
    manifest = json.loads((DIST / manifest_name).read_text(encoding="utf-8"))
    update_url = f"{SITE}/moontvplus-phone-latest.apk"
    for attempt in range(12):
        download(f"{SITE}/latest.json", DIST / "latest.json")
        site = json.loads((DIST / "latest.json").read_text(encoding="utf-8"))
        if (site["version"], site["versionCode"]) == (version, manifest["VersionCode"]):
            break
        if attempt < 11:
            time.sleep(10)
    else:
        raise RuntimeError("Cloudflare update manifest did not advance")
    if site["apk"] != {"name": "moontvplus-phone-latest.apk", "url": update_url,
                       "size": manifest["Size"], "sha256": manifest["SHA256"]}:
        raise RuntimeError("Cloudflare APK metadata mismatch")
    download(update_url, DIST / apk)
    verify_assets(info, version, manifest["VersionCode"], local=True)
    if ref(pending):
        git("push", f"--force-with-lease={pending}:{commit}", "origin", f":{pending}")
    print(f"Android {version} published and verified: {info['url']}")


def main():
    pending = PENDING + os.environ["GITHUB_RUN_ID"]
    task = sys.argv[1]
    if task == "prepare":
        prepare(pending)
    else:
        commit, tag = os.environ["RELEASE_COMMIT"], os.environ["RELEASE_TAG"]
        {"publish": publish, "verify": verify}[task](pending, commit, tag)


if __name__ == "__main__":
    main()
