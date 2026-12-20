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

// peerUID finds the other end of conn among the TCP sockets of this machine: the row of
// /proc/net/tcp whose local address is conn's remote address and whose remote address is conn's
// local one. While conn is open no other connection can have that pair, so the row is the peer's.
// A peer on another machine has no row.
//
// The uid counts only for peerOpen: an established socket that a process still holds (inode not
// 0). The kernel reports uid 0 for a socket its process has already closed, so without that check
// any account could send a request, close at once and pass for root.
func peerUID(conn net.Conn) (uint32, peerState) {
	remote, ok := procAddr(conn.RemoteAddr())
	if !ok {
		return 0, peerElsewhere
	}
	local, ok := procAddr(conn.LocalAddr())
	if !ok {
		return 0, peerElsewhere
	}
	f, err := os.Open("/proc/net/tcp")
	if err != nil {
		return 0, peerElsewhere
	}
	defer f.Close()
	// sl local_address rem_address st tx_queue rx_queue tr tm->when retrnsmt uid timeout inode ...
	rows := bufio.NewScanner(f)
	for rows.Scan() {
		fields := strings.Fields(rows.Text())
		if len(fields) < 10 || fields[1] != remote || fields[2] != local {
			continue
		}
		if fields[3] != tcpEstablished || fields[9] == "0" {
			return 0, peerClosed
		}
		uid, err := strconv.ParseUint(fields[7], 10, 32)
		if err != nil {
			return 0, peerElsewhere
		}
		return uint32(uid), peerOpen
	}
	return 0, peerElsewhere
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
