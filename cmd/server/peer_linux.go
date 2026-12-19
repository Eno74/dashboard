package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

// peerUID is the uid owning the other end of conn when that end is an open TCP socket on this
// machine: the row of /proc/net/tcp whose local address is conn's remote address and whose remote
// address is conn's local one. While conn is open no other connection can have that pair, so the
// row is the peer's. A peer on another machine has no row.
//
// The row must be an established socket that a process still holds (inode not 0): the kernel
// reports uid 0 for a socket its process has already closed, so without that check any account
// could send a request, close at once and pass for root.
func peerUID(conn net.Conn) (uint32, bool) {
	remote, ok := procAddr(conn.RemoteAddr())
	if !ok {
		return 0, false
	}
	local, ok := procAddr(conn.LocalAddr())
	if !ok {
		return 0, false
	}
	f, err := os.Open("/proc/net/tcp")
	if err != nil {
		return 0, false
	}
	defer f.Close()
	// sl local_address rem_address st tx_queue rx_queue tr tm->when retrnsmt uid timeout inode ...
	rows := bufio.NewScanner(f)
	for rows.Scan() {
		fields := strings.Fields(rows.Text())
		if len(fields) < 10 || fields[1] != remote || fields[2] != local {
			continue
		}
		uid, err := strconv.ParseUint(fields[7], 10, 32)
		return uint32(uid), err == nil && fields[3] == tcpEstablished && fields[9] != "0"
	}
	return 0, false
}

// tcpEstablished is the st column of a connected socket (TCP_ESTABLISHED).
const tcpEstablished = "01"

// procAddr writes an IPv4 TCP address as /proc/net/tcp does: the address bytes read as a
// native-endian word, then the port, both in upper-case hex.
func procAddr(a net.Addr) (string, bool) {
	tcp, ok := a.(*net.TCPAddr)
	if !ok {
		return "", false
	}
	ip := tcp.IP.To4()
	if ip == nil {
		return "", false
	}
	return fmt.Sprintf("%08X:%04X", binary.NativeEndian.Uint32(ip), tcp.Port), true
}
