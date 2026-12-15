"""Rebuild the synthetic reference images and deterministic provider responses."""
import json
from pathlib import Path
import subprocess

import imageio_ffmpeg
from PIL import Image, ImageDraw

ROOT = Path(__file__).parent
SIDE = 480
SCALE = 3


def render(name, size, sky, table, light):
    canvas = Image.new("RGB", (SIDE * SCALE,) * 2, sky)
    draw = ImageDraw.Draw(canvas)

    def shape(method, bounds, color, **kw):
        box = [round((240 + (v - 240) * size) * SCALE) for v in bounds]
        method(box, fill=color, **kw)

    oval, rect = draw.ellipse, draw.rectangle
    shape(oval, (58, 39, 370, 351), light)
    shape(rect, (-100, 310, 590, 600), table)
    shape(oval, (82, 331, 402, 383), "#193743")
    shape(oval, (263, 167, 373, 289), "#14565c")
    shape(oval, (281, 184, 354, 266), sky)
    shape(draw.rounded_rectangle, (118, 138, 316, 354), "#247879", radius=int(42 * size * SCALE))
    shape(rect, (118, 138, 316, 219), "#247879")
    shape(oval, (118, 117, 316, 161), "#9ed6bf")
    shape(oval, (128, 124, 306, 154), "#143f46")
    shape(oval, (145, 136, 289, 154), "#482e29")
    shape(oval, (178, 198, 256, 276), "#ffae52")
    for y in (247, 261, 275):
        shape(draw.rounded_rectangle, (163, y, 271, y + 6), "#bde9cf", radius=6)
    shape(draw.rounded_rectangle, (132, 162, 140, 272), "#61aa99", radius=10)
    canvas.resize((SIDE, SIDE), Image.Resampling.LANCZOS).save(ROOT / f"{name}.png")


def clip(index, seconds, motion):
    frames = seconds * 24
    # Oversample before zoompan so integer crop offsets do not cause visible jumps.
    subprocess.run([
        imageio_ffmpeg.get_ffmpeg_exe(), "-loglevel", "error", "-y",
        "-i", str(ROOT / f"frame-{index}.png"),
        "-vf", f"scale=2880:-1,zoompan={motion}:d={frames}:s=480x480:fps=24,format=yuv420p",
        "-frames:v", str(frames), "-an", "-c:v", "libx264", "-crf", "21",
        "-movflags", "+faststart", str(ROOT / f"clip-{index}.mp4"),
    ], check=True)


if __name__ == "__main__":
    render("product", 1, "#fff9f1", "#efe2c9", "#fff9f1")
    render("detail", 2.5, "#fff9f1", "#efe2c9", "#fff9f1")
    render("frame-1", 1, "#ffe3bf", "#eab887", "#fff2ca")
    render("frame-2", 1.85, "#f2b876", "#ba704f", "#ffd892")
    render("frame-3", 0.9, "#34435c", "#213144", "#e88763")
    motions = [
        "z='1+0.18*on/95':x='iw/2-iw/zoom/2':y='ih/2-ih/zoom/2'",
        "z='1.12':x='(iw-iw/zoom)*on/119':y='ih/2-ih/zoom/2'",
        "z='1.24-0.24*on/143':x='iw/2-iw/zoom/2':y='ih/2-ih/zoom/2'",
    ]
    shots = json.loads((ROOT / "shots.json").read_text(encoding="utf-8"))["shots"]
    for i, shot in enumerate(shots, 1):
        clip(i, shot["duration"], motions[i - 1])
