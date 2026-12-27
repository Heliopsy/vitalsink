"""Fail when a relative Markdown link points to a missing file."""
import pathlib
import re
import sys

root = pathlib.Path(__file__).resolve().parent.parent
bad = []
for md in root.rglob("*.md"):
    if {".git", ".worktrees", "node_modules"} & set(md.relative_to(root).parts):
        continue
    for link in re.findall(r"\]\(([^)\s]+)\)", md.read_text(encoding="utf-8")):
        target = link.split("#")[0]
        if target and "://" not in target and not target.startswith("mailto:"):
            if not (md.parent / target).exists():
                bad.append(f"{md.relative_to(root)}: {link}")
print("\n".join(bad) or "links ok")
sys.exit(bool(bad))
