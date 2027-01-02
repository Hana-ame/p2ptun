#!/usr/bin/env python3
"""模拟真实两端：A 发 OFFER 给 B，B 回 ANSWER 给 A，验证“收到 offer 后的 answer”是否被放行。"""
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

conn_id = "p2p-" + hexs(12)
idA, idB = rid(), rid()
wsA = m.WS(m.HOST, f"/peerjs?key=peerjs&id={idA}&token={tok()}&version=1.5.2")
wsB = m.WS(m.HOST, f"/peerjs?key=peerjs&id={idB}&token={tok()}&version=1.5.2")
print("A:", idA, "B:", idB)
print("--- drain A/B open ---")
m.drain(wsA, 1.0); m.drain(wsB, 0.5)
print("--- A sends OFFER to B ---")
offer = {"type": "OFFER", "dst": idB, "payload": {"sdp": {"type": "offer", "sdp": SDP_OFFER}, "type": "data",
         "connectionId": conn_id, "label": "p2ptun", "metadata": "x", "reliable": True, "serialization": "default"}}
wsA.send_text(json.dumps(offer))
print("[A drain]"); m.drain(wsA, 1.0)
print("[B drain]"); m.drain(wsB, 1.0)
print("--- B sends ANSWER to A ---")
answer = {"type": "ANSWER", "dst": idA, "payload": {"sdp": {"type": "answer", "sdp": SDP_ANSWER}, "type": "data",
          "connectionId": conn_id, "label": "p2ptun", "metadata": "x", "reliable": True, "serialization": "default"}}
wsB.send_text(json.dumps(answer))
print("[B drain]"); m.drain(wsB, 1.0)
print("[A drain]"); m.drain(wsA, 1.0)
print("--- A sends CANDIDATE to B ---")
cand = {"type": "CANDIDATE", "dst": idB, "payload": {"candidate": {"candidate": "candidate:1 1 udp 1 127.0.0.1 11111 typ host", "sdpMid": "0", "sdpMLineIndex": 0, "usernameFragment": "abcd"}, "type": "data", "connectionId": conn_id}}
wsA.send_text(json.dumps(cand))
print("[A drain]"); m.drain(wsA, 1.0)
print("[B drain]"); m.drain(wsB, 1.0)
print("--- B sends CANDIDATE to A ---")
cand2 = dict(cand); cand2["dst"] = idA
wsB.send_text(json.dumps(cand2))
print("[B drain]"); m.drain(wsB, 1.0)
print("[A drain]"); m.drain(wsA, 1.0)
wsA.close(); wsB.close()
print("DONE")
