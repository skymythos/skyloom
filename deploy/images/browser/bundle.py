#!/usr/bin/env python3
"""Install the pinned Chrome for Testing archive into a runtime image."""

import hashlib
import json
import os
import shutil
import stat
import sys
import tempfile
import urllib.parse
import urllib.request
import zipfile


MAX_EXTRACTED_BYTES = 1024 * 1024 * 1024
DOWNLOAD_TIMEOUT_SECONDS = 120


def fail(message):
    raise RuntimeError(message)


def read_manifest(path, architecture):
    with open(path, encoding="utf-8") as manifest_file:
        manifest = json.load(manifest_file)
    platform = manifest.get("platforms", {}).get(architecture)
    if not isinstance(platform, dict):
        fail("unsupported browser architecture: " + architecture)
    for key in ("url", "sha256", "directory", "size"):
        if key not in platform:
            fail("browser manifest is missing " + key)
    if not isinstance(manifest.get("version"), str) or not manifest["version"]:
        fail("browser manifest version is missing")
    if len(platform["sha256"]) != 64 or any(char not in "0123456789abcdef" for char in platform["sha256"]):
        fail("browser manifest SHA256 is invalid")
    if not isinstance(platform["size"], int) or platform["size"] <= 0:
        fail("browser manifest size is invalid")
    if not platform["directory"] or "/" in platform["directory"] or platform["directory"] in (".", ".."):
        fail("browser manifest directory is invalid")
    if not platform["url"].startswith("https://"):
        fail("browser archive URL must use HTTPS")
    return manifest["version"], platform


def archive_url(official_url):
    mirror = os.environ.get("FUSION_BROWSER_DOWNLOAD_BASE_URL", "")
    if not mirror:
        return official_url
    source = urllib.parse.urlsplit(mirror)
    if (source.scheme != "https" or not source.netloc or source.username is not None
            or source.password is not None or source.query or source.fragment):
        fail("browser build mirror must be an HTTPS base URL without credentials, query or fragment")
    path = urllib.parse.urlsplit(official_url).path
    prefix = "/chrome-for-testing-public/"
    if not path.startswith(prefix):
        fail("browser manifest does not identify an official release path")
    return mirror.rstrip("/") + "/" + path[len(prefix):]


def download_archive(url, expected_size, expected_sha256, temporary_directory):
    archive_path = os.path.join(temporary_directory, "browser.zip")
    digest = hashlib.sha256()
    total = 0
    request = urllib.request.Request(url, headers={"User-Agent": "Fusion-browser-bundler/1"})
    with urllib.request.urlopen(request, timeout=DOWNLOAD_TIMEOUT_SECONDS) as response:
        with open(archive_path, "wb") as archive_file:
            while True:
                chunk = response.read(1024 * 1024)
                if not chunk:
                    break
                total += len(chunk)
                if total > expected_size:
                    fail("browser archive exceeds its pinned size")
                digest.update(chunk)
                archive_file.write(chunk)
    if total != expected_size:
        fail("browser archive size mismatch: expected %d, got %d" % (expected_size, total))
    if digest.hexdigest() != expected_sha256:
        fail("browser archive SHA256 mismatch")
    return archive_path


def safe_member_name(info, expected_directory):
    name = info.filename
    if not name or "\\" in name or name.startswith("/") or "//" in name:
        fail("unsafe browser archive path: " + repr(name))
    parts = name.split("/")
    if parts[-1] == "":
        parts.pop()
    if not parts or any(part in ("", ".", "..") for part in parts):
        fail("unsafe browser archive path: " + repr(name))
    if parts[0] != expected_directory:
        fail("unexpected browser archive root: " + repr(name))
    unix_mode = (info.external_attr >> 16) & 0xFFFF
    file_type = stat.S_IFMT(unix_mode)
    if file_type == stat.S_IFLNK:
        fail("browser archive contains a symbolic link: " + repr(name))
    is_directory = info.is_dir()
    if len(parts) == 1 and is_directory:
        return [], True, False
    if len(parts) < 2:
        fail("unexpected browser archive root: " + repr(name))
    if file_type not in (0, stat.S_IFREG, stat.S_IFDIR):
        fail("browser archive contains a non-regular entry: " + repr(name))
    if is_directory and file_type == stat.S_IFREG:
        fail("browser archive entry has conflicting file type: " + repr(name))
    if not is_directory and file_type == stat.S_IFDIR:
        fail("browser archive entry has conflicting file type: " + repr(name))
    return parts[1:], is_directory, bool(unix_mode & 0o111)


def extract_archive(archive_path, destination, archive_directory):
    seen = set()
    total_size = 0
    with zipfile.ZipFile(archive_path) as archive:
        for info in archive.infolist():
            relative_parts, is_directory, executable = safe_member_name(info, archive_directory)
            relative_name = "/".join(relative_parts)
            if relative_name in seen:
                fail("browser archive contains a duplicate path: " + relative_name)
            seen.add(relative_name)
            if is_directory:
                os.makedirs(os.path.join(destination, *relative_parts), mode=0o755, exist_ok=True)
                continue
            total_size += info.file_size
            if info.file_size < 0 or total_size > MAX_EXTRACTED_BYTES:
                fail("browser archive exceeds the 1 GiB extraction limit")
            output_path = os.path.join(destination, *relative_parts)
            os.makedirs(os.path.dirname(output_path), mode=0o755, exist_ok=True)
            mode = 0o755 if executable else 0o644
            written = 0
            with archive.open(info, "r") as source, open(output_path, "xb") as output:
                while True:
                    chunk = source.read(1024 * 1024)
                    if not chunk:
                        break
                    written += len(chunk)
                    if written > info.file_size or total_size > MAX_EXTRACTED_BYTES:
                        fail("browser archive entry exceeded its declared size")
                    output.write(chunk)
            if written != info.file_size:
                fail("browser archive entry size mismatch: " + relative_name)
            os.chmod(output_path, mode)
    for current, directories, _files in os.walk(destination, topdown=False):
        for directory in directories:
            os.chmod(os.path.join(current, directory), 0o755)
        os.chmod(current, 0o755)


def install(manifest_path, architecture, destination):
    version, platform = read_manifest(manifest_path, architecture)
    destination = os.path.abspath(destination)
    if os.path.exists(os.path.join(destination, "installed.json")):
        fail("browser bundle receipt already exists")
    cache_directory = os.path.join(destination, "cache")
    target_directory = os.path.join(cache_directory, platform["directory"])
    if os.path.exists(target_directory):
        fail("browser bundle destination already exists")
    os.makedirs(destination, mode=0o755, exist_ok=True)
    os.makedirs(cache_directory, mode=0o755, exist_ok=True)
    os.chmod(destination, 0o755)
    os.chmod(cache_directory, 0o755)
    temporary_directory = tempfile.mkdtemp(prefix=".browser-bundle-", dir=destination)
    staged_directory = os.path.join(temporary_directory, platform["directory"])
    try:
        archive_path = download_archive(
            archive_url(platform["url"]), platform["size"], platform["sha256"], temporary_directory
        )
        os.makedirs(staged_directory, mode=0o755)
        extract_archive(archive_path, staged_directory, platform["directory"])
        chrome_path = os.path.join(staged_directory, "chrome")
        if not os.path.isfile(chrome_path) or not os.access(chrome_path, os.R_OK | os.X_OK):
            fail("browser archive is missing an executable chrome binary")
        os.makedirs(cache_directory, mode=0o755, exist_ok=True)
        os.replace(staged_directory, target_directory)
        receipt_path = os.path.join(destination, "installed.json")
        with open(receipt_path, "x", encoding="utf-8") as receipt_file:
            json.dump({"version": version, "sha256": platform["sha256"]}, receipt_file, sort_keys=True)
            receipt_file.write("\n")
        os.chmod(receipt_path, 0o644)
    except Exception:
        if os.path.exists(os.path.join(destination, "installed.json")):
            os.unlink(os.path.join(destination, "installed.json"))
        if os.path.exists(target_directory):
            shutil.rmtree(target_directory)
        raise
    finally:
        shutil.rmtree(temporary_directory, ignore_errors=True)


def main(arguments):
    if len(arguments) != 4:
        fail("usage: bundle.py <manifest> <architecture> <destination>")
    install(arguments[1], arguments[2], arguments[3])


if __name__ == "__main__":
    try:
        main(sys.argv)
    except Exception as error:
        print("browser bundle: " + str(error), file=sys.stderr)
        sys.exit(1)
