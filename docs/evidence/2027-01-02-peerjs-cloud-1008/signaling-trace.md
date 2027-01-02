# 信令轨迹（signaling trace）— `0.peerjs.com` 对 p2ptun 信令帧的响应

- 日期：2027-01-02 凌晨（UTC+8）
- 对象：`wss://0.peerjs.com/peerjs?key=peerjs&id=rawtest-…&token=…&version=1.5.2`
- 方法：脚本自实现 WebSocket 握手；收到 `{"type":"OPEN"}` 后发一条消息，然后观察 3–4 秒内是否收到 `CLOSE 1008`。
- 原始输出：`raw/signaling-probe-output.txt`（下文引用均出自该文件）；探测脚本：`probes/wsprobe_*.py`。
- 对照物：npm `peerjs@1.5.5` 的 `dist/peerjs.js`（调试时读取的浏览器客户端发送形状）。

## 1. 复现：旧 p2ptun 形状的 OFFER 被立即 1008

`wsprobe_raw.py` 发送（payload 字段齐全，但 `sdp` 只有 `v=0\r\n`）：

```json
{"type":"OFFER","dst":"<peer>","payload":{"sdp":{"type":"offer","sdp":"v=0\r\n"},"type":"data","connectionId":"p2p-rawtest01","label":"p2ptun","metadata":"x","reliable":true,"serialization":"default"}}
```

目标为不存在的 peer 和真实 expose（`lumin-nmb1-10089`）各测一次，输出一致：

```
[ws] HTTP/1.1 101 Switching Protocols
[text] {"type":"OPEN"}
[still open after 2.0s]
[sent OFFER] dst= ...
[CLOSE frame] code=1008 reason=''
```

## 2. 场景探测（`wsprobe_scen.py`）

| 场景 | 发送的消息要点 | 结果 |
| --- | --- | --- |
| `hb` | `{"type":"HEARTBEAT"}` | still open after 4.0s |
| `garbage` | 文本 `hello` | CLOSE 1008 |
| `unknown` | `{"type":"FOO","dst":"x"}` | CLOSE 1008 |
| `offer_nopayload` | OFFER 无 payload | CLOSE 1008 |
| `candidate` | CANDIDATE，`candidate` 里带 `foundation/component/priority/address/protocol/port/type/tcpType` 等额外字段 | CLOSE 1008 |
| `offer_small` | OFFER 字段齐全，但 `sdp` 为 `v=0\r\n` | CLOSE 1008 |
| `offer_realistic` | OFFER 字段齐全 + 完整 SDP | still open after 4.0s |

## 3. OFFER 逐字段变体（`wsprobe_var.py`）

`base` = `{"sdp":{"type":"offer","sdp":<完整 SDP>},"type":"data","connectionId":"dc_<16hex>","label":"p2ptun","metadata":"x","reliable":true,"serialization":"default"}`。

| 变体 | 改动 | 结果 |
| --- | --- | --- |
| `base` | — | open |
| `connid_p2p` | `connectionId` 改成 `p2p-<12hex>` | open |
| `connid_short` | `connectionId` 改成 `dc_rawtest01` | open |
| `meta_hex32` | `metadata` 改成 32 位 hex | open |
| `cand_empty` | 加 `"candidate":{"candidate":"","sdpMid":"","sdpMLineIndex":0,"usernameFragment":""}` | **close 1008** |
| `p2ptun_like` | `p2p-` connectionId + hex metadata + 空 candidate | **close 1008** |
| `small_sdp` | `sdp.sdp` 改成 `v=0\r\n` | **close 1008** |
| `no_label` | `label=""` | open |
| `serial_binary` | `serialization="binary"` | open |
| `reliable_false` | `reliable=false` | open |
| `type_binary` | `payload.type="binary"` | **close 1008** |
| `pion_sdp` | 完整 pion 风格 SDP（含 a=candidate 行） | open |

## 4. ANSWER / LEAVE 变体（`wsprobe_more.py`、`wsprobe_ans.py`）

`wsprobe_more.py`（全部 CLOSE 1008）：

- `answer_clean`（`sdp/type/connectionId/label/metadata/reliable/serialization` 全字段）
- `answer_with_empty_cand`（再加空 `candidate`）
- `offer_with_valid_cand`（OFFER 里带一个有效 `candidate`）
- `leave_empty_payload`（`payload:{}`）
- `leave_nopayload`（无 payload）
- `leave_dc_connid`（`payload:{"type":"data","connectionId":"dc_…"}`）
- `leave_null_payload`（`payload:null`）
- `leave_js_shape`（`payload:{"type":"data","connectionId":"dc_…","label":"","reliable":false,"serialization":"binary","metadata":null}`）

`wsprobe_ans.py`（全部 CLOSE 1008）：

- `offer_msg_sdp_answer`、`answer_msg_sdp_offer`、`answer_msg_full_clean`、`answer_msg_binary`、`answer_msg_actpass_sdp`、`answer_msg_to_real_dst`、`candidate_msg_with_sdp_null`

> 记录显示：ANSWER 只要带 `label/metadata/reliable/serialization` 等旧字段就会 1008；按 JS 客户端只带 `sdp/type/connectionId` 的 ANSWER 可以通过（见第 7 节 `wsprobe_pair2.py`）。

## 5. 修复候选形状验证（`wsprobe_fix.py`）

| 场景 | 消息 | 结果 |
| --- | --- | --- |
| `candidate_clean` | `{"candidate":{...},"type":"data","connectionId":"p2p-…"}` | open |
| `candidate_with_empty_sdp` | 上面再加空 `sdp` 字段 | CLOSE 1008 |
| `candidate_p2ptun_full` | 旧 p2ptun 全字段 + 空 `sdp` + candidate | CLOSE 1008 |
| `candidate_p2ptun_reliable_false` | 同上，`reliable:false` | CLOSE 1008 |
| `leave_clean` | `{"type":"LEAVE","dst":…,"payload":{"type":"data","connectionId":"p2p-…"}}` | CLOSE 1008 |
| `leave_p2ptun_full` | 旧 p2ptun 全字段 LEAVE | CLOSE 1008 |
| `fixed_offer_relay` | 裁剪后的 OFFER 发给真实 expose `lumin-nmb1-10089`（metadata 故意写错） | 连接保持 open；expose 日志 03:00:22.853239 `rejected call from rawtest-bgjabfhx2h: bad secret` |

`fixed_offer_relay` 的输出：

```
=== fixed_offer_relay (id=rawtest-bgjabfhx2h)
[text] {"type":"OPEN"}
[still open after 1.2s]
[still open after 3.0s]
RESULT fixed_offer_relay open
```

说明裁剪后的 OFFER 已被服务器转发到 expose。

## 6. 重复 3 次（`wsprobe_rep.py`）

```
SUMMARY base_offer ['open', 'open', 'open']
SUMMARY answer_clean ['close', 'close', 'close']
SUMMARY leave_clean ['close', 'close', 'close']
SUMMARY candidate_clean ['open', 'open', 'open']
SUMMARY garbage ['close', 'close', 'close']
SUMMARY p2ptun_offer ['close', 'close', 'close']
```

## 7. 两端完整交换

### 7.1 旧形状（`wsprobe_pair.py`）

A 发 OFFER（旧形状，connectionId `p2p-…`）→ B 收到转发；B 回 ANSWER（旧全字段）→ **B 自己收到 `CLOSE 1008`**，A 未收到 answer；随后 A 发 CANDIDATE 时 B 已 `[tcp closed]`。

```
--- A sends OFFER to B ---
[B drain]
[text] {"type":"OFFER","payload":{"connectionId":"p2p-…",...}}
--- B sends ANSWER to A ---
[B drain]
[CLOSE frame] code=1008 reason=''
...
[B drain]
[tcp closed]
```

### 7.2 peerjs 1.5.5 客户端形状（`wsprobe_pair2.py`）

- 连接 URL 与 JS 客户端一致：`/peerjs?key=peerjs&id=…&token=…`（不带 `version`）。
- OFFER：`{"sdp":{"type":"offer","sdp":<SDP>},"type":"data","connectionId":"dc_<16hex>","metadata":null,"label":"p2ptun","reliable":true,"serialization":"binary"}`
- ANSWER：`{"sdp":{"type":"answer","sdp":<SDP>},"type":"data","connectionId":"dc_<16hex>"}`（仅三个字段）
- CANDIDATE：`{"candidate":{...},"type":"data","connectionId":"dc_<16hex>"}`

结果：OFFER → B 收到；ANSWER → A 收到；CANDIDATE A→B、B→A 都收到；`HEARTBEAT` 后空闲 3 秒仍保持；结尾 `A state: True  B state: True`。

## 8. 记录支持的结论

- `0.peerjs.com` 对客户端消息做严格形状校验：不合规的消息在收到后立刻以 WebSocket close code 1008 断开（reason 为空）。
- 放行的形状与 peerjs 1.5.5 浏览器客户端发送的形状一致；旧 p2ptun 多发字段（空 `candidate`、`sdp`/`candidate` 混入其它消息类型、全字段 ANSWER）以及旧的 `LEAVE` 都会被 1008。
- 因此修复方向（PR #3 / v0.6.2）：按消息类型裁剪 payload 字段，且不再发送 LEAVE。
