"""Resolves every Media3 class, method and field that a library refers to.

Usage: media3_abi.py <library.aar> <label> <media3.aar>... [-- <label> <media3.aar>...]

The first group must resolve completely. Abstract methods that the library leaves
unimplemented must be the same in every group, since a new one would fail at run time.
"""

import io
import struct
import sys
import zipfile

ACC_STATIC, ACC_ABSTRACT, ACC_INTERFACE = 0x0008, 0x0400, 0x0200


class ClassFile:
    def __init__(self, data):
        r = io.BytesIO(data)
        u1 = lambda: r.read(1)[0]
        u2 = lambda: struct.unpack(">H", r.read(2))[0]
        u4 = lambda: struct.unpack(">I", r.read(4))[0]
        if u4() != 0xCAFEBABE:
            raise ValueError("not a class file")
        r.read(4)
        pool, i, n = {}, 1, u2()
        while i < n:
            tag = u1()
            if tag == 1:
                pool[i] = r.read(u2()).decode("utf-8", "surrogateescape")
            elif tag in (7, 8, 16, 19, 20):
                pool[i] = (tag, u2())
            elif tag in (9, 10, 11, 12, 17, 18):
                pool[i] = (tag, u2(), u2())
            elif tag == 15:
                pool[i] = (tag, u1(), u2())
            elif tag in (3, 4):
                r.read(4)
            elif tag in (5, 6):
                r.read(8)
                i += 1
            else:
                raise ValueError(f"constant pool tag {tag}")
            i += 1
        cls = lambda k: pool[pool[k][1]]
        self.access = u2()
        self.name = cls(u2())
        parent = u2()
        self.parents = [cls(parent)] if parent else []
        self.parents += [cls(u2()) for _ in range(u2())]
        self.members = {}  # (name, descriptor) -> access flags
        for _ in range(2):
            for _ in range(u2()):
                access, name, desc = u2(), pool[u2()], pool[u2()]
                self.members[name, desc] = access
                for _ in range(u2()):
                    u2()
                    r.read(u4())
        self.class_refs = {pool[e[1]] for e in pool.values() if isinstance(e, tuple) and e[0] == 7}
        self.member_refs = set()
        for e in pool.values():
            if isinstance(e, tuple) and e[0] in (9, 10, 11):
                nt = pool[e[2]]
                self.member_refs.add((cls(e[1]), pool[nt[1]], pool[nt[2]]))


def load(aar):
    with zipfile.ZipFile(aar) as z:
        jar = zipfile.ZipFile(io.BytesIO(z.read("classes.jar")))
    return {c.name: c for c in (ClassFile(jar.read(n)) for n in jar.namelist() if n.endswith(".class"))}


def ancestors(name, world):
    """Yields the class and everything it extends, then None if it leaves Media3."""
    todo, seen = [name], set()
    while todo:
        n = todo.pop(0)
        if n in seen or n == "java/lang/Object":
            continue
        seen.add(n)
        if n not in world:
            yield None
            continue
        yield world[n]
        todo += world[n].parents


def check(library, media3):
    world = {**media3, **library}
    ours = lambda n: n.startswith("androidx/media3/")
    total, missing = 0, set()
    for c in library.values():
        for ref in c.class_refs:
            ref = ref.lstrip("[")
            ref = ref[1:-1] if ref.endswith(";") else ref
            if ours(ref):
                total += 1
                if ref not in world:
                    missing.add(ref)
        for owner, name, desc in c.member_refs:
            if not ours(owner):
                continue
            total += 1
            chain = list(ancestors(owner, world))
            found = any(a and (name, desc) in a.members for a in chain)
            inherited = None in chain or name in ("getClass", "hashCode", "equals", "toString")
            if not found and not inherited:
                missing.add(f"{owner}.{name}{desc}")
    unimplemented = set()
    for c in library.values():
        if c.access & (ACC_ABSTRACT | ACC_INTERFACE):
            continue
        chain = [a for a in ancestors(c.name, world) if a]
        concrete = {m for a in chain for m, f in a.members.items() if not f & ACC_ABSTRACT}
        for a in chain:
            unimplemented |= {f"{c.name}: {m[0]}{m[1]}" for m, f in a.members.items() if f & ACC_ABSTRACT and m not in concrete}
    return total, missing, unimplemented


def main(argv):
    library = load(argv[0])
    groups, rest = [], argv[1:]
    while rest:
        end = rest.index("--") if "--" in rest else len(rest)
        groups.append((rest[0], rest[1:end]))
        rest = rest[end + 1:]
    results = []
    for label, aars in groups:
        media3 = {}
        for a in aars:
            media3.update(load(a))
        total, missing, unimplemented = check(library, media3)
        print(f"Media3 {label}: {total} references, {len(missing)} missing, {len(unimplemented)} abstract methods left open")
        for m in sorted(missing):
            print("  missing", m)
        results.append((total, missing, unimplemented))
    total, missing, unimplemented = results[0]
    new = unimplemented - results[-1][2]
    for m in sorted(new):
        print("  not implemented", m)
    return 1 if total == 0 or missing or new else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
