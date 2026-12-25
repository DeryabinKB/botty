#!/usr/bin/env python3
"""Build rsrc_windows_amd64.syso for Железяка: the app icon (RT_ICON + RT_GROUP_ICON #1) and an application manifest
(Per-Monitor v2 DPI, Common Controls v6). Go links any *.syso in the package into the Windows build.
Pure Python, no external tools (2026-12-19, Claude). Usage: python3 winres/mksyso.py  (from botti/)."""
import os, struct

HERE = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.join(os.path.dirname(HERE), 'rsrc_windows_amd64.syso')
RT_ICON, RT_GROUP_ICON, RT_MANIFEST = 3, 14, 24
LANG = 0x0409

MANIFEST = b'''<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity type="win32" name="Zhelezyaka" version="1.0.0.0" processorArchitecture="amd64"/>
  <dependency><dependentAssembly>
    <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0"
      processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
  </dependentAssembly></dependency>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1"><application>
    <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
  </application></compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3"><windowsSettings>
    <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
    <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2, PerMonitor</dpiAwareness>
  </windowsSettings></application>
</assembly>
'''

def read_ico(path):
    data = open(path, 'rb').read()
    reserved, typ, count = struct.unpack_from('<HHH', data, 0)
    assert reserved == 0 and typ == 1 and count > 0, 'not an .ico'
    images = []
    for i in range(count):
        w, h, colors, _, planes, bits, size, offset = struct.unpack_from('<BBBBHHII', data, 6 + 16 * i)
        images.append(((w, h, colors, planes, bits), data[offset:offset + size]))
    return images

def build(resources):
    """resources: {type: {id: bytes}} → raw .rsrc section bytes and offsets of the RVA fields to relocate."""
    types = sorted(resources)
    # Layout: root dir, type dirs, name dirs, data entries, then data.
    dir_size = lambda n: 16 + 8 * n
    off = dir_size(len(types))
    type_dir_off = {}
    for t in types:
        type_dir_off[t] = off
        off += dir_size(len(resources[t]))
    name_dir_off = {}
    for t in types:
        for i in sorted(resources[t]):
            name_dir_off[(t, i)] = off
            off += dir_size(1)
    entry_off = {}
    for t in types:
        for i in sorted(resources[t]):
            entry_off[(t, i)] = off
            off += 16
    data_off = {}
    for t in types:
        for i in sorted(resources[t]):
            off = (off + 7) & ~7
            data_off[(t, i)] = off
            off += len(resources[t][i])
    buf = bytearray(off)
    relocs = []
    def directory(at, entries):  # entries: [(id, target_offset, is_dir)]
        struct.pack_into('<IIHHHH', buf, at, 0, 0, 0, 0, 0, len(entries))
        for k, (ident, target, is_dir) in enumerate(entries):
            struct.pack_into('<II', buf, at + 16 + 8 * k, ident, target | (0x80000000 if is_dir else 0))
    directory(0, [(t, type_dir_off[t], True) for t in types])
    for t in types:
        directory(type_dir_off[t], [(i, name_dir_off[(t, i)], True) for i in sorted(resources[t])])
        for i in sorted(resources[t]):
            directory(name_dir_off[(t, i)], [(LANG, entry_off[(t, i)], False)])
            blob = resources[t][i]
            struct.pack_into('<IIII', buf, entry_off[(t, i)], data_off[(t, i)], len(blob), 0, 0)
            relocs.append(entry_off[(t, i)])  # OffsetToData is an RVA: relocated against the section symbol
            buf[data_off[(t, i)]:data_off[(t, i)] + len(blob)] = blob
    return bytes(buf), relocs

def coff(section, relocs):
    IMAGE_REL_AMD64_ADDR32NB = 3
    header_size, section_header = 20, 40
    raw_ptr = header_size + section_header
    reloc_ptr = raw_ptr + len(section)
    sym_ptr = reloc_ptr + 10 * len(relocs)
    out = struct.pack('<HHIIIHH', 0x8664, 1, 0, sym_ptr, 1, 0, 0)
    out += struct.pack('<8sIIIIIIHHI', b'.rsrc', 0, 0, len(section), raw_ptr, reloc_ptr, 0, len(relocs), 0, 0x40000040)
    out += section
    for r in relocs:
        out += struct.pack('<IIH', r, 0, IMAGE_REL_AMD64_ADDR32NB)
    out += struct.pack('<8sIhHBB', b'.rsrc', 0, 1, 0, 3, 0)  # section symbol, IMAGE_SYM_CLASS_STATIC
    out += struct.pack('<I', 4)  # empty string table
    return out

def main():
    images = read_ico(os.path.join(HERE, 'icon.ico'))
    icons, group = {}, struct.pack('<HHH', 0, 1, len(images))
    for n, ((w, h, colors, planes, bits), blob) in enumerate(images, 1):
        icons[n] = blob
        group += struct.pack('<BBBBHHIH', w, h, colors, 0, planes or 1, bits or 32, len(blob), n)
    section, relocs = build({RT_ICON: icons, RT_GROUP_ICON: {1: group}, RT_MANIFEST: {1: MANIFEST}})
    open(OUT, 'wb').write(coff(section, relocs))
    print(OUT, os.path.getsize(OUT), 'bytes,', len(images), 'icon sizes')

if __name__ == '__main__':
    main()
