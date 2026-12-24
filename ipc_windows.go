//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"
)

const pipePrefix = `\\.\pipe\`

// validateIPCEndpoint 在 Windows 上只接受命名管道路径 \\.\pipe\<name>.
func validateIPCEndpoint(addr string) error {
	if !strings.HasPrefix(strings.ToLower(addr), pipePrefix) || len(addr) <= len(pipePrefix) {
		return fmt.Errorf(`expected a Windows named pipe path \\.\pipe\<name>, e.g. \\.\pipe\cua-driver`)
	}
	return nil
}

type pipeAddr string

func (pipeAddr) Network() string { return "pipe" }

func (a pipeAddr) String() string { return string(a) }

// pipeConn 用 overlapped I/O 包装一个命名管道句柄, 实现 net.Conn.
// 同一方向一次只允许一个 Read/Write; 截止时间在每次操作开始时生效, 不会打断已阻塞的调用.
type pipeConn struct {
	h    windows.Handle
	path string

	readMu  sync.Mutex
	writeMu sync.Mutex

	closed    atomic.Bool
	closeOnce sync.Once

	deadlineMu    sync.Mutex
	readDeadline  time.Time
	writeDeadline time.Time
}

func newPipeConn(h windows.Handle, path string) *pipeConn {
	return &pipeConn{h: h, path: path}
}

func (c *pipeConn) LocalAddr() net.Addr  { return pipeAddr(c.path) }
func (c *pipeConn) RemoteAddr() net.Addr { return pipeAddr(c.path) }

func (c *pipeConn) SetDeadline(t time.Time) error {
	c.deadlineMu.Lock()
	c.readDeadline = t
	c.writeDeadline = t
	c.deadlineMu.Unlock()
	return nil
}

func (c *pipeConn) SetReadDeadline(t time.Time) error {
	c.deadlineMu.Lock()
	c.readDeadline = t
	c.deadlineMu.Unlock()
	return nil
}

func (c *pipeConn) SetWriteDeadline(t time.Time) error {
	c.deadlineMu.Lock()
	c.writeDeadline = t
	c.deadlineMu.Unlock()
	return nil
}

func (c *pipeConn) getReadDeadline() time.Time {
	c.deadlineMu.Lock()
	defer c.deadlineMu.Unlock()
	return c.readDeadline
}

func (c *pipeConn) getWriteDeadline() time.Time {
	c.deadlineMu.Lock()
	defer c.deadlineMu.Unlock()
	return c.writeDeadline
}

func (c *pipeConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.readMu.Lock()
	defer c.readMu.Unlock()
	if c.closed.Load() {
		return 0, net.ErrClosed
	}
	deadline := c.getReadDeadline()
	if !deadline.IsZero() && !time.Now().Before(deadline) {
		return 0, os.ErrDeadlineExceeded
	}
	n, err := c.doOverlapped(func(ov *windows.Overlapped, done *uint32) error {
		return windows.ReadFile(c.h, p, done, ov)
	}, deadline)
	runtime.KeepAlive(p)
	if err != nil {
		return 0, c.mapIOErr(err, true)
	}
	return int(n), nil
}

func (c *pipeConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	total := 0
	for len(p) > 0 {
		if c.closed.Load() {
			return total, net.ErrClosed
		}
		deadline := c.getWriteDeadline()
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			return total, os.ErrDeadlineExceeded
		}
		chunk := p
		n, err := c.doOverlapped(func(ov *windows.Overlapped, done *uint32) error {
			return windows.WriteFile(c.h, chunk, done, ov)
		}, deadline)
		runtime.KeepAlive(chunk)
		if n > 0 {
			total += int(n)
			p = p[n:]
		}
		if err != nil {
			return total, c.mapIOErr(err, false)
		}
		if n == 0 {
			return total, io.ErrShortWrite
		}
	}
	return total, nil
}

func (c *pipeConn) Close() error {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		// 先取消挂起的 overlapped IO 让阻塞中的 Read/Write 返回, 再关句柄.
		_ = windows.CancelIoEx(c.h, nil)
		_ = windows.CloseHandle(c.h)
	})
	return nil
}

// doOverlapped 发起一次 overlapped 读写并等它完成, 返回实际传输字节数.
func (c *pipeConn) doOverlapped(start func(ov *windows.Overlapped, done *uint32) error, deadline time.Time) (uint32, error) {
	var n uint32
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(ev)
	ov := new(windows.Overlapped)
	ov.HEvent = ev

	err = start(ov, &n)
	if err == nil {
		return n, nil
	}
	if !errors.Is(err, windows.ERROR_IO_PENDING) {
		return 0, err
	}
	timedOut, werr := c.waitOverlapped(ov, deadline)
	if werr != nil {
		return 0, werr
	}
	if timedOut {
		return 0, os.ErrDeadlineExceeded
	}
	if err := windows.GetOverlappedResult(c.h, ov, &n, true); err != nil {
		return 0, err
	}
	return n, nil
}

// waitOverlapped 等待 ov 的事件, 期间每 100ms 检查一次关闭/截止时间.
// 超时或连接已关时用 CancelIoEx 取消并回收该 IO.
func (c *pipeConn) waitOverlapped(ov *windows.Overlapped, deadline time.Time) (bool, error) {
	for {
		if c.closed.Load() {
			c.cancelAndReap(ov)
			return false, net.ErrClosed
		}
		waitMs := uint32(100)
		if !deadline.IsZero() {
			rem := time.Until(deadline)
			if rem <= 0 {
				c.cancelAndReap(ov)
				return true, nil
			}
			if ms := uint32(rem / time.Millisecond); ms < waitMs {
				if ms == 0 {
					ms = 1
				}
				waitMs = ms
			}
		}
		code, err := windows.WaitForSingleObject(ov.HEvent, waitMs)
		if err != nil {
			return false, err
		}
		if code == windows.WAIT_OBJECT_0 {
			return false, nil
		}
		// WAIT_TIMEOUT: 回到循环顶部检查 closed / deadline.
	}
}

func (c *pipeConn) cancelAndReap(ov *windows.Overlapped) {
	_ = windows.CancelIoEx(c.h, ov)
	var n uint32
	// 等内核把被取消的 IO 收尾, 保证 ov / event 返回后不再被内核引用.
	_ = windows.GetOverlappedResult(c.h, ov, &n, true)
}

func (c *pipeConn) mapIOErr(err error, isRead bool) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, net.ErrClosed), errors.Is(err, os.ErrDeadlineExceeded):
		return err
	case errors.Is(err, windows.ERROR_BROKEN_PIPE), errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED), errors.Is(err, windows.ERROR_NO_DATA):
		// 对端关闭: 读端表现为 EOF, 写端表现为管道已关.
		if isRead {
			return io.EOF
		}
		return io.ErrClosedPipe
	case errors.Is(err, windows.ERROR_OPERATION_ABORTED), errors.Is(err, windows.ERROR_INVALID_HANDLE):
		if c.closed.Load() {
			return net.ErrClosed
		}
		return err
	}
	return err
}

// dialIPC 连接一个已存在的命名管道; 实例全忙 (ERROR_PIPE_BUSY) 时短暂重试直到 ctx 取消/超时.
func dialIPC(ctx context.Context, path string) (net.Conn, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
	}
	path16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	for {
		h, err := windows.CreateFile(path16, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0)
		if err == nil {
			return newPipeConn(h, path), nil
		}
		if errors.Is(err, windows.ERROR_PIPE_BUSY) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
			continue
		}
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
			return nil, fmt.Errorf("named pipe %q not found", path)
		}
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
}

// pipeListener 在 \\.\pipe\<name> 上监听; 每个连上的客户端占一个实例, 同时预留下一个实例.
type pipeListener struct {
	path string

	mu           sync.Mutex
	closed       bool
	pending      windows.Handle // 空闲的监听实例, 等下一个客户端
	acceptHandle windows.Handle // 正在 Accept 中的实例
	acceptOv     *windows.Overlapped

	closeOnce sync.Once
}

func listenIPC(path string) (net.Listener, error) {
	h, err := createPipeInstance(path, true)
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_PIPE_BUSY) {
			return nil, fmt.Errorf("named pipe %q already exists or is not accessible: %w", path, err)
		}
		return nil, fmt.Errorf("listen named pipe %q: %w", path, err)
	}
	return &pipeListener{path: path, pending: h}, nil
}

// createPipeInstance 创建一个管道实例. first=true 时带 FILE_FLAG_FIRST_PIPE_INSTANCE,
// 名字已存在会失败, 避免误抢别的进程已在用的管道. 默认安全描述符只允许同用户/SYSTEM/管理员访问.
func createPipeInstance(path string, first bool) (windows.Handle, error) {
	name16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	openMode := uint32(windows.PIPE_ACCESS_DUPLEX | windows.FILE_FLAG_OVERLAPPED)
	if first {
		openMode |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
	}
	pipeMode := uint32(windows.PIPE_TYPE_BYTE | windows.PIPE_READMODE_BYTE | windows.PIPE_REJECT_REMOTE_CLIENTS)
	return windows.CreateNamedPipe(name16, openMode, pipeMode, windows.PIPE_UNLIMITED_INSTANCES, 64*1024, 64*1024, 0, nil)
}

func (l *pipeListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	if l.closed || l.pending == 0 {
		l.mu.Unlock()
		return nil, net.ErrClosed
	}
	h := l.pending
	l.pending = 0
	l.acceptHandle = h
	l.mu.Unlock()

	// 先为下一个客户端准备新实例, 本连接一建立, 下一个客户端就能连上.
	next, err := createPipeInstance(l.path, false)
	if err != nil {
		l.finishAccept()
		_ = windows.CloseHandle(h)
		return nil, err
	}

	conn, err := l.acceptOn(h)
	if err != nil {
		_ = windows.CloseHandle(next)
		_ = windows.CloseHandle(h)
		l.finishAccept()
		return nil, err
	}

	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		_ = conn.Close()
		_ = windows.CloseHandle(next)
		l.finishAccept()
		return nil, net.ErrClosed
	}
	l.pending = next
	l.acceptHandle = 0
	l.acceptOv = nil
	l.mu.Unlock()
	return conn, nil
}

// acceptOn 在监听实例 h 上等客户端连接. 成功返回接管 h 的 pipeConn.
func (l *pipeListener) acceptOn(h windows.Handle) (net.Conn, error) {
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(ev)
	ov := new(windows.Overlapped)
	ov.HEvent = ev

	l.mu.Lock()
	l.acceptOv = ov
	l.mu.Unlock()

	err = windows.ConnectNamedPipe(h, ov)
	switch {
	case err == nil, errors.Is(err, windows.ERROR_PIPE_CONNECTED):
		return newPipeConn(h, l.path), nil
	case errors.Is(err, windows.ERROR_IO_PENDING):
		// 等事件或 Close 的取消.
	default:
		return nil, err
	}

	for {
		code, werr := windows.WaitForSingleObject(ev, 100)
		if werr != nil {
			return nil, werr
		}
		if code == windows.WAIT_OBJECT_0 {
			var n uint32
			if gerr := windows.GetOverlappedResult(h, ov, &n, false); gerr != nil {
				if l.isClosed() {
					return nil, net.ErrClosed
				}
				return nil, gerr
			}
			if l.isClosed() {
				return nil, net.ErrClosed
			}
			return newPipeConn(h, l.path), nil
		}
		if l.isClosed() {
			// 取消挂起的 ConnectNamedPipe, 等内核回收后再返回, 避免 ov/event 提前释放.
			_ = windows.CancelIoEx(h, ov)
			var n uint32
			_ = windows.GetOverlappedResult(h, ov, &n, true)
			return nil, net.ErrClosed
		}
	}
}

func (l *pipeListener) Close() error {
	l.closeOnce.Do(func() {
		l.mu.Lock()
		l.closed = true
		pending := l.pending
		l.pending = 0
		active := l.acceptHandle
		ov := l.acceptOv
		l.mu.Unlock()

		if pending != 0 {
			_ = windows.CloseHandle(pending)
		}
		if active != 0 && ov != nil {
			// 唤醒阻塞在 ConnectNamedPipe 的 Accept, 句柄由 Accept 负责关闭.
			_ = windows.CancelIoEx(active, ov)
		}
	})
	return nil
}

func (l *pipeListener) Addr() net.Addr { return pipeAddr(l.path) }

func (l *pipeListener) isClosed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}

func (l *pipeListener) finishAccept() {
	l.mu.Lock()
	l.acceptHandle = 0
	l.acceptOv = nil
	l.mu.Unlock()
}
