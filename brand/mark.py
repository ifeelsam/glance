"""Regenerates the logo and app icons: python3 brand/mark.py (needs rsvg-convert)."""
import pathlib, subprocess, tempfile

root = pathlib.Path(__file__).resolve().parent.parent / "static"
GLYPH = """
 <path d="M13 29 32 13l19 16" fill="none" stroke="#0a0e1f" stroke-width="6.5" stroke-linecap="round" stroke-linejoin="round"/>
 <rect x="15" y="31.5" width="34" height="9.5" rx="3.5" fill="#0a0e1f"/>
 <rect x="15" y="43.5" width="34" height="9.5" rx="3.5" fill="#0a0e1f"/>
 <circle cx="21.5" cy="36.25" r="2.1" fill="#5eead4"/><circle cx="21.5" cy="48.25" r="2.1" fill="#f0abfc"/>
 <path d="M33 36.25h10M37 48.25h6" stroke="#fff" stroke-opacity=".55" stroke-width="2.2" stroke-linecap="round"/>
"""

def svg(radius, scale):
    return f"""<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">
 <defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1">
  <stop stop-color="#a78bfa"/><stop offset=".5" stop-color="#38bdf8"/><stop offset="1" stop-color="#34d399"/>
 </linearGradient></defs>
 <rect width="64" height="64" rx="{radius}" fill="url(#g)"/>
 <g transform="translate(32 32) scale({scale}) translate(-32 -32.5)">{GLYPH}</g>
</svg>
"""

(root / "logo.svg").write_text(svg(16, 1))
# Phones apply their own mask, so these are full bleed with a safe margin.
with tempfile.NamedTemporaryFile("w", suffix=".svg") as f:
    f.write(svg(0, 0.82)); f.flush()
    for name, size in (("icon-192.png", 192), ("icon-512.png", 512), ("apple-touch-icon.png", 180)):
        subprocess.run(["rsvg-convert", "-w", str(size), "-h", str(size), f.name, "-o", str(root / name)], check=True)
