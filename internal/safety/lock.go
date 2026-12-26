package safety

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"

	"macos-toolkit/internal/brand"
)

var (
	// ErrAlreadyRunning indicates another instance of this toolkit holds the lock.
	ErrAlreadyRunning = errors.New("another macos-toolkit instance is already running")
	// ErrForbiddenLockPath guards against accidentally touching the legacy lock.
	ErrForbiddenLockPath = errors.New("refusing to touch legacy helper lock file")
)

// InstanceLock manages an exclusive flock on this project's own lock path.
type InstanceLock struct {
	path string
	file *os.File
}

// AcquireInstanceLock acquires a non-blocking exclusive lock on path.
// It explicitly refuses to touch brand.LegacyHelperLockPath.
func AcquireInstanceLock(path string) (*InstanceLock, error) {
	if path == "" {
		path = brand.LockFilePath
	}
	if strings.TrimSpace(path) == brand.LegacyHelperLockPath {
		return nil, ErrForbiddenLockPath
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open lock file %s: %w", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrAlreadyRunning
		}
		return nil, fmt.Errorf("flock %s: %w", path, err)
	}
	_ = f.Truncate(0)
	_, _ = f.Seek(0, 0)
	_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
	_ = f.Sync()
	return &InstanceLock{path: path, file: f}, nil
}

// Path returns the acquired lock path.
func (l *InstanceLock) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// Release unlocks and closes the lock file without deleting unrelated files.
func (l *InstanceLock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	err := l.file.Close()
	l.file = nil
	return err
}

// LegacyHelperStatus describes a read-only probe of any legacy mouse helper.
type LegacyHelperStatus struct {
	Detected bool
	PID      int
	LockPath string
}

// DetectLegacyHelper performs a strictly READ-ONLY check of the legacy lock file.
// It never signals, modifies, or removes the legacy process or lock file.
func DetectLegacyHelper() LegacyHelperStatus {
	return detectLegacyHelperAt(brand.LegacyHelperLockPath)
}

func detectLegacyHelperAt(lockPath string) LegacyHelperStatus {
	st := LegacyHelperStatus{LockPath: lockPath}
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		return st
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 1 {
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
