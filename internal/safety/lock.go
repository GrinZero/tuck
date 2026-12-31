package safety

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/pocketlake/tuck/internal/brand"
)

var (
	// ErrAlreadyRunning indicates another Tuck instance already holds the lock.
	ErrAlreadyRunning = errors.New("another tuck instance is already running")
	// ErrForbiddenLockPath guards against acquiring an external daemon's lock file.
	ErrForbiddenLockPath = errors.New("refusing to touch external conflict lock file")
)

// InstanceLock manages an exclusive flock on this project's own lock path.
type InstanceLock struct {
	mu   sync.Mutex
	path string
	file *os.File
}

// ConflictLockPathsFromEnv parses comma-separated external lock paths from
// TUCK_CONFLICT_LOCKS for read-only conflict avoidance.
func ConflictLockPathsFromEnv() []string {
	raw := strings.TrimSpace(os.Getenv(brand.ConflictLocksEnv))
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		clean := strings.TrimSpace(p)
		if clean == "" {
			continue
		}
		clean = filepath.Clean(clean)
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

// AcquireInstanceLock acquires a non-blocking exclusive lock on path.
// It refuses to open any path listed in conflictLocks.
func AcquireInstanceLock(path string, conflictLocks ...string) (*InstanceLock, error) {
	if strings.TrimSpace(path) == "" {
		path = brand.LockFilePath
	}
	cleanTarget := filepath.Clean(strings.TrimSpace(path))
	for _, forbidden := range conflictLocks {
		if strings.TrimSpace(forbidden) == "" {
			continue
		}
		if cleanTarget == filepath.Clean(strings.TrimSpace(forbidden)) {
			return nil, ErrForbiddenLockPath
		}
	}

	f, err := os.OpenFile(cleanTarget, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open lock file %s: %w", cleanTarget, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrAlreadyRunning
		}
		return nil, fmt.Errorf("flock %s: %w", cleanTarget, err)
	}
	_ = f.Truncate(0)
	_, _ = f.Seek(0, 0)
	_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
	_ = f.Sync()
	return &InstanceLock{path: cleanTarget, file: f}, nil
}

// Path returns the acquired lock path.
func (l *InstanceLock) Path() string {
	if l == nil {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.path
}

// Release unlocks and closes the lock file without deleting unrelated files.
// Safe to call concurrently or multiple times.
func (l *InstanceLock) Release() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	f := l.file
	l.file = nil
	l.mu.Unlock()
	if f == nil {
		return nil
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return f.Close()
}

// ConflictDaemonStatus describes a strictly READ-ONLY probe of external input daemons.
type ConflictDaemonStatus struct {
	Detected bool
	PID      int
	LockPath string
}

// DetectConflictDaemon performs a strictly READ-ONLY check across lockPaths.
// It never signals, modifies, or removes any external process or lock file.
func DetectConflictDaemon(lockPaths []string) ConflictDaemonStatus {
	for _, p := range lockPaths {
		clean := strings.TrimSpace(p)
		if clean == "" {
			continue
		}
		if st := detectConflictAt(clean); st.Detected {
			return st
		}
	}
	return ConflictDaemonStatus{}
}

func detectConflictAt(lockPath string) ConflictDaemonStatus {
	st := ConflictDaemonStatus{LockPath: lockPath}
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		return st
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 1 || pid == os.Getpid() {
		return st
	}
	st.PID = pid
	// Signal 0 only checks process existence without delivering any signal.
	err = syscall.Kill(pid, 0)
	if err == nil || errors.Is(err, syscall.EPERM) {
		st.Detected = true
	}
	return st
}
