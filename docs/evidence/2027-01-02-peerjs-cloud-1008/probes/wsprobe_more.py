#!/usr/bin/env python3
"""再探：ANSWER 形状、LEAVE 各种形状。"""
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

def msg_for(scen, dst):
    if scen == "answer_clean":
        return {"type": "ANSWER", "dst": dst, "payload": {"sdp": {"type": "answer", "sdp": SDP_ANSWER}, "type": "data",
                "connectionId": "p2p-" + hexs(12), "label": "p2ptun", "metadata": "x", "reliable": True, "serialization": "default"}}
    if scen == "answer_with_empty_cand":
        return {"type": "ANSWER", "dst": dst, "payload": {"sdp": {"type": "answer", "sdp": SDP_ANSWER}, "type": "data",
                "connectionId": "p2p-" + hexs(12), "label": "p2ptun", "metadata": "x", "reliable": True, "serialization": "default",
                "candidate": {"candidate": "", "sdpMid": "", "sdpMLineIndex": 0, "usernameFragment": ""}}}
    if scen == "offer_with_valid_cand":
        return {"type": "OFFER", "dst": dst, "payload": {"sdp": {"type": "offer", "sdp": SDP_OFFER}, "type": "data",
                "connectionId": "p2p-" + hexs(12), "label": "p2ptun", "metadata": "x", "reliable": True, "serialization": "default",
                "candidate": {"candidate": "candidate:1 1 udp 1 127.0.0.1 11111 typ host", "sdpMid": "0", "sdpMLineIndex": 0, "usernameFragment": "abcd"}}}
    if scen == "leave_empty_payload":
        return {"type": "LEAVE", "dst": dst, "payload": {}}
    if scen == "leave_nopayload":
        return {"type": "LEAVE", "dst": dst}
    if scen == "leave_dc_connid":
        return {"type": "LEAVE", "dst": dst, "payload": {"type": "data", "connectionId": "dc_" + hexs(16)}}
    if scen == "leave_null_payload":
        return {"type": "LEAVE", "dst": dst, "payload": None}
    if scen == "leave_js_shape":
        # peerjs JS: {type: LEAVE, dst, payload: {type: 'data', connectionId, label, reliable, serialization, metadata}}
        return {"type": "LEAVE", "dst": dst, "payload": {"type": "data", "connectionId": "dc_" + hexs(16), "label": "", "reliable": False, "serialization": "binary", "metadata": None}}
    raise SystemExit("unknown scen " + scen)

scen = sys.argv[1]
dst = sys.argv[2] if len(sys.argv) > 2 else "rawtest-nope-peer"
rid = m.rand_id("rawtest-")
tok = "".join(random.choice(string.ascii_letters + string.digits) for _ in range(11))
ws = m.WS(m.HOST, f"/peerjs?key=peerjs&id={rid}&token={tok}&version=1.5.2")
if m.drain(ws, 1.2) != "open":
    ws.close(); sys.exit(0)
ws.send_text(json.dumps(msg_for(scen, dst)))
r = m.drain(ws, 2.5)
ws.close()
print("RESULT", scen, r)
