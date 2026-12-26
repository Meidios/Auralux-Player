"""Rebuild the two private UI faces with fontTools 4.61.1.

Pass a directory containing these unmodified google/fonts files as
inter-vf.ttf and notosanssc-vf.ttf, respectively:
  ofl/inter/Inter[opsz,wght].ttf
  ofl/notosanssc/NotoSansSC[wght].ttf
"""

from hashlib import sha256
from pathlib import Path
import sys

from fontTools.ttLib import TTFont
from fontTools.ttLib.scaleUpem import scale_upem
from fontTools.varLib.instancer import instantiateVariableFont

ROOT = Path(__file__).parent
SOURCES = {
    "inter": "29160a80ff49ddcab2c97711247e08b1fab27a484a329ce8b813d820dc559031",
    "notosanssc": "a3041811a78c361b1de50f953c805e0244951c21c5bd412f7232ef0d899af0da",
}


def instance(name, **axes):
    path = Path(sys.argv[1]) / (name + "-vf.ttf")
    if sha256(path.read_bytes()).hexdigest() != SOURCES[name]:
        raise ValueError(f"Unexpected source version: {path}")
    font = TTFont(path, recalcTimestamp=False)
    return instantiateVariableFont(font, axes, inplace=True)


def build(weight, style):
    font = instance("inter", opsz=14, wght=weight)
    sc = instance("notosanssc", wght=weight)
    scale_upem(font, sc["head"].unitsPerEm)
    del font["STAT"]
    # Map Inter's tabular figures directly so GDI and DirectWrite agree.
    cmap = font.getBestCmap().copy()
    for cp in range(48, 58):
        cmap[cp] += ".tf"
    assert len({font["hmtx"][cmap[n]][0] for n in range(48, 58)}) == 1
    # Retain Inter shaping and line metrics. Append the missing horizontal
    # glyphs in Unicode order so the Windows BMP cmap stays compact.
    for cp, glyph in sorted(sc.getBestCmap().items()):
        if cp in cmap:
            continue
        name = "sc%X" % cp
        assert not sc["glyf"][glyph].isComposite()
        font["glyf"].glyphs[name] = sc["glyf"][glyph]
        font["hmtx"][name] = sc["hmtx"][glyph]
        cmap[cp] = name
    font.setGlyphOrder(list(font["glyf"].glyphs))
    font["post"].formatType = 3.0
    for table in font["cmap"].tables:
        if table.format in (4, 12):
            table.cmap = {k: v for k, v in cmap.items() if k <= 65535 or table.format == 12}
    font["OS/2"].recalcUnicodeRanges(font)
    font["OS/2"].recalcCodePageRanges(font)
    font["OS/2"].usWeightClass = weight
    family = "Auralux UI"
    names = font["name"]
    names.names = []
    copyright = "\n".join((ROOT / (src + "-OFL.txt")).read_text(encoding="utf8").splitlines()[0]
                          for src in SOURCES)
    for key, value in {
        0: copyright, 1: family, 2: style, 3: family + " 1.0 " + style,
        4: family + " " + style, 5: "Version 1.000", 6: "AuraluxUI-" + style,
        10: "Inter 4.001 (tabular digits) and Noto Sans SC 2.004",
        13: (ROOT / "inter-OFL.txt").read_text(encoding="utf8").split("\n", 1)[1],
        14: "https://openfontlicense.org/",
    }.items():
        names.setName(value, key, 3, 1, 0x409)
    font.save(ROOT / ("AuraluxUI-" + style + ".ttf"))


if __name__ == "__main__":
    build(400, "Regular")
    build(600, "SemiBold")
