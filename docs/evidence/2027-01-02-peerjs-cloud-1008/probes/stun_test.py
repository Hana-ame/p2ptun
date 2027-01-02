#!/usr/bin/env python3
"""STUN binding 测试 (python): 对默认 STUN 服务器发 Binding Request，看映射地址。"""
import socket, os, struct, sys

servers = sys.argv[1:] or ["stun.cloudflare.com:3478", "stun.l.google.com:19302", "stun.miwifi.com:3478", "stun.qq.com:3478", "stun.chat.bilibili.com:3478"]

def parse(buf):
    if len(buf) < 20 or struct.unpack(">H", buf[0:2])[0] != 0x0101:
        return None
    off = 20
    end = struct.unpack(">H", buf[2:4])[0] + 20
    while off + 4 <= end:
        typ, ln = struct.unpack(">HH", buf[off:off+4])
        if typ in (0x0020, 0x0001) and ln >= 8:
            fam = buf[off + 5]
            if fam == 1:
                ip = socket.inet_ntoa(buf[off+8:off+12])
                port = struct.unpack(">H", buf[off+6:off+8])[0] ^ 0x2112
                return f"{ip}:{port}"
            if fam == 2 and ln >= 20:
                port = struct.unpack(">H", buf[off+6:off+8])[0] ^ 0x2112
                ip = socket.inet_ntop(socket.AF_INET6, buf[off+8:off+24])
                return f"[{ip}]:{port}"
        off += 4 + ln + ((4 - ln % 4) % 4)
    return None

for s in servers:
    host, port = s.rsplit(":", 1); port = int(port)
    sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    sock.settimeout(3)
    txid = os.urandom(12)
    req = struct.pack(">HHI", 0x0001, 0, 0x2112A442) + txid
    try:
        sock.sendto(req, (host, port))
        data, addr = sock.recvfrom(2048)
        print(f"{s} -> {parse(data) or '?'}")
    except Exception as e:
        print(f"{s} -> {type(e).__name__}: {e}")
    finally:
        sock.close()
