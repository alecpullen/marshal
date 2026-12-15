//go:build linux

package bridge

import (
	"fmt"
	"net"
	"syscall"
)

// peerCredsSupported says SO_PEERCRED answers here, which is what lets
// the local profile serve at all (decision 7).
const peerCredsSupported = true

// peerPIDSupported says the kernel reports the peer's process ID here, which is
// what a socket-served agent's reattach is checked against (fast restart, R1).
// Where it is false the socket transport falls back to pipes.
const peerPIDSupported = true

// peerUID is the user ID of the process on the other end of conn, a unix
// socket connection. SO_PEERCRED is recorded by the kernel when the
// connection is established, so the answer is the kernel's, not the
// peer's claim.
//
// The descriptor is reached through SyscallConn and its Control, never
// through File: File would duplicate the descriptor, and a dup is not
// what the credentials were recorded against.
func peerUID(conn net.Conn) (int, error) {
	cred, err := peerCredential(conn)
	if err != nil {
		return 0, err
	}
	return int(cred.Uid), nil
}

// peerPID is the process ID on the other end of conn, read from the same
// SO_PEERCRED record peerUID uses. A daemon reattaching to an agent compares
// it with the process ID in its record before it trusts the connection (fast
// restart, R1): a stale socket another process bound in the meantime names a
// different PID.
func peerPID(conn net.Conn) (int, error) {
	cred, err := peerCredential(conn)
	if err != nil {
		return 0, err
	}
	return int(cred.Pid), nil
}

// peerCredential reads the kernel's SO_PEERCRED record for conn.
func peerCredential(conn net.Conn) (*syscall.Ucred, error) {
	sc, ok := conn.(syscall.Conn)
	if !ok {
		return nil, fmt.Errorf("bridge: %T has no syscall descriptor", conn)
	}
	raw, err := sc.SyscallConn()
	if err != nil {
		return nil, fmt.Errorf("bridge: peer credentials: %w", err)
	}
	var cred *syscall.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		got, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		if err != nil {
			credErr = err
			return
		}
		cred = got
	}); err != nil {
		return nil, fmt.Errorf("bridge: peer credentials: %w", err)
	}
	if credErr != nil {
		return nil, fmt.Errorf("bridge: peer credentials: %w", credErr)
	}
	return cred, nil
}
