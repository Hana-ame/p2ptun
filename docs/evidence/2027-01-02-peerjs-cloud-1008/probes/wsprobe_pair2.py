#!/usr/bin/env python3
"""按 peerjs 1.5.5 客户端的精确 payload 形状做一次完整信令交换，看是否全通。"""
import sys, os, json, random, string, importlib.util
here = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("wsprobe_raw", os.path.join(here, "wsprobe_raw.py"))
m = importlib.util.module_from_spec(spec); spec.loader.exec_module(m)

SDP_OFFER = ("v=0\r\no=- 1234567890123456789 2 IN IP4 127.0.0.1\r\ns=-\r\nt=0 0\r\na=group:BUNDLE 0\r\n"
       "a=extmap-allow-mixed\r\na=msid-semantic: WMS\r\nm=application 9 UDP/DTLS/SCTP webrtc-datachannel\r\n"
       "c=IN IP4 0.0.0.0\r\na=ice-ufrag:abcd\r\na=ice-pwd:abcdefghijklmnopqrstuvwx\r\na=ice-options:trickle\r\n"
       "a=fingerprint:sha-256 00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF\r\n"
       "a=setup:actpass\r\na=mid:0\r\na=sctp-port:5000\r\na=max-message-size:262144\r\n")
SDP_ANSWER = SDP_OFFER.replace("a=setup:actpass", "a=setup:active")

def hexs(n): return "".join(random.choice("0123456789abcdef") for _ in range(n))
def rid(): return "rawtest-" + "".join(random.choice(string.ascii_lowercase + string.digits) for _ in range(10))
def tok(): return "".join(random.choice(string.ascii_letters + string.digits) for _ in range(11))

conn_id = "dc_" + hexs(16)
idA, idB = rid(), rid()
wsA = m.WS(m.HOST, f"/peerjs?key=peerjs&id={idA}&token={tok()}")   # 与 JS 客户端一致：不带 version 参数
wsB = m.WS(m.HOST, f"/peerjs?key=peerjs&id={idB}&token={tok()}")
print("A:", idA, "B:", idB)
m.drain(wsA, 1.0); m.drain(wsB, 0.5)

print("--- A: JS-shaped OFFER -> B ---")
offer = {"type": "OFFER", "dst": idB, "payload": {"sdp": {"type": "offer", "sdp": SDP_OFFER}, "type": "data",
         "connectionId": conn_id, "metadata": None, "label": "p2ptun", "reliable": True, "serialization": "binary"}}
wsA.send_text(json.dumps(offer))
print("[A]"); m.drain(wsA, 1.0)
print("[B]"); m.drain(wsB, 1.0)

print("--- B: JS-shaped ANSWER (only sdp/type/connectionId) -> A ---")
answer = {"type": "ANSWER", "dst": idA, "payload": {"sdp": {"type": "answer", "sdp": SDP_ANSWER}, "type": "data", "connectionId": conn_id}}
wsB.send_text(json.dumps(answer))
print("[B]"); m.drain(wsB, 1.0)
print("[A]"); m.drain(wsA, 1.0)

print("--- A: CANDIDATE -> B ---")
cand = {"type": "CANDIDATE", "dst": idB, "payload": {"candidate": {"candidate": "candidate:1 1 udp 1 127.0.0.1 11111 typ host", "sdpMid": "0", "sdpMLineIndex": 0, "usernameFragment": "abcd"}, "type": "data", "connectionId": conn_id}}
wsA.send_text(json.dumps(cand))
print("[A]"); m.drain(wsA, 1.0)
print("[B]"); m.drain(wsB, 1.0)

print("--- B: CANDIDATE -> A ---")
wsB.send_text(json.dumps({**cand, "dst": idA}))
print("[B]"); m.drain(wsB, 1.0)
print("[A]"); m.drain(wsA, 1.0)

print("--- B: HEARTBEAT, idle 6s to see connection survives ---")
wsB.send_text(json.dumps({"type": "HEARTBEAT"}))
print("[B]"); m.drain(wsB, 3.0)
print("A state:", wsA.s.fileno() != -1, " B state:", wsB.s.fileno() != -1)
wsA.close(); wsB.close()
print("DONE")
