#!/usr/bin/env python3
"""ANSWER 为什么被 1008：拆开看 msg.type 与 sdp.type/sdp 内容的影响。"""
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

def base_payload(sdp_type, sdp, serial="default"):
    return {"sdp": {"type": sdp_type, "sdp": sdp}, "type": "data", "connectionId": "dc_" + hexs(16),
            "label": "p2ptun", "metadata": "x", "reliable": True, "serialization": serial}

scen = sys.argv[1]; dst = sys.argv[2] if len(sys.argv) > 2 else "rawtest-nope-peer"
if scen == "offer_msg_sdp_answer":
    msg = {"type": "OFFER", "dst": dst, "payload": base_payload("answer", SDP_ANSWER)}
elif scen == "answer_msg_sdp_offer":
    msg = {"type": "ANSWER", "dst": dst, "payload": base_payload("offer", SDP_OFFER)}
elif scen == "answer_msg_full_clean":
    msg = {"type": "ANSWER", "dst": dst, "payload": base_payload("answer", SDP_ANSWER)}
elif scen == "answer_msg_binary":
    msg = {"type": "ANSWER", "dst": dst, "payload": base_payload("answer", SDP_ANSWER, "binary")}
elif scen == "answer_msg_actpass_sdp":
    msg = {"type": "ANSWER", "dst": dst, "payload": base_payload("answer", SDP_OFFER)}
elif scen == "answer_msg_to_real_dst":
    msg = {"type": "ANSWER", "dst": "lumin-nmb1-10089", "payload": base_payload("answer", SDP_ANSWER)}
elif scen == "candidate_msg_with_sdp_null":
    msg = {"type": "CANDIDATE", "dst": dst, "payload": {"candidate": {"candidate": "candidate:1 1 udp 1 127.0.0.1 11111 typ host", "sdpMid": "0", "sdpMLineIndex": 0, "usernameFragment": "abcd"}, "type": "data", "connectionId": "dc_" + hexs(16), "sdp": None}}
else:
    raise SystemExit("unknown " + scen)

rid = m.rand_id("rawtest-"); tok = "".join(random.choice(string.ascii_letters + string.digits) for _ in range(11))
ws = m.WS(m.HOST, f"/peerjs?key=peerjs&id={rid}&token={tok}&version=1.5.2")
if m.drain(ws, 1.2) != "open":
    ws.close(); print("RESULT", scen, "pre-close"); sys.exit(0)
ws.send_text(json.dumps(msg))
r = m.drain(ws, 2.5)
ws.close()
print("RESULT", scen, r)
