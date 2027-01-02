# 端到端测试轨迹（test trace）— p2ptun connect（本机）↔ expose（AutoDL）

- 日期：2027-01-02（UTC+8）
- 拓扑：本机 Windows `p2ptun connect`（listen `127.0.0.1:2222` → peer `lumin-nmb1-10089`，`proto=hy2`，`bandwidth=50Mbps`，broker `wss://0.peerjs.com`）↔ AutoDL Linux `p2ptun expose`（peer id `lumin-nmb1-10089`，target `127.0.0.1:22`）。
- 相关文件：`logs/p2ptun-connect-2027-01-02.txt`（本机完整日志快照）、`logs/p2ptun-expose-excerpts.txt`（实例日志抓取片段）、`raw/test-log-captures.txt`（原始终端输出汇编）。

## 1. 二进制版本

| 阶段 | 本机 connect (`p2ptun.exe`) | AutoDL expose (`p2ptun`) |
| --- | --- | --- |
| 修复前（v0.6.1 release） | sha256 `d5f2bf4bd531a0c4da97b07ff7130ba9a205d21ab7e601f20ed11364ddd42f08` | sha256 `66efd980e23bfc648c5c7796b6fce216ebc1ab13d24ebf270d6cb73ba5cfeec4` |
| 修复后（main@515a618 CI 构建） | sha256 `c5e8c5601b2e589a32ab8d75cd5a99d259bccb20ffec046ca803c26c6624a411` | sha256 `8e9fb2e45fbec2bb47b60e02c0132ae1e1052a50de4373a3567d805d19196278` |

替换时间：本机 03:14:24 重启为新 exe（旧 exe 另存为 `p2ptun-old-0.6.1.exe`）；实例 03:14:56 重启为新二进制（旧文件另存为 `p2ptun-old-0.6.1`）。

## 2. 时间线（摘录自日志原文）

### 2.1 修复前：每次发出 OFFER 即 1008

本机日志（v0.6.1，02:45:53 启动）：

```
2027/01/02 02:45:53.216925 connect: starting (id=phone-0080175c, peer=lumin-nmb1-10089, listen=127.0.0.1:2222, proto=hy2, bandwidth=50Mbps, brokers=wss://0.peerjs.com,wss://1.peerjs.com, on_demand=false)
...
2027/01/02 03:14:07.172501 connect: signaling connected (wss://0.peerjs.com), calling peer lumin-nmb1-10089 (conn=p2p-f6354b84fd21)...
2027/01/02 03:14:07.548032 connect: signaling closed before P2P ready: websocket: close 1008 (policy violation)
2027/01/02 03:14:12.402539 connect: pc state=closed (conn=p2p-f6354b84fd21)
2027/01/02 03:14:12.402539 connect: session ended: session over (retry in 1s)
2027/01/02 03:14:15.349520 connect: signaling connected (wss://0.peerjs.com), calling peer lumin-nmb1-10089 (conn=p2p-88dd3bc564ae)...
2027/01/02 03:14:15.565460 connect: signaling closed before P2P ready: websocket: close 1008 (policy violation)
```

- 本机日志中 `close 1008` 共 **233 次**：第一次 `02:45:54`，最后一次 `03:14:15`（03:14:24 换新 exe 之前）。

实例 expose（仍是 v0.6.1；此时本机已是新 exe，发出的 OFFER 被服务器接受并转给了旧 expose）：

```
2027/01/02 03:14:37.281784 expose: incoming offer from phone-3acf15ff (conn=p2p-c2049a42706a, peers=1)
2027/01/02 03:14:37.282781 expose: [phone-3acf15ff/p2p-c2049a42706a] pc state=connecting
2027/01/02 03:14:37.504284 expose: signaling disconnected: websocket: close 1008 (policy violation) (reconnecting in 1s...)
```

### 2.2 修复后：信令通了（收到 answer），但 `pc` 停在 connecting

两边都换成 main@515a618 的构建之后：

```
2027/01/02 03:15:08.249426 connect: signaling connected (wss://0.peerjs.com), calling peer lumin-nmb1-10089 (conn=p2p-13df453dd8b6)...
2027/01/02 03:15:13.112522 connect: received answer from lumin-nmb1-10089 (conn=p2p-13df453dd8b6)
2027/01/02 03:15:13.113147 connect: pc state=connecting (conn=p2p-13df453dd8b6)
2027/01/02 03:15:27.465384 connect: tunnel not ready after 20s (pc=connecting), restarting session
2027/01/02 03:15:27.467129 connect: pc state=closed (conn=p2p-13df453dd8b6)
```

注：同一连接（`conn=p2p-13df453dd8b6`）本机日志记 `received answer` 为 03:15:13、实例日志记 `incoming offer` 为 03:15:24，两端时钟约有 11 秒差；以下均按原文引用，未调整时间。

实例 expose 侧同一会话：

```
2027/01/02 03:15:24.750349 expose: signaling connected (id=lumin-nmb1-10089, broker=wss://0.peerjs.com)
2027/01/02 03:15:24.751984 expose: incoming offer from phone-3acf15ff (conn=p2p-13df453dd8b6, peers=1)
2027/01/02 03:15:24.753338 expose: [phone-3acf15ff/p2p-13df453dd8b6] pc state=connecting
2027/01/02 03:16:09.793616 expose: [phone-3acf15ff/p2p-c5bb4085c193] datachannel not opened within 25s (pc=connecting), cleaning up session
```

这种「`received answer` → `pc state=connecting` → 20s 超时」的循环持续了 25 轮：

- 第一次 `received answer`：`03:15:13.112522`；最后一次：`03:29:19.158717`。
- `pc state=connecting` 25 次（同一区间）；`pc state=connected` **0 次**；`tunnel ready` 0 次；`control channel opened` 0 次。

### 2.3 03:29:42 之后：不再收到 answer（`pc=new`）

```
2027/01/02 03:29:42.853176 connect: signaling connected (wss://0.peerjs.com), calling peer lumin-nmb1-10089 (conn=p2p-deced19ed0b7)...
2027/01/02 03:30:02.056326 connect: tunnel not ready after 20s (pc=new), restarting session
2027/01/02 03:30:02.057520 connect: pc state=closed (conn=p2p-deced19ed0b7)
2027/01/02 03:30:02.057520 connect: session ended: session over (retry in 9.4s)
```

此后一直重复 `tunnel not ready after 20s (pc=new)`，再没有 `received answer`。

## 3. 统计（基于 `logs/p2ptun-connect-2027-01-02.txt`，5290 行，02:45:53 – 11:03:48）

| 模式 | 次数 | 首次 | 末次 |
| --- | --- | --- | --- |
| `close 1008` | 233 | 02:45:54 | 03:14:15 |
| `received answer` | 25 | 03:15:13 | 03:29:19 |
| `pc state=connecting` | 25 | 03:15:13 | 03:29:19 |
| `pc state=connected` | 0 | — | — |
| `tunnel not ready after 20s (pc=connecting)` | 25 | 03:15:27 | 03:29:37 |
| `tunnel not ready after 20s (pc=new)` | 742 | 03:14:44 | 11:03:29 |
| `tunnel ready` / `control channel opened` | 0 | — | — |

## 4. 快照时刻的状态（约 11:04）

- 本机状态接口 `http://127.0.0.1:18222/status`：`mode=connect`、`remote_peer=lumin-nmb1-10089`、`signaling_up=true`（正在某一轮信令连接中）、`active_peers=0`、`reconnects=742`、`last_error="session over (11:02:54)"`、`uptime=7h34m49s`。
- 实例 SSH 网关复核：

```
$ ssh -o BatchMode=yes -o ConnectTimeout=10 -p 10089 root@connect.nmb1.seetacloud.com 'echo alive'
banner exchange: Connection to UNKNOWN port -1: Connection refused
exit=255
```

## 5. 附录：STUN 映射实测（03:17 左右，`probes/stun_test.py`）

本机：

```
stun.cloudflare.com:3478 -> mapped 150.211.191.84:2988
stun.l.google.com:19302 -> mapped 150.211.191.84:2989
stun.miwifi.com:3478 -> mapped 183.193.27.22:10940
stun.qq.com:3478 -> timeout
stun.chat.bilibili.com:3478 -> mapped 150.211.191.84:3007
```

AutoDL 实例：

```
stun.cloudflare.com:3478 -> 32.9.107.248:51540
stun.l.google.com:19302 -> 32.9.107.248:51545
stun.miwifi.com:3478 -> 1.27.207.186:59471
stun.qq.com:3478 -> TimeoutError: timed out
stun.chat.bilibili.com:3478 -> 32.9.107.248:51580
```
