#!/usr/bin/env python3
import socket, ssl, base64, os, json, struct, time, random, string, sys

HOST = "0.peerjs.com"

class WS:
    def __init__(self, host, path, timeout=15):
        ctx = ssl.create_default_context()
        raw = socket.create_connection((host, 443), timeout=timeout)
        self.s = ctx.wrap_socket(raw, server_hostname=host)
        self.buf = b""
        key = base64.b64encode(os.urandom(16)).decode()
        req = (
            f"GET {path} HTTP/1.1\r\n"
            f"Host: {host}\r\n"
            "Upgrade: websocket\r\n"
            "Connection: Upgrade\r\n"
            f"Sec-WebSocket-Key: {key}\r\n"
            "Sec-WebSocket-Version: 13\r\n"
            "Origin: https://peerjs.com\r\n"
            f"User-Agent: Mozilla/5.0 (p2ptun/0.5.2)\r\n"
            "\r\n"
        )
        self.s.sendall(req.encode())
        resp = b""
        while b"\r\n\r\n" not in resp:
            chunk = self.s.recv(4096)
            if not chunk:
                raise RuntimeError("handshake closed: " + resp.decode(errors="replace"))
            resp += chunk
        head, self.buf = resp.split(b"\r\n\r\n", 1)
        print("[ws] " + head.split(b"\r\n")[0].decode())

    def _fill(self, n):
        while len(self.buf) < n:
            chunk = self.s.recv(65536)
            if not chunk:
                return False
            self.buf += chunk
        return True

    def recv_frame(self, timeout):
        self.s.settimeout(timeout)
        if not self._fill(2):
            return None
        b1, b2 = self.buf[0], self.buf[1]
        opcode = b1 & 0x0f
        masked = b2 & 0x80
        ln = b2 & 0x7f
        pos = 2
        if ln == 126:
            if not self._fill(4):
                return None
            ln = struct.unpack(">H", self.buf[2:4])[0]
            pos = 4
        elif ln == 127:
            if not self._fill(10):
                return None
            ln = struct.unpack(">Q", self.buf[2:10])[0]
            pos = 10
        if not self._fill(pos + ln):
            return None
        payload = self.buf[pos:pos + ln]
        self.buf = self.buf[pos + ln:]
        if masked:
            m = payload[:4]
            payload = bytes(c ^ m[i % 4] for i, c in enumerate(payload[4:]))
        return opcode, payload

    def send_text(self, text):
        data = text.encode()
        mask = os.urandom(4)
        ln = len(data)
        hdr = b"\x81"
        if ln < 126:
            hdr += bytes([0x80 | ln])
        elif ln < 65536:
            hdr += bytes([0x80 | 126]) + struct.pack(">H", ln)
        else:
            hdr += bytes([0x80 | 127]) + struct.pack(">Q", ln)
        self.s.sendall(hdr + mask + bytes(b ^ mask[i % 4] for i, b in enumerate(data)))

    def close(self):
        try:
            self.s.close()
        except Exception:
            pass


def drain(ws, seconds):
    end = time.time() + seconds
    while True:
        left = end - time.time()
        if left <= 0:
            break
        try:
            f = ws.recv_frame(max(0.1, left))
        except socket.timeout:
            continue
        except Exception as e:
            print("[recv err]", repr(e))
            return "err"
        if f is None:
            print("[tcp closed]")
            return "tcp-closed"
        op, payload = f
        if op == 8:
            code = struct.unpack(">H", payload[:2])[0] if len(payload) >= 2 else None
            reason = payload[2:].decode(errors="replace")
            print(f"[CLOSE frame] code={code} reason={reason!r}")
            return "close"
        elif op == 9:
            print("[ping]")
        elif op == 1:
            print("[text]", payload.decode(errors="replace")[:300])
        else:
            print("[op]", op, len(payload))
    print(f"[still open after {seconds}s]")
    return "open"


def rand_id(prefix=""):
    return prefix + "".join(random.choice(string.ascii_lowercase + string.digits) for _ in range(10))


def run(label, idprefix, dst, wait_before_offer=2.0):
    rid = rand_id(idprefix)
    tok = "".join(random.choice(string.ascii_letters + string.digits) for _ in range(11))
    ws = WS(HOST, f"/peerjs?key=peerjs&id={rid}&token={tok}&version=1.5.2")
    print(f"=== {label}: id={rid}")
    r = drain(ws, wait_before_offer)
    if r != "open":
        ws.close()
        return
    msg = {"type": "OFFER", "dst": dst, "payload": {"sdp": {"type": "offer", "sdp": "v=0\r\n"}, "type": "data",
                                                      "connectionId": "p2p-rawtest01", "label": "p2ptun",
                                                      "metadata": "x", "reliable": True, "serialization": "default"}}
    ws.send_text(json.dumps(msg))
    print("[sent OFFER] dst=", dst)
    drain(ws, 4.0)
    ws.close()
    print()


if __name__ == "__main__":
    dst = sys.argv[1] if len(sys.argv) > 1 else "rawtest-nope-peer"
    prefix = sys.argv[2] if len(sys.argv) > 2 else "rawtest-"
    run("probe", prefix, dst)
