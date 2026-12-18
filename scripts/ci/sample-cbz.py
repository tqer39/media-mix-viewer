"""Write a tiny CBZ with generated PNG pages (one tall, one wide) for smoke tests.

Uses only the standard library so it runs on a bare CI runner. No real artwork.
Usage: python3 sample-cbz.py OUT.cbz
"""

import struct
import sys
import zipfile
import zlib


def png(width: int, height: int) -> bytes:
    row = b"\x00" + b"\x80\x40\x20" * width  # filter byte + RGB pixels
    raw = row * height

    def chunk(kind: bytes, data: bytes) -> bytes:
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))

    header = struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0)
    return (
        b"\x89PNG\r\n\x1a\n"
        + chunk(b"IHDR", header)
        + chunk(b"IDAT", zlib.compress(raw))
        + chunk(b"IEND", b"")
    )


def main() -> None:
    with zipfile.ZipFile(sys.argv[1], "w") as zf:
        zf.writestr("01.png", png(60, 90))
        zf.writestr("02.png", png(120, 90))


if __name__ == "__main__":
    main()
