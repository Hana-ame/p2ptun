package main

import (
	"context"
	"io"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// testIPCAddr 生成一个当前平台的 IPC 端点地址: Windows 是命名管道, 其余是 Unix socket 文件.
func testIPCAddr(t *testing.T, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return `\\.\pipe\p2ptun-test-` + name + "-" + randHex(6)
	}
	return filepath.Join(t.TempDir(), name+".sock")
}

// TestParseEndpointInference 锁住推断规则: 只看地址本身, host:port 是 TCP, 其余按平台 IPC 规则判断;
// 两边都不像就报错.
func TestParseEndpointInference(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:22", "localhost:8080", "[::1]:22", "0.0.0.0:0"} {
		ep, err := parseEndpoint("target", addr)
		if err != nil {
			t.Fatalf("parseEndpoint(target, %q): %v", addr, err)
		}
		if ep.kind != endpointTCP {
			t.Fatalf("%q should be TCP, got %v", addr, ep.kind)
		}
	}
	if ep, err := parseEndpoint("listen", ":0"); err != nil || ep.kind != endpointTCP {
		t.Fatalf("listen :0 should be TCP, got %v / %v", ep.kind, err)
	}
	for _, bad := range []string{"", "bad", "127.0.0.1", ":22x", "1.2.3.4:99999", "127.0.0.1:xx"} {
		if _, err := parseEndpoint("target", bad); err == nil {
			t.Fatalf("target %q should be rejected", bad)
		}
	}

	ipc := testIPCAddr(t, "infer")
	if ep, err := parseEndpoint("target", ipc); err != nil || ep.kind != endpointIPC {
		t.Fatalf("IPC addr %q should parse as IPC, got %v / %v", ipc, ep.kind, err)
	}

	// target 和 listen 可以各自独立选择 TCP 或 IPC.
	if _, err := parseConfig([]string{"-secret", "s", "-id", "t", "-target", ipc}, "expose"); err != nil {
		t.Fatalf("expose with IPC target: %v", err)
	}
	if _, err := parseConfig([]string{"-secret", "s", "-id", "t", "-target", "127.0.0.1:22"}, "expose"); err != nil {
		t.Fatalf("expose with TCP target: %v", err)
	}
	if _, err := parseConfig([]string{"-secret", "s", "peer", "-listen", ipc}, "connect"); err != nil {
		t.Fatalf("connect with IPC listen: %v", err)
	}
	if _, err := parseConfig([]string{"-secret", "s", "peer", "-listen", "127.0.0.1:2222"}, "connect"); err != nil {
		t.Fatalf("connect with TCP listen: %v", err)
	}
}

// TestTCPEndpointStillWorks 确认接入 IPC 后 TCP 端点的监听/拨号行为不变.
func TestTCPEndpointStillWorks(t *testing.T) {
	lis, err := listenEndpoint("127.0.0.1:0")
	if err != nil {
		t.Fatalf("listenEndpoint tcp: %v", err)
	}
	defer lis.Close()
	addr := lis.Addr().String()

	go func() {
		c, err := lis.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = io.Copy(c, c)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := dialEndpoint(ctx, addr)
	if err != nil {
		t.Fatalf("dialEndpoint tcp: %v", err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write([]byte("tcp-ok")); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, len("tcp-ok"))
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(buf) != "tcp-ok" {
		t.Fatalf("echo mismatch: %q", buf)
	}
}

// TestIPCEndpointRoundTrip 在本机 IPC 端点上完成 监听 -> 连续两次 拨号/回显 -> 关闭,
// 覆盖命名管道 (Windows) 与 Unix socket 两条实现.
func TestIPCEndpointRoundTrip(t *testing.T) {
	addr := testIPCAddr(t, "echo")
	lis, err := listenEndpoint(addr)
	if err != nil {
		t.Fatalf("listenEndpoint(%q): %v", addr, err)
	}
	defer lis.Close()
	if got := lis.Addr().String(); got != addr {
		t.Fatalf("listener addr = %q, want %q", got, addr)
	}

	go func() {
		for {
			c, err := lis.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}(c)
		}
	}()

	msg := "hello-ipc-roundtrip"
	for i := 0; i < 2; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		c, err := dialEndpoint(ctx, addr)
		cancel()
		if err != nil {
			t.Fatalf("dial #%d %q: %v", i, addr, err)
		}
		if _, err := c.Write([]byte(msg)); err != nil {
			_ = c.Close()
			t.Fatalf("write #%d: %v", i, err)
		}
		buf := make([]byte, len(msg))
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.ReadFull(c, buf); err != nil {
			_ = c.Close()
			t.Fatalf("read #%d: %v", i, err)
		}
		if string(buf) != msg {
			_ = c.Close()
			t.Fatalf("echo mismatch #%d: %q", i, buf)
		}
		if err := c.Close(); err != nil {
			t.Fatalf("close #%d: %v", i, err)
		}
	}
}

// TestIPCEndpointNotFound 端点不存在时必须明确报 not found.
func TestIPCEndpointNotFound(t *testing.T) {
	addr := testIPCAddr(t, "missing")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := dialEndpoint(ctx, addr)
	if err == nil {
		t.Fatalf("dial %q should fail", addr)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "not found") {
		t.Fatalf("dial %q error = %v, want it to mention not found", addr, err)
	}
}

// TestIPCListenerCloseUnblocksAccept 关闭监听必须立刻唤醒阻塞中的 Accept, 之后端点消失.
func TestIPCListenerCloseUnblocksAccept(t *testing.T) {
	addr := testIPCAddr(t, "close")
	lis, err := listenEndpoint(addr)
	if err != nil {
		t.Fatalf("listenEndpoint: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := lis.Accept()
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	if err := lis.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Accept should fail after listener closed")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Accept did not unblock after Close")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := dialEndpoint(ctx, addr); err == nil {
		t.Fatal("dial after close should fail")
	}
}
