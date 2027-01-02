"""Draws the picture of every window in the talk files next to them, as <talk>_<window number>.png. Run it after changing a window: python3 taskeval/talks/draw.py, with a folder after it for talks kept elsewhere."""
import json
import pathlib
import sys

from PIL import Image, ImageDraw, ImageFont

FONT = "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"


def fitted(label, w, h):
    """The font that makes label fit a box of w by h pixels."""
    size = int(h * 0.8)
    while size > 8 and ImageFont.truetype(FONT, size).getlength(label) > w:
        size -= 1
    return ImageFont.truetype(FONT, size)


def draw(window):
    img = Image.new("RGB", (window["w"], window["h"]), "#fbfaf7")
    pen = ImageDraw.Draw(img)
    for it in window["items"]:
        x, y, w, h = it["x"], it["y"], it["w"], it["h"]
        kind, color = it["draw"], it["color"]
        if kind == "oval":
            pen.ellipse((x, y, x + w, y + h), fill=color)
        elif kind == "zigzag":
            points = [(x + w * i / 8, y + (h if i % 2 else 0)) for i in range(9)]
            pen.line(points, fill=color, width=5)
        elif kind == "box" and it["role"] == "":
            pen.rectangle((x, y, x + w, y + h), fill=color)
        else:
            if kind != "text":
                pen.rectangle((x, y, x + w, y + h), outline=color, width=2)
            pen.text((x + 4, y), it["label"], fill=color, font=fitted(it["label"], w - 8, h))
    return img


folder = pathlib.Path(sys.argv[1]) if len(sys.argv) > 1 else pathlib.Path(__file__).parent
for path in folder.glob("*.json"):
    for i, window in enumerate(json.loads(path.read_text())["windows"]):
        draw(window).quantize(32).save(path.with_name(f"{path.stem}_{i}.png"), optimize=True)
