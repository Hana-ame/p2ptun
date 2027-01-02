#!/usr/bin/env python3
"""按场景发送不同 PeerJS 信令消息，看服务器在哪种消息上以 1008 关闭。"""
import sys, os, json, random, string, time
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import importlib.util
spec = importlib.util.spec_from_file_location("wsprobe_raw", os.path.join(os.path.dirname(os.path.abspath(__file__)), "wsprobe_raw.py"))
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)

scen = sys.argv[1]
dst = sys.argv[2] if len(sys.argv) > 2 else "rawtest-nope-peer"
rid = m.rand_id("rawtest-")
tok = "".join(random.choice(string.ascii_letters + string.digits) for _ in range(11))
ws = m.WS(m.HOST, f"/peerjs?key=peerjs&id={rid}&token={tok}&version=1.5.2")
print(f"=== scenario {scen}: id={rid}")
if m.drain(ws, 1.5) != "open":
    ws.close(); sys.exit(0)

if scen == "hb":
    ws.send_text(json.dumps({"type": "HEARTBEAT"}))
elif scen == "garbage":
    ws.send_text("hello")
elif scen == "unknown":
    ws.send_text(json.dumps({"type": "FOO", "dst": "x"}))
elif scen == "offer_nopayload":
    ws.send_text(json.dumps({"type": "OFFER", "dst": dst}))
elif scen == "offer_small":
    ws.send_text(json.dumps({"type": "OFFER", "dst": dst, "payload": {"sdp": {"type": "offer", "sdp": "v=0\r\n"}, "type": "data", "connectionId": "dc_rawtest01", "label": "p2ptun", "metadata": "x", "reliable": True, "serialization": "default"}}))
elif scen == "offer_realistic":
    sdp = ("v=0\r\no=- 1234567890123456789 2 IN IP4 127.0.0.1\r\ns=-\r\nt=0 0\r\na=group:BUNDLE 0\r\n"
           "a=extmap-allow-mixed\r\na=msid-semantic: WMS\r\nm=application 9 UDP/DTLS/SCTP webrtc-datachannel\r\n"
           "c=IN IP4 0.0.0.0\r\na=ice-ufrag:abcd\r\na=ice-pwd:abcdefghijklmnopqrstuvwx\r\na=ice-options:trickle\r\n"
           "a=fingerprint:sha-256 00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF\r\n"
           "a=setup:actpass\r\na=mid:0\r\na=sctp-port:5000\r\na=max-message-size:262144\r\n")
    ws.send_text(json.dumps({"type": "OFFER", "dst": dst, "payload": {"sdp": {"type": "offer", "sdp": sdp}, "type": "data", "connectionId": "dc_" + "".join(random.choice("abcdef0123456789") for _ in range(16)), "label": "p2ptun", "metadata": "x", "reliable": True, "serialization": "default"}}))
elif scen == "candidate":
    ws.send_text(json.dumps({"type": "CANDIDATE", "dst": dst, "payload": {"candidate": {"candidate": "candidate:1 1 udp 1 127.0.0.1 1 typ host", "sdpMid": "0", "sdpMLineIndex": 0, "foundation": "1", "component": "rtp", "priority": 1, "address": "127.0.0.1", "protocol": "udp", "port": 1, "type": "host", "tcpType": ""}, "type": "data", "connectionId": "dc_rawtest01"}}))
else:
    print("unknown scenario"); ws.close(); sys.exit(1)

print("[sent]", scen, "dst=", dst)
m.drain(ws, 4.0)
ws.close()
