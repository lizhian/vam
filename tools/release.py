#!/usr/bin/env python3
"""Prepare a tag build, validate its package matrix, and write SHA256SUMS."""
import argparse
import hashlib
import json
import pathlib
import re

ROOT = pathlib.Path(__file__).resolve().parents[1]
STEM = "vam"
ARCHES = ("amd64", "arm64")
# Runner and Viva format order for each supported target.
PLATFORMS = {
    "darwin": ("macos-15-intel", ("dmg", "zip")),
    "linux": ("ubuntu-24.04", ("tar.gz", "deb")),
    "windows": ("ubuntu-24.04", ("nsis", "zip")),
}


def version_of(tag):
    if not re.fullmatch(r"v(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)", tag):
        raise ValueError(f"expected vX.X.X, got {tag!r}")
    return tag[1:]


def manifest_with_version(text, version):
    import tomllib

    app = tomllib.loads(text).get("app")
    if not isinstance(app, dict) or not isinstance(app.get("version"), str):
        raise ValueError("viva.toml requires a string app.version")
    if app["version"] == version:
        return text

    # Limit the edit to the literal current value. The same assignment can
    # occur in another table or a multiline string. Reparse to prove the
    # changed span really is app.version. All bytes outside it are untouched.
    old = re.escape(app["version"])
    pattern = rf"""(?m)^[ \t]*version[ \t]*=[ \t]*(["'])({old})\1[ \t]*(?:#[^\r\n]*)?\r?$"""
    for match in re.finditer(pattern, text):
        start, end = match.span(2)
        candidate = text[:start] + version + text[end:]
        try:
            updated = tomllib.loads(candidate)
        except tomllib.TOMLDecodeError:
            continue
        if updated["app"]["version"] == version:
            return candidate
    raise ValueError("cannot locate the quoted app.version in viva.toml")


def prepare(version):
    manifest = ROOT / "viva.toml"
    embedded = ROOT / "internal/version/version.txt"
    if any(not path.is_file() or path.is_symlink() for path in (manifest, embedded)):
        raise ValueError("expected regular manifest and embedded version files")
    content = manifest_with_version(manifest.read_bytes().decode(), version)
    manifest.write_bytes(content.encode())
    embedded.write_bytes((version + "\n").encode())


def packages(version, target, arch):
    base = f"{STEM}-{version}-{target}-{arch}"
    for fmt in PLATFORMS[target][1]:
        if fmt == "deb":
            yield f"{STEM}_{version}_{arch}.deb"
        elif fmt == "nsis":
            yield f"{base}-setup.exe"
        else:
            yield f"{base}.{fmt}"


def expected(version, target=None, arch=None):
    return {
        name
        for platform in ([target] if target else PLATFORMS)
        for architecture in ([arch] if arch else ARCHES)
        for name in packages(version, platform, architecture)
    }


def matrix(version):
    directory = "bin/packages"
    builds = []
    for target, (runner, formats) in PLATFORMS.items():
        for arch in ARCHES:
            names = packages(version, target, arch)
            builds.append({
                "target": target,
                "arch": arch,
                "runner": runner,
                "formats": ",".join(formats),
                "directory": directory,
                "output": f"{directory}/{STEM}.app" if target == "darwin" else directory,
                "artifacts": "\n".join(f"{directory}/{name}" for name in names),
            })
    return {"include": builds}


def verify(directory, names):
    actual = set()
    for path in directory.iterdir():
        if path.is_symlink():
            raise ValueError(f"unexpected symbolic link: {path.name}")
        if path.is_file():
            actual.add(path.name)
    if actual != names:
        raise ValueError(f"package matrix mismatch; missing={sorted(names - actual)}, unexpected={sorted(actual - names)}")
    for name in names:
        if (directory / name).stat().st_size == 0:
            raise ValueError(f"empty package: {name}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=("prepare", "matrix", "verify", "checksums"))
    parser.add_argument("tag")
    parser.add_argument("--dir", type=pathlib.Path)
    parser.add_argument("--target", choices=PLATFORMS)
    parser.add_argument("--arch", choices=ARCHES)
    args = parser.parse_args()
    version = version_of(args.tag)
    if args.command == "matrix":
        print(json.dumps(matrix(version), separators=(",", ":")))
        return
    if args.command == "prepare":
        prepare(version)
        print(f"Preparing {args.tag}")
        return
    if args.dir is None:
        parser.error("--dir is required")
    if bool(args.target) != bool(args.arch):
        parser.error("--target and --arch must be supplied together")
    if args.command == "checksums" and args.target:
        parser.error("checksums requires the complete platform matrix")
    names = expected(version, args.target, args.arch)
    verify(args.dir, names)
    if args.command == "checksums":
        lines = []
        for name in sorted(names):
            with (args.dir / name).open("rb") as stream:
                digest = hashlib.file_digest(stream, "sha256").hexdigest()
            lines.append(f"{digest}  {name}\n")
        (args.dir / "SHA256SUMS").write_text("".join(lines))
    print(f"Verified {len(names)} packages for {args.tag}")


if __name__ == "__main__":
    main()
