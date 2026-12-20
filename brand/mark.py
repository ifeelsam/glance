"""Regenerates the logo and app icons: python3 brand/mark.py (needs rsvg-convert).

Four of the page's tiles, cut into the shape of a house."""
import pathlib, subprocess, tempfile

root = pathlib.Path(__file__).resolve().parent.parent / "static"
TILES = [
    ("#e6b877", "29,15.6 29,33 13,33 13,28.2"),
    ("#93b9ff", "35,15.6 51,28.2 51,33 35,33"),
    ("#eef5f3", "13,39 29,39 29,51 13,51"),
    ("#bda9f8", "35,39 51,39 51,51 35,51"),
]


def svg(radius, scale):
    # A stroke in the fill's colour rounds the corners.
    tiles = "".join(f'<polygon points="{p}" fill="{c}" stroke="{c}"/>' for c, p in TILES)
    return f"""<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">
 <rect width="64" height="64" rx="{radius}" fill="#17323a"/>
 <g transform="translate(32 32) scale({scale}) translate(-32 -33)" stroke-width="4" stroke-linejoin="round">{tiles}</g>
</svg>
"""


(root / "logo.svg").write_text(svg(15, 1))
# Phones apply their own mask, so these are full bleed with a safe margin.
with tempfile.NamedTemporaryFile("w", suffix=".svg") as f:
    f.write(svg(0, 0.86)); f.flush()
    for name, size in (("icon-192.png", 192), ("icon-512.png", 512), ("apple-touch-icon.png", 180)):
        subprocess.run(["rsvg-convert", "-w", str(size), "-h", str(size), f.name, "-o", str(root / name)], check=True)
