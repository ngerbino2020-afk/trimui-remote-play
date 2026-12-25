package main

import (
	"context"
	"github.com/coder/websocket"
	"net"
	"net/netip"
	"time"
)

// Inject transports per attempt. Offline fixtures implement these interfaces
// entirely in memory, without opening even a loopback socket.
type service interface {
	Read(context.Context) (websocket.MessageType, []byte, error)
	Write(context.Context, websocket.MessageType, []byte) error
	CloseNow() error
}
type datagrams interface {
	WriteToUDPAddrPort([]byte, netip.AddrPort) (int, error)
	ReadFromUDPAddrPort([]byte) (int, netip.AddrPort, error)
	SetReadDeadline(time.Time) error
	Close() error
}
type sessionSocket interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	SetReadDeadline(time.Time) error
	SetReadBuffer(int) error
	Close() error
}
type network struct {
	service func(context.Context) (service, error)
	listen  func(bool) (datagrams, error)
	dial    func(netip.AddrPort) (sessionSocket, error)
	local   func(netip.Addr) bool
}

func stockNetwork() network {
	return network{openService, openLAN, func(to netip.AddrPort) (sessionSocket, error) {
		return net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(to))
	}, onLink}
}
func neighbor(local netip.Prefix, peer netip.Addr) bool {
	if !lanIP(peer) || !local.IsValid() || !local.Addr().Is4() || !local.Addr().IsPrivate() ||
		local.Addr() == peer || !local.Contains(peer) || local.Bits() < 8 {
		return false
	}
	if local.Bits() >= 31 {
		return true
	}
	return local.Masked().Addr() != peer && local.Contains(peer.Next())
}
func onLink(peer netip.Addr) bool {
	if !lanIP(peer) {
		return false
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, nic := range interfaces {
		if nic.Flags&(net.FlagUp|net.FlagBroadcast) != (net.FlagUp|net.FlagBroadcast) || nic.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addrs, e := nic.Addrs()
		if e != nil {
			continue
		}
		for _, a := range addrs {
			if prefix, e := netip.ParsePrefix(a.String()); e == nil && neighbor(prefix, peer) {
				return true
			}
		}
	}
	return false
}
