package safety

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pocketlake/tuck/internal/brand"
)

func TestAcquireInstanceLockIsolationAndExclusion(t *testing.T) {
	externalLock := filepath.Join(t.TempDir(), "external-input-helper.lock")
	if _, err := AcquireInstanceLock(externalLock, externalLock); !errors.Is(err, ErrForbiddenLockPath) {
		t.Fatalf("expected ErrForbiddenLockPath for external conflict lock, got %v", err)
	}

	lockPath := filepath.Join(t.TempDir(), "toolkit-test.lock")
	first, err := AcquireInstanceLock(lockPath, externalLock)
	if err != nil {
		t.Fatalf("first AcquireInstanceLock failed: %v", err)
	}
	defer func() { _ = first.Release() }()

	if _, err := AcquireInstanceLock(lockPath, externalLock); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("expected ErrAlreadyRunning for second acquire, got %v", err)
	}

	if err := first.Release(); err != nil {
		t.Fatalf("Release failed: %v", err)
	}

	second, err := AcquireInstanceLock(lockPath, externalLock)
	if err != nil {
		t.Fatalf("re-acquire after Release failed: %v", err)
	}
	_ = second.Release()
}

func TestConflictLockPathsFromEnv(t *testing.T) {
	t.Setenv(brand.ConflictLocksEnv, " /tmp/a.lock , /tmp/b.lock, /tmp/a.lock ")
	paths := ConflictLockPathsFromEnv()
	if len(paths) != 2 || paths[0] != "/tmp/a.lock" || paths[1] != "/tmp/b.lock" {
		t.Fatalf("unexpected parsed conflict lock paths: %+v", paths)
	}
}

func TestDetectConflictDaemonReadOnly(t *testing.T) {
	fakeLock := filepath.Join(t.TempDir(), "other-daemon.lock")
	// Use parent PID (guaranteed alive and != current PID).
	ppid := os.Getppid()
	content := fmt.Sprintf("%d\n", ppid)
	if err := os.WriteFile(fakeLock, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	st := DetectConflictDaemon([]string{fakeLock})
	if !st.Detected || st.PID != ppid {
		t.Fatalf("expected live external daemon detection, got %+v", st)
	}

	// Verify file remained completely untouched.
	after, err := os.ReadFile(fakeLock)
	if err != nil || string(after) != content {
		t.Fatalf("conflict lock file modified or unreadable: err=%v content=%q", err, string(after))
	}
}

func TestInstanceIPCSameUserWakeAndCleanup(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "tuck-ipc-test.lock")
	lock, err := AcquireInstanceLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireInstanceLock: %v", err)
	}
	defer func() { _ = lock.Release() }()

	woke := make(chan struct{}, 1)
	ipc, err := StartInstanceIPC(lockPath, func() {
		select {
		case woke <- struct{}{}:
		default:
		}
	})
	if err != nil {
		t.Fatalf("StartInstanceIPC: %v", err)
	}
	sockPath := ipc.SocketPath()

	if err := NotifyRunningInstance(lockPath, 0); err != nil {
		t.Fatalf("NotifyRunningInstance: %v", err)
	}
	select {
	case <-woke:
	default:
		t.Fatalf("expected running instance IPC callback to fire on OPEN_MAIN")
	}

	if err := ipc.Close(); err != nil {
		t.Fatalf("ipc.Close: %v", err)
	}
	if _, err := os.Lstat(sockPath); !os.IsNotExist(err) {
		t.Fatalf("expected IPC socket to be cleaned up on Close, stat err=%v", err)
	}
}

func TestInstanceSocketPathIndependentOfTMPDIR(t *testing.T) {
	tmpA := t.TempDir()
	tmpB := t.TempDir()

	t.Setenv("TMPDIR", tmpA)
	defaultEmpty := InstanceSocketPath("")
	defaultExplicit := InstanceSocketPath(brand.LockFilePath)
	if defaultEmpty != defaultExplicit {
		t.Fatalf("expected empty lockPath and %q to match: %q vs %q", brand.LockFilePath, defaultEmpty, defaultExplicit)
	}

	expectedPrefix := fmt.Sprintf("/tmp/tuck-%d-", os.Getuid())
	if !strings.HasPrefix(defaultExplicit, expectedPrefix) || !strings.HasSuffix(defaultExplicit, ".sock") {
		t.Fatalf("expected fixed /tmp per-user socket path with prefix %q, got %q", expectedPrefix, defaultExplicit)
	}
	if len(defaultExplicit) >= 104 {
		t.Fatalf("socket path exceeds macOS sun_path limit (104): len=%d path=%q", len(defaultExplicit), defaultExplicit)
	}

	for _, envTmp := range []string{"", "/tmp", "/var/folders/aa/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbb/T/", tmpB} {
		t.Setenv("TMPDIR", envTmp)
		got := InstanceSocketPath(brand.LockFilePath)
		if got != defaultExplicit {
			t.Fatalf("TMPDIR=%q changed socket path: got %q, want %q", envTmp, got, defaultExplicit)
		}
	}

	// Custom lock paths stay isolated from the default lock and from each other,
	// remain short (< 104 bytes), and do not depend on TMPDIR.
	customA := filepath.Join(tmpA, "nested", "very-long-subdir-name-for-isolation-check", "custom-a.lock")
	customB := filepath.Join(tmpB, "custom-b.lock")
	t.Setenv("TMPDIR", tmpA)
	sockA1 := InstanceSocketPath(customA)
	sockB := InstanceSocketPath(customB)
	t.Setenv("TMPDIR", tmpB)
	sockA2 := InstanceSocketPath(customA)

	if sockA1 != sockA2 {
		t.Fatalf("custom lock socket path changed across TMPDIR: %q vs %q", sockA1, sockA2)
	}
	if sockA1 == defaultExplicit || sockB == defaultExplicit || sockA1 == sockB {
		t.Fatalf("expected distinct isolated sockets, got default=%q customA=%q customB=%q", defaultExplicit, sockA1, sockB)
	}
	if len(sockA1) >= 104 || len(sockB) >= 104 {
		t.Fatalf("custom socket path exceeds macOS sun_path limit: lenA=%d lenB=%d", len(sockA1), len(sockB))
	}
}

func TestInstanceIPCCrossTMPDIRWakeAndPermissions(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "tuck-cross-tmpdir.lock")
	lock, err := AcquireInstanceLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireInstanceLock: %v", err)
	}
	defer func() { _ = lock.Release() }()

	t.Setenv("TMPDIR", t.TempDir())
	woke := make(chan struct{}, 1)
	ipc, err := StartInstanceIPC(lockPath, func() {
		select {
		case woke <- struct{}{}:
		default:
		}
	})
	if err != nil {
		t.Fatalf("StartInstanceIPC: %v", err)
	}
	defer func() { _ = ipc.Close() }()

	sockPath := ipc.SocketPath()
	if filepath.Dir(sockPath) != "/tmp" {
		t.Fatalf("expected IPC socket in /tmp, got %q", sockPath)
	}
	fi, err := os.Lstat(sockPath)
	if err != nil {
		t.Fatalf("lstat socket %q: %v", sockPath, err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected socket mode 0600, got %04o", perm)
	}

	// Simulate duplicate launch from a different environment (e.g. Finder/Spotlight vs Terminal).
	t.Setenv("TMPDIR", t.TempDir())
	if err := NotifyRunningInstance(lockPath, 0); err != nil {
		t.Fatalf("NotifyRunningInstance across different TMPDIR failed: %v", err)
	}
	select {
	case <-woke:
	default:
		t.Fatalf("expected OPEN_MAIN callback to fire across different TMPDIR")
	}
}

func TestInstanceLockConcurrentReleaseIdempotent(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "concurrent-release.lock")
	lock, err := AcquireInstanceLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireInstanceLock: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = lock.Path()
			_ = lock.Release()
		}()
	}
	wg.Wait()

	// Lock must be cleanly released and re-acquirable.
	lock2, err := AcquireInstanceLock(lockPath)
	if err != nil {
		t.Fatalf("re-acquire after concurrent Release failed: %v", err)
	}
	_ = lock2.Release()
}

func TestInstanceIPCOversizePayloadAndPanickingCallback(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "tuck-ipc-hardening.lock")
	lock, err := AcquireInstanceLock(lockPath)
	if err != nil {
		t.Fatalf("AcquireInstanceLock: %v", err)
	}
	defer func() { _ = lock.Release() }()

	var calls atomic.Int32
	ipc, err := StartInstanceIPC(lockPath, func() {
		n := calls.Add(1)
		if n == 1 {
			panic("simulated onOpen panic")
		}
	})
	if err != nil {
		t.Fatalf("StartInstanceIPC: %v", err)
	}
	defer func() { _ = ipc.Close() }()

	// 1. Send an oversized 64 KiB junk payload without newline -> must not crash or hang server.
	conn, err := net.DialTimeout("unix", ipc.SocketPath(), time.Second)
	if err != nil {
		t.Fatalf("dial unix socket: %v", err)
	}
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	_, _ = conn.Write([]byte(strings.Repeat("A", 64*1024)))
	_ = conn.Close()

	// 2. First OPEN_MAIN panics inside callback -> server must recover and remain healthy.
	_ = NotifyRunningInstance(lockPath, time.Second)
	// 3. Second OPEN_MAIN succeeds normally!
	if err := NotifyRunningInstance(lockPath, time.Second); err != nil {
		t.Fatalf("second NotifyRunningInstance after panicking callback failed: %v", err)
	}
	if calls.Load() < 2 {
		t.Fatalf("expected >= 2 callback invocations across panic recovery, got %d", calls.Load())
	}

	// Idempotent concurrent Close must never panic.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = ipc.Close()
		}()
	}
	wg.Wait()
}
