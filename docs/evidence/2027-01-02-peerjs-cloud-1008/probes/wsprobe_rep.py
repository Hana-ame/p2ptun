#!/usr/bin/env python3
"""重复试验：同一个消息形状多次发送，看 1008 是否稳定复现（排除偶发/限流干扰）。"""
import sys, os, json, random, string, time, importlib.util
here = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("wsprobe_raw", os.path.join(here, "wsprobe_raw.py"))
m = importlib.util.module_from_spec(spec); spec.loader.exec_module(m)

SDP = ("v=0\r\no=- 1234567890123456789 2 IN IP4 127.0.0.1\r\ns=-\r\nt=0 0\r\na=group:BUNDLE 0\r\n"
       "a=extmap-allow-mixed\r\na=msid-semantic: WMS\r\nm=application 9 UDP/DTLS/SCTP webrtc-datachannel\r\n"
       "c=IN IP4 0.0.0.0\r\na=ice-ufrag:abcd\r\na=ice-pwd:abcdefghijklmnopqrstuvwx\r\na=ice-options:trickle\r\n"
       "a=fingerprint:sha-256 00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF\r\n"
       "a=setup:actpass\r\na=mid:0\r\na=sctp-port:5000\r\na=max-message-size:262144\r\n")

def hexs(n): return "".join(random.choice("0123456789abcdef") for _ in range(n))

def build(scen, dst):
    if scen == "base_offer":
        return {"type": "OFFER", "dst": dst, "payload": {"sdp": {"type": "offer", "sdp": SDP}, "type": "data",
                "connectionId": "dc_" + hexs(16), "label": "p2ptun", "metadata": "x", "reliable": True, "serialization": "default"}}
    if scen == "answer_clean":
        return {"type": "ANSWER", "dst": dst, "payload": {"sdp": {"type": "answer", "sdp": SDP.replace("actpass", "active")}, "type": "data",
                "connectionId": "dc_" + hexs(16), "label": "p2ptun", "metadata": "x", "reliable": True, "serialization": "default"}}
    if scen == "leave_clean":
        return {"type": "LEAVE", "dst": dst, "payload": {"type": "data", "connectionId": "dc_" + hexs(16)}}
    if scen == "candidate_clean":
        return {"type": "CANDIDATE", "dst": dst, "payload": {"candidate": {"candidate": "candidate:1 1 udp 1 127.0.0.1 11111 typ host", "sdpMid": "0", "sdpMLineIndex": 0, "usernameFragment": "abcd"}, "type": "data", "connectionId": "dc_" + hexs(16)}}
    if scen == "garbage":
        return "hello"
    if scen == "p2ptun_offer":
        return {"type": "OFFER", "dst": dst, "payload": {"sdp": {"type": "offer", "sdp": SDP}, "type": "data",
                "connectionId": "p2p-" + hexs(12), "label": "p2ptun", "metadata": "x", "reliable": True, "serialization": "default",
                "candidate": {"candidate": "", "sdpMid": "", "sdpMLineIndex": 0, "usernameFragment": ""}}}
    raise SystemExit("unknown " + scen)

scen = sys.argv[1]; n = int(sys.argv[2]) if len(sys.argv) > 2 else 3
res = []
for i in range(n):
    rid = m.rand_id("rawtest-")
    tok = "".join(random.choice(string.ascii_letters + string.digits) for _ in range(11))
    try:
        ws = m.WS(m.HOST, f"/peerjs?key=peerjs&id={rid}&token={tok}&version=1.5.2")
    except Exception as e:
        print("connect err", e); res.append("err"); time.sleep(2); continue
    if m.drain(ws, 1.0) != "open":
        ws.close(); res.append("pre-close"); time.sleep(2); continue
    obj = build(scen, "rawtest-nope-peer")
    ws.send_text(obj if isinstance(obj, str) else json.dumps(obj))
    r = m.drain(ws, 2.0)
    ws.close(); res.append(r); time.sleep(2.5)
print("SUMMARY", scen, res)
