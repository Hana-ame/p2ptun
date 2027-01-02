# 2027-01-02 PeerJS 公共信令 1008 调试证据

本目录保存 2027-01-02 排查 p2ptun 连接 `0.peerjs.com` 时出现 `websocket: close 1008 (policy violation)` 的原始记录：
信令层的隔离探测（signaling trace）与 p2ptun 端到端测试日志（test trace）。

## 背景

- 现象：p2ptun v0.6.1 连上 `wss://0.peerjs.com` 后，发出 OFFER 即被 `close 1008 (policy violation)` 断开。
- 测试拓扑：本机 Windows 跑 `p2ptun connect`（listen `127.0.0.1:2222`，peer `lumin-nmb1-10089`，`proto=hy2`）↔ AutoDL Linux 实例跑 `p2ptun expose`（target `127.0.0.1:22`），broker `wss://0.peerjs.com`。
- 相关修复：PR #3（commit `06a4f9e`，合并提交 `515a618`，随后打了 tag `v0.6.2`）。

## 文件索引

| 路径 | 内容 |
| --- | --- |
| `signaling-trace.md` | 信令探测轨迹整理：每个实验发送的消息形状 → `0.peerjs.com` 的响应 |
| `raw/signaling-probe-output.txt` | 9 组信令探测的原始终端输出（原样） |
| `probes/wsprobe_*.py` | 产生上述轨迹的探测脚本（Python 3 标准库，自实现最小 WebSocket 客户端） |
| `test-trace.md` | 端到端测试轨迹整理：换二进制前后时间线、关键日志摘录、计数统计 |
| `logs/p2ptun-connect-2027-01-02.txt` | 本机 connect 端日志快照（02:45:53 – 11:03:48，5290 行，未删改） |
| `logs/p2ptun-expose-excerpts.txt` | 实例 expose 端日志抓取片段（去重、按时间排序；非完整日志） |
| `raw/test-log-captures.txt` | 端到端测试期间抓取的原始终端输出汇编（14 节） |
| `probes/stun_test.py` | 测试期间用的 STUN binding 探测脚本 |

## 实测要点（只列记录里能直接看到的事实）

1. 旧形状的 OFFER（payload 里带空的 `candidate` 对象，或 SDP 过短）→ 服务器回 `[CLOSE frame] code=1008 reason=''`；同形状重复 3 次均为 close（`wsprobe_rep.py`）。
2. 按 peerjs 1.5.5 浏览器客户端的形状裁剪后：`base_offer`、`candidate_clean` 各 3 次全部 open；两端按 JS 客户端形状交换 OFFER / ANSWER / CANDIDATE（`wsprobe_pair2.py`）全部转发成功，连接保持打开（`A state: True  B state: True`）。
3. `LEAVE` 无论 payload 是什么形状，发送即被 1008 关闭（`wsprobe_more.py` 5 种形状 + `wsprobe_fix.py` 2 种形状全部 close）。
4. 两端换成 main@515a618 的构建后（本机 exe sha256 `c5e8c5…`、实例 sha256 `8e9fb2…`），本地日志不再出现 1008（最后一次 1008 是 03:14:15，换二进制之前）；03:15:13–03:29:19 共 25 次 `received answer` + `pc state=connecting`，`pc state=connected` 0 次；03:29:42 起不再收到 answer（`pc=new` 超时）。详见 `test-trace.md`。

## 说明与限制

- 信令探测脚本在 AutoDL 实例上运行（`/root/miniconda3/bin/python`，向 `0.peerjs.com:443` 直连）；探测输出的每行没有自带时间戳，只有 expose 日志能与其中一次中继测试对上（03:00:22）。
- 实例 expose 的完整日志未及拷贝（事后实例 SSH 端口已 connection refused），只有调试过程中抓取到的片段。
- 本机 connect 日志是快照：抓取时本机守护进程仍在运行并继续追加日志（快照 5290 行，末行 11:03:48）。
- 日志中出现的 `<SECRET>` 是 p2ptun 自身打印的占位符；实际 secret 未出现在任何日志里。
