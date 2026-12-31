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
	w.mu.Lock()
	w.wakeFn = wake
	w.mu.Unlock()
	defer func() {
		wakeMu.Lock()
		kqOpen = false
		wakeMu.Unlock()
		w.mu.Lock()
		w.wakeFn = nil
		w.mu.Unlock()
	}()

	// If Stop() was called before wakeFn was installed, exit immediately.
	select {
	case <-w.stopCh:
		return
	default:
	}

	dirPath := filepath.Dir(w.path)
	dirFD, err := syscall.Open(dirPath, syscall.O_EVTONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		w.watchLoopPoll()
		return
	}
	defer syscall.Close(dirFD)

	dirEv := []syscall.Kevent_t{{
		Ident:  uint64(dirFD),
		Filter: syscall.EVFILT_VNODE,
		Flags:  syscall.EV_ADD | syscall.EV_CLEAR,
		Fflags: syscall.NOTE_WRITE | syscall.NOTE_EXTEND | syscall.NOTE_RENAME | syscall.NOTE_LINK | syscall.NOTE_ATTRIB,
	}}
	if _, err := syscall.Kevent(kq, dirEv, nil, nil); err != nil {
		w.watchLoopPoll()
		return
	}

	fileFD := -1
	var fileIno uint64
	rearmFile := func() {
		var st syscall.Stat_t
		if err := syscall.Stat(w.path, &st); err != nil {
			if fileFD >= 0 {
				_ = syscall.Close(fileFD)
				fileFD = -1
				fileIno = 0
			}
			return
		}
		if fileFD >= 0 && fileIno == st.Ino {
			return
		}
		if fileFD >= 0 {
			_ = syscall.Close(fileFD)
			fileFD = -1
			fileIno = 0
		}
		fd, openErr := syscall.Open(w.path, syscall.O_EVTONLY|syscall.O_CLOEXEC, 0)
		if openErr != nil {
			return
		}
		ev := []syscall.Kevent_t{{
			Ident:  uint64(fd),
			Filter: syscall.EVFILT_VNODE,
			Flags:  syscall.EV_ADD | syscall.EV_CLEAR,
			Fflags: syscall.NOTE_WRITE | syscall.NOTE_EXTEND | syscall.NOTE_ATTRIB | syscall.NOTE_RENAME | syscall.NOTE_DELETE,
		}}
		if _, regErr := syscall.Kevent(kq, ev, nil, nil); regErr != nil {
			_ = syscall.Close(fd)
			return
		}
		fileFD = fd
		fileIno = st.Ino
	}
	defer func() {
		if fileFD >= 0 {
			_ = syscall.Close(fileFD)
		}
	}()

	rearmFile()
	// Catch any edit that raced between NewWatcher and kqueue registration.
	w.checkOnce(false)

	events := make([]syscall.Kevent_t, 8)
	for {
		n, err := syscall.Kevent(kq, nil, events, nil)
		if err != nil {
			if err == syscall.EINTR {
				continue
			}
			return
		}
		fileEvent := false
		for i := 0; i < n; i++ {
			ev := events[i]
			if ev.Filter == syscall.EVFILT_USER && ev.Ident == kqStopIdent {
				return
			}
			if fileFD >= 0 && ev.Ident == uint64(fileFD) {
				fileEvent = true
			}
		}
		select {
		case <-w.stopCh:
			return
		default:
		}
		// Tiny coalesce so temp-file write + atomic rename + host MarkSaved settle in one check.
		select {
		case <-w.stopCh:
			return
		case <-time.After(2 * time.Millisecond):
		}
		prevIno := fileIno
		rearmFile()
		force := fileEvent || (fileIno != 0 && fileIno != prevIno)
		w.checkOnce(force)
	}
}
