//go:build !windows

package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

// TestIPCTargetAndListenEndToEnd 在真实 DataChannel 上验证两端都用 IPC 端点:
// expose 侧 -target 是 Unix socket, connect 侧 -listen 也是 Unix socket.
func TestIPCTargetAndListenEndToEnd(t *testing.T) {
	targetAddr := testIPCAddr(t, "e2e-target")
	targetLis, err := listenEndpoint(targetAddr)
	if err != nil {
		t.Fatalf("target listenEndpoint: %v", err)
	}
	t.Cleanup(func() { _ = targetLis.Close() })
	go func() {
		for {
			c, err := targetLis.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	localAddr := testIPCAddr(t, "e2e-local")
	localLis, err := listenEndpoint(localAddr)
	if err != nil {
		t.Fatalf("local listenEndpoint: %v", err)
	}
	t.Cleanup(func() { _ = localLis.Close() })

	a, b := newLoopbackPair(t)
	exposeCfg := config{target: targetAddr}
	exposeReg := newStreamReg()

	remoteReady := make(chan *transport, 1)
	a.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() != "p2ptun" {
			return
		}
		tr := newTransport(dc, func(tr *transport) frameHandler {
			return func(typ uint8, id uint32, payload []byte) {
				handleFrameExpose(exposeCfg, exposeReg, tr, nil, typ, id, payload)
			}
		}, nil)
		remoteReady <- tr
	})

	dc, err := b.CreateDataChannel("p2ptun", &webrtc.DataChannelInit{Ordered: boolPtr(true)})
	if err != nil {
		t.Fatalf("create datachannel: %v", err)
	}
	connectReg := newStreamReg()
	connectTr := newTransport(dc, func(tr *transport) frameHandler {
		return func(typ uint8, id uint32, payload []byte) {
			handleFrameConnect(connectReg, tr, typ, id, payload)
		}
	}, nil)

	negotiate(t, b, a)
	waitDataChannelOpen(t, dc, 10*time.Second)
	select {
	case <-remoteReady:
	case <-time.After(10 * time.Second):
		t.Fatal("expose side never received the datachannel")
	}
	t.Cleanup(func() { connectReg.closeAll() })

	// 模拟 runConnect 的 accept 循环: 本地 IPC 监听接到新连接就开一条 classic 流.
	go func() {
		for {
			localConn, err := localLis.Accept()
			if err != nil {
				return
			}
			id := connectReg.allocID()
			st := newStream(id, localConn)
			connectReg.add(st)
			cleanup := func() { connectReg.remove(id) }
			go connToDC(localConn, id, st, func(typ uint8, p []byte) error {
				return connectTr.send(typ, id, p)
			}, cleanup)
			go dcToConn(localConn, st, func() {
				_ = connectTr.send(frameRst, id, nil)
			}, cleanup)
			if err := connectTr.send(frameSyn, id, nil); err != nil {
				return
			}
		}
	}()

	var wg sync.WaitGroup
	errCh := make(chan error, 4)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			c, err := dialEndpoint(ctx, localAddr)
			cancel()
			if err != nil {
				errCh <- fmt.Errorf("dial #%d: %w", idx, err)
				return
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(10 * time.Second))
			msg := []byte("ipc-e2e-payload")
			if _, err := c.Write(msg); err != nil {
				errCh <- fmt.Errorf("write #%d: %w", idx, err)
				return
			}
			got := make([]byte, len(msg))
			if _, err := io.ReadFull(c, got); err != nil {
				errCh <- fmt.Errorf("read #%d: %w", idx, err)
				return
			}
			if !bytes.Equal(got, msg) {
				errCh <- fmt.Errorf("echo mismatch #%d: got %q want %q", idx, got, msg)
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("ipc e2e: %v", err)
		}
	}
}
