"""Show which spec requirements have a test. Fail when a test names one that does not exist."""
import pathlib
import re
import sys

root = pathlib.Path(__file__).resolve().parent.parent
specs = {}
for base in ("openspec/specs", "openspec/changes/build-vitalsink/specs", "openspec/changes/add-history-import/specs", "openspec/changes/add-read-api/specs", "openspec/changes/add-personal-goals/specs"):
    for path in sorted((root / base).glob("*/spec.md")):
        # Removed requirements need no test.
        text = re.sub(r"(?ms)^## REMOVED.*?(?=^## |\Z)", "", path.read_text(encoding="utf-8"))
        names = re.findall(r"(?m)^### Requirement:\s*(.+?)\s*$", text)
        specs.setdefault(path.parent.name, {}).update(dict.fromkeys(names, False))

bad = []
for path in sorted([*root.rglob("*_test.go"), *root.glob("scripts/*-test.sh")]):
    rel = path.relative_to(root)
    if ".worktrees" in rel.parts:
        continue
    for number, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        if match := re.match(r"\s*(?://|#)\s*spec:\s*(.*?)\s*$", line):
            capability, _, name = match[1].partition("/")
            if name in specs.get(capability, {}):
                specs[capability][name] = True
            else:
                bad.append(f"{rel}:{number}: no requirement {match[1]!r}")

width = max(map(len, specs), default=0)
print(f"{'CAPABILITY':{width}}  COVERED  MISSING")
for capability, names in sorted(specs.items()):
    missing = "; ".join(n for n, covered in names.items() if not covered)
    print(f"{capability:{width}}  {sum(names.values()):>3}/{len(names):<3}  {missing or '-'}")
if bad:
    print("\n".join(bad), file=sys.stderr)
sys.exit(bool(bad))
