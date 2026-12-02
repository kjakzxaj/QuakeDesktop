#!/usr/bin/env python3
"""Generate transparent PNG + multi-size ICO for ShunTie and Quake Desktop."""
from __future__ import annotations

import io
import struct
from pathlib import Path

from PIL import Image, ImageDraw

SIZES = (16, 20, 24, 32, 48, 64, 256)


def write_ico(path: Path, images: list[Image.Image]) -> None:
    blobs: list[bytes] = []
    for im in images:
        if im.mode != "RGBA":
            im = im.convert("RGBA")
        buf = io.BytesIO()
        im.save(buf, format="PNG")
        blobs.append(buf.getvalue())
    count = len(images)
    offset = 6 + 16 * count
    data = bytearray(struct.pack("<HHH", 0, 1, count))
    for im, blob in zip(images, blobs):
        w, h = im.size
        data += struct.pack(
            "<BBBBHHII",
            0 if w >= 256 else w,
            0 if h >= 256 else h,
            0,
            0,
            1,
            32,
            len(blob),
            offset,
        )
        offset += len(blob)
    for blob in blobs:
        data += blob
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(data)
    print(f"  ICO {path} ({path.stat().st_size} bytes, {count} images)")


def downscale(src: Image.Image, size: int) -> Image.Image:
    if src.size == (size, size):
        return src.convert("RGBA")
    # High-quality downsample via an intermediate 4x then LANCZOS.
    return src.convert("RGBA").resize((size, size), Image.Resampling.LANCZOS)


def ico_from_png(src: Image.Image, dest: Path) -> list[Image.Image]:
    frames = [downscale(src, s) for s in SIZES]
    write_ico(dest, frames)
    return frames


def rounded_rect_mask(w: int, h: int, l: float, t: float, r: float, b: float, radius: float, ss: int = 4) -> Image.Image:
    """Supersampled rounded-rect coverage mask, size wxh, values 0-255."""
    sw, sh = w * ss, h * ss
    mask = Image.new("L", (sw, sh), 0)
    draw = ImageDraw.Draw(mask)
    # Inclusive pixel edges mapped to continuous coords: pixel 0 covers [0,1]
    box = [l * ss, t * ss, r * ss, b * ss]
    rad = radius * ss
    draw.rounded_rectangle(box, radius=rad, fill=255)
    # Downsample with box filter (= average of ss*ss samples).
    return mask.resize((w, h), Image.Resampling.BOX)


def unblend_white(im: Image.Image, mask: Image.Image) -> Image.Image:
    """Composite JPEG-on-white onto a transparent canvas using mask coverage.

    Edge pixels that were blended against white are un-premultiplied.
    """
    src = im.convert("RGB")
    w, h = src.size
    out = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    sp = src.load()
    mp = mask.load()
    op = out.load()
    for y in range(h):
        for x in range(w):
            a = mp[x, y]
            if a == 0:
                continue
            r, g, b = sp[x, y]
            if a == 255:
                op[x, y] = (r, g, b, 255)
                continue
            af = a / 255.0
            # observed = af * color + (1-af) * white
            def ch(v: int) -> int:
                return max(0, min(255, round((v - 255 * (1.0 - af)) / af)))

            op[x, y] = (ch(r), ch(g), ch(b), a)
    return out


def process_quake(src_path: Path, out_dir: Path) -> Image.Image:
    im = Image.open(src_path).convert("RGB")
    w, h = im.size
    # Fitted rounded-rect (see analysis): near-centered navy squircle on white.
    l, t, r, b, rad = 22.0, 20.5, 1000.0, 996.5, 210.0
    mask = rounded_rect_mask(w, h, l, t, r, b, rad, ss=4)
    cut = unblend_white(im, mask)

    # Crop to the icon silhouette (plus 1px AA) and pad to a square so the
    # rounded square fills the canvas — standard for Windows / tray icons.
    pad = 1.5
    cl, ct = max(0, int(l - pad)), max(0, int(t - pad))
    cr, cb = min(w, int(round(r + pad))), min(h, int(round(b + pad)))
    cropped = cut.crop((cl, ct, cr, cb))
    cw, ch = cropped.size
    side = max(cw, ch)
    square = Image.new("RGBA", (side, side), (0, 0, 0, 0))
    square.paste(cropped, ((side - cw) // 2, (side - ch) // 2), cropped)

    # Master 1024 RGBA PNG
    master = square.resize((1024, 1024), Image.Resampling.LANCZOS)
    png_path = out_dir / "icon.png"
    master.save(png_path, format="PNG", optimize=True)
    print(f"  PNG {png_path} {master.size} {png_path.stat().st_size} bytes")

    # Also save a 256 preview and a compact 128 for the web header
    p256 = master.resize((256, 256), Image.Resampling.LANCZOS)
    p256.save(out_dir / "icon-256.png", format="PNG", optimize=True)
    p128 = master.resize((128, 128), Image.Resampling.LANCZOS)
    p128.save(out_dir / "icon-128.png", format="PNG", optimize=True)
    ico_from_png(master, out_dir / "icon.ico")
    return master



def main() -> None:
    root = Path(__file__).resolve().parents[1]
    process_quake(root / "assets" / "icon-source.jpg", root / "assets")


if __name__ == "__main__":
    main()
