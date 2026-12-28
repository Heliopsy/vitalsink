#!/usr/bin/env python3
"""Makes the two fonts of the shared pictures from the font of the web app.

Go can draw neither WOFF2 nor variable fonts. Needs fonttools and brotli. The result is
stored in the repository, so this runs only when the font of the web app changes.
"""
from pathlib import Path

from fontTools.ttLib import TTFont
from fontTools.varLib.instancer import instantiateVariableFont

root = Path(__file__).resolve().parent.parent / "internal"
for name, weight, size in (("text", 500, 20), ("bold", 700, 32)):
    font = TTFont(root / "web/static/inter.woff2", recalcTimestamp=False)
    font = instantiateVariableFont(font, {"wght": weight, "opsz": size})
    # The web app turns on cv11, the simple "a". Go knows no such features, so it becomes the normal one.
    swap = {}
    table = font["GSUB"].table
    for feature in table.FeatureList.FeatureRecord:
        if feature.FeatureTag == "cv11":
            for index in feature.Feature.LookupListIndex:
                for part in table.LookupList.Lookup[index].SubTable:
                    swap.update(getattr(part, "ExtSubTable", part).mapping)
    for part in font["cmap"].tables:
        part.cmap = {code: swap.get(glyph, glyph) for code, glyph in part.cmap.items()}
    for tag in ("GSUB", "GDEF", "STAT", "MVAR", "gasp", "DSIG"):
        if tag in font:
            del font[tag]
    font.flavor = None
    font.save(root / f"picture/inter-{name}.ttf")
