package safety

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/pocketlake/tuck/internal/brand"
)

const (
	ipcCmdOpenMain  = "OPEN_MAIN"
	ipcRespOK       = "OK"
	ipcMaxLineBytes = 4096
	// fixedIPCSocketDir avoids os.TempDir() ($TMPDIR), which varies between
	// Terminal, Finder, Spotlight, and launchd login sessions on macOS.
	fixedIPCSocketDir = "/tmp"
)

// InstanceSocketPath returns a short, per-user Unix domain socket path deterministically
// derived from lockPath in fixedIPCSocketDir ("/tmp"), independent of $TMPDIR so launches
// from Terminal, Finder, Spotlight, and login items always resolve the same socket
// (always well below macOS's 104-byte sun_path limit).
func InstanceSocketPath(lockPath string) string {
	clean := strings.TrimSpace(lockPath)
	if clean == "" {
		clean = brand.LockFilePath
	}
	clean = filepath.Clean(clean)
	sum := sha256.Sum256([]byte(clean))
	name := fmt.Sprintf("tuck-%d-%s.sock", os.Getuid(), hex.EncodeToString(sum[:6]))
	return filepath.Join(fixedIPCSocketDir, name)
}

// InstanceIPC listens on a per-user 0600 Unix domain socket so a duplicate launch
// can ask the active Tuck instance to show and focus its main window instead of silently failing.
type InstanceIPC struct {
	sockPath string
	ln       net.Listener
	onOpen   func()

	closeOnce sync.Once
	doneCh    chan struct{}
}

// StartInstanceIPC binds the per-user restricted Unix socket for lockPath.
// Caller must already hold the exclusive InstanceLock for lockPath.
func StartInstanceIPC(lockPath string, onOpenMain func()) (*InstanceIPC, error) {
	sockPath := InstanceSocketPath(lockPath)
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
		return nil, fmt.Errorf("prepare ipc dir: %w", err)
	}
	// Remove stale socket belonging to the current user (we already hold the lock).
	if st, err := os.Lstat(sockPath); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("refusing to overwrite non-socket path %s", sockPath)
		}
		if stat, ok := st.Sys().(*syscall.Stat_t); ok && int(stat.Uid) != os.Getuid() {
			return nil, fmt.Errorf("refusing to remove socket owned by uid %d", stat.Uid)
		}
		if err := os.Remove(sockPath); err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("remove stale ipc socket %s: %w", sockPath, err)
		}
	}

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, fmt.Errorf("listen ipc socket %s: %w", sockPath, err)
	}
	if err := os.Chmod(sockPath, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(sockPath)
		return nil, fmt.Errorf("chmod ipc socket: %w", err)
	}

	ipc := &InstanceIPC{
		sockPath: sockPath,
		ln:       ln,
		onOpen:   onOpenMain,
		doneCh:   make(chan struct{}),
	}
	go ipc.serve()
	return ipc, nil
}

// SocketPath returns the active Unix domain socket path.
func (s *InstanceIPC) SocketPath() string {
	if s == nil {
		return ""
	}
	return s.sockPath
}

func (s *InstanceIPC) serve() {
	defer close(s.doneCh)
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "[tuck] instance IPC server recovered panic: %v\n", r)
		}
	}()
	consecutiveErrs := 0
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			consecutiveErrs++
			if consecutiveErrs >= 32 {
				return
			}
			time.Sleep(time.Duration(consecutiveErrs) * 10 * time.Millisecond)
			continue
		}
		consecutiveErrs = 0
		go s.handleConn(conn)
	}
}

func (s *InstanceIPC) handleConn(conn net.Conn) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "[tuck] instance IPC handler recovered panic: %v\n", r)
		}
		_ = conn.Close()
	}()
	_ = conn.SetDeadline(time.Now().Add(1 * time.Second))

	// Enforce same-user peer credential check on Unix sockets.
	if uc, ok := conn.(*net.UnixConn); ok {
		if err := verifySameUserPeer(uc); err != nil {
			return
		}
	}

	reader := bufio.NewReader(io.LimitReader(conn, ipcMaxLineBytes))
	line, err := reader.ReadString('\n')
	if err != nil {
		return
	}
	cmd := strings.TrimSpace(line)
	if cmd == ipcCmdOpenMain {
		if s.onOpen != nil {
			s.onOpen()
		}
		_, _ = fmt.Fprintln(conn, ipcRespOK)
	}
}

// Close shuts down the IPC listener and removes the socket file.
func (s *InstanceIPC) Close() error {
	if s == nil {
		return nil
	}
	var err error
	s.closeOnce.Do(func() {
		if s.ln != nil {
			err = s.ln.Close()
		}
		<-s.doneCh
		if s.sockPath != "" {
			_ = os.Remove(s.sockPath)
		}
	})
	return err
}

// NotifyRunningInstance connects to the active Tuck instance's per-user socket
// and asks it to restore & focus its main window.
func NotifyRunningInstance(lockPath string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 600 * time.Millisecond
	}
	sockPath := InstanceSocketPath(lockPath)
	fi, err := os.Lstat(sockPath)
	if err != nil {
		return fmt.Errorf("running instance IPC unavailable (%s): %w", sockPath, err)
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("path %s is not a unix socket", sockPath)
	}
	if stat, ok := fi.Sys().(*syscall.Stat_t); ok && int(stat.Uid) != os.Getuid() {
		return fmt.Errorf("refusing to connect to socket owned by uid %d", stat.Uid)
	}

	conn, err := net.DialTimeout("unix", sockPath, timeout)
	if err != nil {
		return fmt.Errorf("connect running instance IPC: %w", err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	if _, err := fmt.Fprintln(conn, ipcCmdOpenMain); err != nil {
		return fmt.Errorf("send %s: %w", ipcCmdOpenMain, err)
	}
	reader := bufio.NewReader(io.LimitReader(conn, ipcMaxLineBytes))
	resp, err := reader.ReadString('\n')
	if err != nil {
		return fmt.Errorf("read IPC reply: %w", err)
	}
	if strings.TrimSpace(resp) != ipcRespOK {
		return fmt.Errorf("unexpected IPC reply: %q", strings.TrimSpace(resp))
	}
	return nil
}
