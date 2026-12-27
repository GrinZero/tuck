//go:build darwin

package safety

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

func verifySameUserPeer(uc *net.UnixConn) error {
	raw, err := uc.SyscallConn()
	if err != nil {
		return err
	}
	var credErr error
	var peerUID uint32
	if err := raw.Control(func(fd uintptr) {
		cred, e := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		if e != nil {
			credErr = e
			return
		}
		peerUID = cred.Uid
	}); err != nil {
		return err
	}
	if credErr != nil {
		return credErr
	}
	if int(peerUID) != os.Getuid() {
		return fmt.Errorf("peer uid %d != local uid %d", peerUID, os.Getuid())
	}
	return nil
}
