"""Identify gallery thumbnails in memory. No screenshot or original is written."""
from __future__ import annotations

import json
import math
from pathlib import Path
import sys

from PIL import Image, ImageOps


def signature(image: Image.Image) -> list[float]:
    # Compare the centre to exclude selection badges, borders and edge crops.
    patch = image.convert("RGB").resize((32, 32)).crop((5, 5, 27, 27))
    pixels = list(patch.tobytes())
    mean = sum(pixels) / len(pixels)
    norm = math.sqrt(sum((v - mean) ** 2 for v in pixels))
    return [(v - mean) / norm for v in pixels] if norm else []


def assignment(scores: list[list[float]]) -> list[int] | None:
    order: list[int] = []
    for row in scores:
        if len(row) != len(scores) or len(row) < 2:
            return None
        best, second = sorted(row, reverse=True)[:2]
        index = row.index(best)
        if best < 0.92 or best - second < 0.08 or index in order:
            return None
        order.append(index)
    return order or None


def match(folder: Path, bounds: list[list[int]], screen: Image.Image) -> list[int] | None:
    files = sorted(p for p in folder.iterdir() if p.suffix.lower() in {".png", ".jpg", ".jpeg"})
    if len(files) != len(bounds) or not 2 <= len(files) <= 7:
        return None
    grid = []
    for left, top, right, bottom in bounds:
        if not (0 <= left < right <= screen.width and 0 <= top < bottom <= screen.height):
            return None
        if right - left != bottom - top:
            return None
        grid.append(signature(screen.crop((left, top, right, bottom))))
    scores = []
    for path in files:
        with Image.open(path) as photo:
            if photo.width * 5 != photo.height * 4:
                return None
            ref = signature(ImageOps.fit(photo, (256, 256)))
            scores.append([sum(x*y for x, y in zip(ref, cell)) for cell in grid])
    return assignment(scores)


if __name__ == "__main__":
    with Image.open(sys.stdin.buffer) as image:
        print(json.dumps(match(Path(sys.argv[1]), json.loads(sys.argv[2]), image)))
