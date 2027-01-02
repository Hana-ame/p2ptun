#!/usr/bin/env python3
"""对 OFFER 逐字段做变体，找出 PeerJS 云端 1008 到底卡哪个字段。"""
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

def build(variant, dst):
    payload = {"sdp": {"type": "offer", "sdp": SDP}, "type": "data", "connectionId": "dc_" + hexs(16),
               "label": "p2ptun", "metadata": "x", "reliable": True, "serialization": "default"}
    if variant == "base":
        pass
    elif variant == "connid_p2p":
        payload["connectionId"] = "p2p-" + hexs(12)
    elif variant == "connid_short":
        payload["connectionId"] = "dc_rawtest01"
    elif variant == "meta_hex32":
        payload["metadata"] = hexs(32)
    elif variant == "cand_empty":
        payload["candidate"] = {"candidate": "", "sdpMid": "", "sdpMLineIndex": 0, "usernameFragment": ""}
    elif variant == "p2ptun_like":
        payload["connectionId"] = "p2p-" + hexs(12)
        payload["metadata"] = hexs(32)
        payload["candidate"] = {"candidate": "", "sdpMid": "", "sdpMLineIndex": 0, "usernameFragment": ""}
    elif variant == "small_sdp":
        payload["sdp"]["sdp"] = "v=0\r\n"
    elif variant == "no_label":
        payload["label"] = ""
    elif variant == "serial_binary":
        payload["serialization"] = "binary"
    elif variant == "reliable_false":
        payload["reliable"] = False
    elif variant == "type_binary":
        payload["type"] = "binary"
    elif variant == "pion_sdp":
        # pion 风格 SDP：candidate 行 + ice-ufrag/pwd 等
        payload["sdp"]["sdp"] = (
            "v=0\r\no=- 4611731400430051336 2 IN IP4 127.0.0.1\r\ns=-\r\nt=0 0\r\n"
            "a=group:BUNDLE 0\r\nm=application 9 UDP/DTLS/SCTP webrtc-datachannel\r\nc=IN IP4 0.0.0.0\r\n"
            "a=ice-ufrag:abcd\r\na=ice-pwd:abcdefghijklmnopqrstuvwx\r\na=ice-options:trickle\r\n"
            "a=fingerprint:sha-256 00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF\r\n"
            "a=setup:actpass\r\na=mid:0\r\na=sctp-port:5000\r\na=max-message-size:262144\r\n"
            "a=candidate:1234567890 1 udp 2130706431 192.168.1.100 54321 typ host\r\n"
            "a=candidate:1234567891 1 udp 1694498815 203.0.113.7 54321 typ srflx raddr 192.168.1.100 rport 54321\r\n")
    else:
        raise SystemExit("unknown variant " + variant)
    return {"type": "OFFER", "dst": dst, "payload": payload}

variant = sys.argv[1]
dst = sys.argv[2] if len(sys.argv) > 2 else "rawtest-nope-peer"
rid = m.rand_id("rawtest-")
tok = "".join(random.choice(string.ascii_letters + string.digits) for _ in range(11))
ws = m.WS(m.HOST, f"/peerjs?key=peerjs&id={rid}&token={tok}&version=1.5.2")
print(f"=== variant {variant}")
if m.drain(ws, 1.2) != "open":
    ws.close(); sys.exit(0)
ws.send_text(json.dumps(build(variant, dst)))
r = m.drain(ws, 3.0)
ws.close()
print("RESULT", variant, r)
