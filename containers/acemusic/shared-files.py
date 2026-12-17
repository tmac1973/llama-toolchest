"""Keep files that a removed wheel shares with a kept one.

The ROCm device wheels (one per GPU type) all list some of the same files, such
as _rocm_sdk_libraries/__init__.py. Uninstalling one wheel deletes those files,
and the kept wheels then break. Run this in the virtual environment:

    python shared-files.py save <distribution>...   # before the uninstall
    python shared-files.py restore                 # after it
"""

import importlib.metadata as md
import shutil
import sys
from pathlib import Path

SAVE_DIR = Path("/tmp/shared-files")


def norm(name: str) -> str:
    return name.lower().replace("_", "-")


def main() -> None:
    action, names = sys.argv[1], {norm(n) for n in sys.argv[2:]}
    site = Path(md.distribution("torch").locate_file(""))
    if action == "save":
        dropped, kept = set(), set()
        for dist in md.distributions():
            files = {str(f) for f in dist.files or [] if ".dist-info/" not in str(f)}
            (dropped if norm(dist.metadata["Name"]) in names else kept).update(files)
        shared = sorted(dropped & kept)
        for rel in shared:
            dest = SAVE_DIR / rel
            dest.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(site / rel, dest)
        print(f"saved {len(shared)} shared files")
    elif action == "restore":
        count = 0
        for src in SAVE_DIR.rglob("*"):
            if src.is_file():
                dest = site / src.relative_to(SAVE_DIR)
                if not dest.exists():
                    dest.parent.mkdir(parents=True, exist_ok=True)
                    shutil.copy2(src, dest)
                    count += 1
        shutil.rmtree(SAVE_DIR)
        print(f"restored {count} shared files")
    else:
        sys.exit(f"unknown action {action}")


if __name__ == "__main__":
    main()
