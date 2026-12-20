//go:build !linux

package main

import "net"

// peerUID is known only on Linux (peer_linux.go), where the server runs: elsewhere every
// connection is refused.
func peerUID(net.Conn) (uint32, peerState) { return 0, peerElsewhere }
