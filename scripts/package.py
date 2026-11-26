"""Create the exact archive layout expected by CPA's plugin store."""
import json
import os
from pathlib import Path
import re
import sys
import zipfile

root = Path(__file__).resolve().parents[1]
plugin = json.loads((root / "registry.json").read_text(encoding="utf-8"))["plugins"][0]
version = plugin["version"]
source = (root / "plugin.go").read_text(encoding="utf-8")
assert re.search(r'pluginVersion\s*=\s*"' + re.escape(version) + r'"', source)
tag = os.environ.get("GITHUB_REF", "")
if tag.startswith("refs/tags/"):
    assert tag == "refs/tags/v" + version, "tag and plugin version differ"
goos, arch = sys.argv[1:]
extension = {"windows": "dll", "linux": "so"}[goos]
assert arch == "amd64"
library = root / "dist" / goos / arch / f'{plugin["id"]}.{extension}'
output = root / "release"
output.mkdir(exist_ok=True)
archive = output / f'{plugin["id"]}_{version}_{goos}_{arch}.zip'
with zipfile.ZipFile(archive, "w", zipfile.ZIP_DEFLATED) as package:
    package.write(library, library.name)
with zipfile.ZipFile(archive) as package:
    assert package.namelist() == [library.name]
    assert package.testzip() is None
print(archive.name)
