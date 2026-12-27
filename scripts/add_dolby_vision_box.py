#!/usr/bin/env python3
"""Labels an HEVC MP4 file as Dolby Vision, for tests.

Usage: add_dolby_vision_box.py <in.mp4> <out.mp4> <profile>

It adds a dvcC box to the hvc1 sample entry. The picture stays plain HEVC, which is what
a player sees that ignores the enhancement layer of profile 7. The index must be behind
the media data, as ffmpeg writes it, so that no offsets change.
"""
import struct
import sys

PATH = [b"moov", b"trak", b"mdia", b"minf", b"stbl", b"stsd"]


def children(data, start, end):
    while start < end:
        size, kind = struct.unpack(">I4s", data[start : start + 8])
        if size == 1:
            size = struct.unpack(">Q", data[start + 8 : start + 16])[0]
        if size < 8:
            raise ValueError(f"box size {size}")
        yield kind, start, start + size
        start += size


def find_entry(data, start, end, path, parents):
    """Returns the boxes around the hvc1 entry, outermost first."""
    for kind, a, b in children(data, start, end):
        if path and kind == path[0]:
            header = 16 if kind == b"stsd" else 8
            found = find_entry(data, a + header, b, path[1:], parents + [a])
            if found:
                return found
        elif not path and kind == b"hvc1":
            return parents + [a]
    return None


def main():
    source, target, profile = sys.argv[1], sys.argv[2], int(sys.argv[3])
    with open(source, "rb") as f:
        data = bytearray(f.read())
    order = [kind for kind, _, _ in children(data, 0, len(data))]
    if order.index(b"moov") < order.index(b"mdat"):
        raise SystemExit("the index is in front of the media data")
    boxes = find_entry(data, 0, len(data), PATH, [])
    if not boxes:
        raise SystemExit("no hvc1 track")
    # Version 1.0, then profile (7 bits), level 6 (6 bits), and the flags for the
    # reference data, the enhancement layer (profile 7 only) and the base layer.
    flags = profile << 9 | 6 << 3 | 1 << 2 | (profile == 7) << 1 | 1
    box = struct.pack(">I4sBBH", 32, b"dvcC", 1, 0, flags) + bytes(20)
    end = boxes[-1] + struct.unpack(">I", data[boxes[-1] : boxes[-1] + 4])[0]
    for a in boxes:
        size = struct.unpack(">I", data[a : a + 4])[0]
        data[a : a + 4] = struct.pack(">I", size + len(box))
    data[end:end] = box
    with open(target, "wb") as f:
        f.write(data)


if __name__ == "__main__":
    main()
