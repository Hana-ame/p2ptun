//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"strings"
	"time"
)

// validateIPCEndpoint 在 Unix 上只接受含 "/" 的路径, 避免把 "bad"/"nope"
// 这类拼错的 host:port 当成相对路径的 socket 文件.
func validateIPCEndpoint(addr string) error {
	if !strings.Contains(addr, "/") {
		return fmt.Errorf(`expected a Unix socket path containing "/", e.g. /tmp/cua.sock`)
	}
	return nil
}

func dialIPC(ctx context.Context, path string) (net.Conn, error) {
	d := net.Dialer{Timeout: 5 * time.Second}
	c, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("IPC socket %q not found", path)
		}
		return nil, err
	}
	return c, nil
}

// listenIPC 监听 Unix domain socket.
//
// 上次进程异常退出可能留下 stale socket 文件: 确认它是 socket 且没人监听后清掉重来;
// 是普通文件或已有活进程在听则报错, 不擅自删除.
func listenIPC(path string) (net.Listener, error) {
	if fi, err := os.Stat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("IPC socket path %q exists and is not a socket", path)
		}
		if c, derr := net.DialTimeout("unix", path, 300*time.Millisecond); derr == nil {
			_ = c.Close()
			return nil, fmt.Errorf("IPC socket %q is already in use", path)
		}
		if rerr := os.Remove(path); rerr != nil {
			return nil, fmt.Errorf("remove stale IPC socket %q: %w", path, rerr)
		}
	}
	return net.Listen("unix", path)
}
