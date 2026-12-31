//go:build darwin

package config

import (
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

const kqStopIdent uint64 = 1

func (w *Watcher) watchLoop() {
	kq, err := syscall.Kqueue()
	if err != nil {
		w.watchLoopPoll()
		return
	}
	defer syscall.Close(kq)

	// Register EVFILT_USER so Stop() wakes blocking kevent() immediately with zero polling.
	initUser := []syscall.Kevent_t{{
		Ident:  kqStopIdent,
		Filter: syscall.EVFILT_USER,
		Flags:  syscall.EV_ADD | syscall.EV_CLEAR,
	}}
	if _, err := syscall.Kevent(kq, initUser, nil, nil); err != nil {
		w.watchLoopPoll()
		return
	}

	var wakeMu sync.Mutex
	kqOpen := true
	wake := func() {
		wakeMu.Lock()
		defer wakeMu.Unlock()
		if !kqOpen {
			return
		}
		trig := []syscall.Kevent_t{{
			Ident:  kqStopIdent,
			Filter: syscall.EVFILT_USER,
			Fflags: syscall.NOTE_TRIGGER,
		}}
		_, _ = syscall.Kevent(kq, trig, nil, nil)
	}
	w.wakeMu.Lock()
	w.wakeFn = wake
	w.wakeMu.Unlock()
	defer func() {
		wakeMu.Lock()
		kqOpen = false
		wakeMu.Unlock()
		w.wakeMu.Lock()
		w.wakeFn = nil
		w.wakeMu.Unlock()
	}()

	// If Stop() was called before wakeFn was installed, exit immediately.
	select {
	case <-w.stopCh:
		return
	default:
	}

	dirPath := filepath.Dir(w.path)
	dirFD := -1
	var dirIno uint64
	ancestorFD := -1
	var ancestorIno uint64
	fileFD := -1
	var fileIno uint64

	closeFD := func(fd *int, ino *uint64) {
		if *fd >= 0 {
			_ = syscall.Close(*fd)
			*fd = -1
			*ino = 0
		}
	}
	defer func() {
		closeFD(&fileFD, &fileIno)
		closeFD(&dirFD, &dirIno)
		closeFD(&ancestorFD, &ancestorIno)
	}()

	// Watch the nearest existing ancestor directory when dirPath is deleted/missing so
	// directory recreation triggers immediate re-attachment with zero idle polling.
	rearmAncestor := func() {
		if dirFD >= 0 {
			closeFD(&ancestorFD, &ancestorIno)
			return
		}
		cur := filepath.Dir(dirPath)
		for {
			var st syscall.Stat_t
			if err := syscall.Stat(cur, &st); err == nil {
				if ancestorFD >= 0 && ancestorIno == st.Ino {
					return
				}
				closeFD(&ancestorFD, &ancestorIno)
				fd, openErr := syscall.Open(cur, syscall.O_EVTONLY|syscall.O_CLOEXEC, 0)
				if openErr != nil {
					return
				}
				ev := []syscall.Kevent_t{{
					Ident:  uint64(fd),
					Filter: syscall.EVFILT_VNODE,
					Flags:  syscall.EV_ADD | syscall.EV_CLEAR,
					Fflags: syscall.NOTE_WRITE | syscall.NOTE_EXTEND | syscall.NOTE_RENAME | syscall.NOTE_LINK | syscall.NOTE_DELETE | syscall.NOTE_REVOKE,
				}}
				if _, regErr := syscall.Kevent(kq, ev, nil, nil); regErr != nil {
					_ = syscall.Close(fd)
					return
				}
				ancestorFD = fd
				ancestorIno = st.Ino
				return
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				closeFD(&ancestorFD, &ancestorIno)
				return
			}
			cur = parent
		}
	}

	rearmDir := func() bool {
		var st syscall.Stat_t
		if err := syscall.Stat(dirPath, &st); err != nil {
			closeFD(&dirFD, &dirIno)
			closeFD(&fileFD, &fileIno)
			rearmAncestor()
			return false
		}
		if dirFD >= 0 && dirIno == st.Ino {
			closeFD(&ancestorFD, &ancestorIno)
			return true
		}
		closeFD(&dirFD, &dirIno)
		closeFD(&fileFD, &fileIno)
		fd, openErr := syscall.Open(dirPath, syscall.O_EVTONLY|syscall.O_CLOEXEC, 0)
		if openErr != nil {
			rearmAncestor()
			return false
		}
		ev := []syscall.Kevent_t{{
			Ident:  uint64(fd),
			Filter: syscall.EVFILT_VNODE,
			Flags:  syscall.EV_ADD | syscall.EV_CLEAR,
			Fflags: syscall.NOTE_WRITE | syscall.NOTE_EXTEND | syscall.NOTE_RENAME | syscall.NOTE_LINK | syscall.NOTE_ATTRIB | syscall.NOTE_DELETE | syscall.NOTE_REVOKE,
		}}
		if _, regErr := syscall.Kevent(kq, ev, nil, nil); regErr != nil {
			_ = syscall.Close(fd)
			rearmAncestor()
			return false
		}
		dirFD = fd
		dirIno = st.Ino
		closeFD(&ancestorFD, &ancestorIno)
		return true
	}

	rearmFile := func() {
		var st syscall.Stat_t
		if err := syscall.Stat(w.path, &st); err != nil {
			closeFD(&fileFD, &fileIno)
			return
		}
		if fileFD >= 0 && fileIno == st.Ino {
			return
		}
		closeFD(&fileFD, &fileIno)
		fd, openErr := syscall.Open(w.path, syscall.O_EVTONLY|syscall.O_CLOEXEC, 0)
		if openErr != nil {
			return
		}
		ev := []syscall.Kevent_t{{
			Ident:  uint64(fd),
			Filter: syscall.EVFILT_VNODE,
			Flags:  syscall.EV_ADD | syscall.EV_CLEAR,
			Fflags: syscall.NOTE_WRITE | syscall.NOTE_EXTEND | syscall.NOTE_ATTRIB | syscall.NOTE_RENAME | syscall.NOTE_DELETE | syscall.NOTE_REVOKE,
		}}
		if _, regErr := syscall.Kevent(kq, ev, nil, nil); regErr != nil {
			_ = syscall.Close(fd)
			return
		}
		fileFD = fd
		fileIno = st.Ino
	}

	if !rearmDir() && ancestorFD < 0 {
		w.watchLoopPoll()
		return
	}
	rearmFile()
	// Catch any edit that raced between NewWatcher and kqueue registration.
	w.checkOnce(false)

	events := make([]syscall.Kevent_t, 8)
	missingTimeout := syscall.NsecToTimespec(int64(50 * time.Millisecond))
	for {
		var ts *syscall.Timespec
		// Block indefinitely (0 wakeups/sec) whenever dirPath exists; use short safety timeout
		// ONLY while dirPath itself is deleted/missing (e.g. multi-level ancestor creation).
		if dirFD < 0 {
			ts = &missingTimeout
		}
		n, err := syscall.Kevent(kq, nil, events, ts)
		if err != nil {
			if err == syscall.EINTR {
				continue
			}
			return
		}
		fileEvent := false
		dirInvalidated := false
		for i := 0; i < n; i++ {
			ev := events[i]
			if ev.Filter == syscall.EVFILT_USER && ev.Ident == kqStopIdent {
				return
			}
			if fileFD >= 0 && ev.Ident == uint64(fileFD) {
				fileEvent = true
			}
			if dirFD >= 0 && ev.Ident == uint64(dirFD) &&
				(ev.Fflags&(syscall.NOTE_DELETE|syscall.NOTE_RENAME|syscall.NOTE_REVOKE)) != 0 {
				dirInvalidated = true
			}
		}
		select {
		case <-w.stopCh:
			return
		default:
		}
		if n > 0 {
			// Tiny coalesce so temp-file write + atomic rename + host MarkSaved settle in one check.
			select {
			case <-w.stopCh:
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
		prevDirIno := dirIno
		prevFileIno := fileIno
		if dirInvalidated {
			closeFD(&dirFD, &dirIno)
			closeFD(&fileFD, &fileIno)
		}
		rearmDir()
		rearmFile()
		force := n > 0 || fileEvent || dirInvalidated || (dirIno != 0 && dirIno != prevDirIno) || (fileIno != 0 && fileIno != prevFileIno)
		w.checkOnce(force)
	}
}
