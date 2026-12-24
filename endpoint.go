package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"
	"time"
)

// endpointKind 表示一个端点走 TCP 还是本机 IPC (Unix domain socket / Windows 命名管道).
type endpointKind int

const (
	endpointTCP endpointKind = iota
	endpointIPC
)

func (k endpointKind) String() string {
	if k == endpointIPC {
		return "ipc"
	}
	return "tcp"
}

type endpoint struct {
	raw  string
	kind endpointKind
}

func (e endpoint) isIPC() bool { return e.kind == endpointIPC }

// parseEndpoint 只根据地址本身推断传输方式, 不引入前缀:
//   - host:port (端口是 0-65535 的数字) -> TCP
//   - 其余交给各平台的 IPC 规则判断: Unix 上是含 "/" 的 socket 路径 (如 /tmp/cua.sock),
//     Windows 上是命名管道 (\\.\pipe\<name>)
//   - 两边都不像 -> 报错, 不静默回退
func parseEndpoint(flagName, raw string) (endpoint, error) {
	addr := strings.TrimSpace(raw)
	if addr == "" {
		return endpoint{}, fmt.Errorf("invalid -%s %q: empty endpoint", flagName, raw)
	}
	if host, port, err := net.SplitHostPort(addr); err == nil {
		if p, perr := strconv.Atoi(port); perr == nil {
			if p < 0 || p > 65535 {
				return endpoint{}, fmt.Errorf("invalid -%s %q: port must be 0-65535, got %q", flagName, raw, port)
			}
			if host == "" && flagName == "target" {
				return endpoint{}, fmt.Errorf("invalid -%s %q: host must not be empty", flagName, raw)
			}
			return endpoint{raw: addr, kind: endpointTCP}, nil
		}
		// host:port 形状但端口不是数字: 明确报端口错误, 不要误判成 IPC 路径.
		if host == "localhost" || strings.ContainsAny(host, ".:") {
			return endpoint{}, fmt.Errorf("invalid -%s %q: port must be 0-65535, got %q", flagName, raw, port)
		}
	}
	if err := validateIPCEndpoint(addr); err != nil {
		return endpoint{}, fmt.Errorf("invalid -%s %q: not a TCP address (host:port) and not an IPC endpoint (%s)", flagName, raw, err.Error())
	}
	return endpoint{raw: addr, kind: endpointIPC}, nil
}

// dialEndpoint 连接目标端点: TCP 沿用原来的 5s 超时 + ctx 取消; IPC 走平台实现.
func dialEndpoint(ctx context.Context, raw string) (net.Conn, error) {
	ep, err := parseEndpoint("target", raw)
	if err != nil {
		return nil, err
	}
	if ep.kind == endpointTCP {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", ep.raw)
	}
	return dialIPC(ctx, ep.raw)
}

// listenEndpoint 监听本地端点: TCP 用 net.Listen("tcp", ...), IPC 走平台实现.
func listenEndpoint(raw string) (net.Listener, error) {
	ep, err := parseEndpoint("listen", raw)
	if err != nil {
		return nil, err
	}
	if ep.kind == endpointTCP {
		return net.Listen("tcp", ep.raw)
	}
	return listenIPC(ep.raw)
}

// logConnectReadyTip 打印 connect 侧隧道就绪后的本地连接提示.
func logConnectReadyTip(listen string) {
	if listen == "" {
		return
	}
	if ep, err := parseEndpoint("listen", listen); err == nil && ep.isIPC() {
		log.Printf("connect: 提示 (tunnel ready) ➔ 本地 IPC 监听 %s 已就绪，连接方直接连该端点", listen)
		return
	}
	tipPort := portOf(listen)
	if tipPort == "22" || tipPort == "2222" {
		log.Printf("connect: 提示 (tunnel ready) ➔ 本地监听 %s 已就绪，连接命令: ssh -p %s user@127.0.0.1", listen, tipPort)
	} else {
		log.Printf("connect: 提示 (tunnel ready) ➔ 本地监听 %s 已就绪，测试代理命令: curl -x http://127.0.0.1:%s -I https://www.google.com", listen, tipPort)
	}
}
