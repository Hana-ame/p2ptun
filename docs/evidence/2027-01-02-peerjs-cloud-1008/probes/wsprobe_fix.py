#!/usr/bin/env python3
"""验证：按 PeerJS 浏览器客户端形状（去掉空 candidate/空 sdp）发 OFFER/CANDIDATE/LEAVE 云端是否放行。"""
import sys, os, json, random, string, importlib.util
here = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("wsprobe_raw", os.path.join(here, "wsprobe_raw.py"))
m = importlib.util.module_from_spec(spec); spec.loader.exec_module(m)

SDP = ("v=0\r\no=- 1234567890123456789 2 IN IP4 127.0.0.1\r\ns=-\r\nt=0 0\r\na=group:BUNDLE 0\r\n"
       "a=extmap-allow-mixed\r\na=msid-semantic: WMS\r\nm=application 9 UDP/DTLS/SCTP webrtc-datachannel\r\n"
       "c=IN IP4 0.0.0.0\r\na=ice-ufrag:abcd\r\na=ice-pwd:abcdefghijklmnopqrstuvwx\r\na=ice-options:trickle\r\n"
       "a=fingerprint:sha-256 00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF\r\n"
       "a=setup:actpass\r\na=mid:0\r\na=sctp-port:5000\r\na=max-message-size:262144\r\n")

def hexs(n): return "".join(random.choice("0123456789abcdef") for _ in range(n))

def msg_for(scen, dst):
    if scen == "fixed_offer_relay":
        return {"type": "OFFER", "dst": dst, "payload": {"sdp": {"type": "offer", "sdp": SDP}, "type": "data",
                "connectionId": "p2p-" + hexs(12), "label": "p2ptun", "metadata": "x-wrong", "reliable": True,
                "serialization": "default"}}
    if scen == "candidate_clean":
        return {"type": "CANDIDATE", "dst": dst, "payload": {"candidate": {"candidate": "candidate:1 1 udp 1 127.0.0.1 11111 typ host", "sdpMid": "0", "sdpMLineIndex": 0, "usernameFragment": "abcd"}, "type": "data", "connectionId": "p2p-" + hexs(12)}}
    if scen == "candidate_with_empty_sdp":
        return {"type": "CANDIDATE", "dst": dst, "payload": {"sdp": {"type": "", "sdp": ""}, "candidate": {"candidate": "candidate:1 1 udp 1 127.0.0.1 11111 typ host", "sdpMid": "0", "sdpMLineIndex": 0, "usernameFragment": "abcd"}, "type": "data", "connectionId": "p2p-" + hexs(12)}}
    if scen == "candidate_p2ptun_full":
        return {"type": "CANDIDATE", "dst": dst, "payload": {"sdp": {"type": "", "sdp": ""}, "type": "data", "connectionId": "p2p-" + hexs(12), "label": "", "metadata": "", "reliable": None, "serialization": "", "candidate": {"candidate": "candidate:1 1 udp 1 127.0.0.1 11111 typ host", "sdpMid": "0", "sdpMLineIndex": 0, "usernameFragment": "abcd"}}}
    if scen == "candidate_p2ptun_reliable_false":
        return {"type": "CANDIDATE", "dst": dst, "payload": {"sdp": {"type": "", "sdp": ""}, "type": "data", "connectionId": "p2p-" + hexs(12), "label": "", "metadata": "", "reliable": False, "serialization": "", "candidate": {"candidate": "candidate:1 1 udp 1 127.0.0.1 11111 typ host", "sdpMid": "0", "sdpMLineIndex": 0, "usernameFragment": "abcd"}}}
    if scen == "leave_clean":
        return {"type": "LEAVE", "dst": dst, "payload": {"type": "data", "connectionId": "p2p-" + hexs(12)}}
    if scen == "leave_p2ptun_full":
        return {"type": "LEAVE", "dst": dst, "payload": {"sdp": {"type": "", "sdp": ""}, "type": "data", "connectionId": "p2p-" + hexs(12), "label": "", "metadata": "", "reliable": None, "serialization": "", "candidate": {"candidate": "", "sdpMid": "", "sdpMLineIndex": 0, "usernameFragment": ""}}}
    raise SystemExit("unknown scen " + scen)

scen = sys.argv[1]
dst = sys.argv[2] if len(sys.argv) > 2 else "rawtest-nope-peer"
rid = m.rand_id("rawtest-")
tok = "".join(random.choice(string.ascii_letters + string.digits) for _ in range(11))
ws = m.WS(m.HOST, f"/peerjs?key=peerjs&id={rid}&token={tok}&version=1.5.2")
print(f"=== {scen} (id={rid})")
if m.drain(ws, 1.2) != "open":
    ws.close(); sys.exit(0)
ws.send_text(json.dumps(msg_for(scen, dst)))
r = m.drain(ws, 3.0)
ws.close()
print("RESULT", scen, r)
