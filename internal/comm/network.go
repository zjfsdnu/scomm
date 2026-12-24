package comm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

type NetworkConfig struct {
	Mode, Local, Remote, Family string
	Reconnect, Broadcast        bool
	Group, Interface            string
	Filter, Addresses           string
}

func (c NetworkConfig) filter() (func(net.IP) bool, error) {
	if c.Filter == "" || c.Filter == "关闭" {
		return func(net.IP) bool { return true }, nil
	}
	var entries []netip.Prefix
	for _, v := range strings.FieldsFunc(c.Addresses, func(r rune) bool { return strings.ContainsRune(",; \r\n\t", r) }) {
		prefix, err := netip.ParsePrefix(v)
		if err != nil {
			addr, err := netip.ParseAddr(v)
			if err != nil {
				return nil, fmt.Errorf("无效的 IP 或 CIDR: %s", v)
			}
			addr = addr.Unmap()
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		entries = append(entries, prefix)
	}
	return func(ip net.IP) bool {
		addr, _ := netip.AddrFromSlice(ip)
		for _, p := range entries {
			if p.Contains(addr.Unmap()) {
				return c.Filter == "白名单"
			}
		}
		return c.Filter != "白名单"
	}, nil
}

func OpenNetwork(ctx context.Context, config NetworkConfig, framing Framing, emit func(Event), raw func(Target, []byte)) *Session {
	return start(ctx, Network, config.Mode, framing, emit, raw, func(s *Session) error {
		switch config.Mode {
		case "TCP Client":
			return s.dial(config)
		case "TCP Server":
			return s.listen(config)
		case "UDP":
			return s.packet(config)
		default:
			return errors.New("未知网络模式")
		}
	})
}

func family(protocol, selected string) string {
	if selected == "IPv4" {
		return protocol + "4"
	}
	if selected == "IPv6" {
		return protocol + "6"
	}
	return protocol
}

func (s *Session) dial(c NetworkConfig) error {
	network := family("tcp", c.Family)
	dialer := net.Dialer{Timeout: 5 * time.Second}
	if c.Local != "" {
		local, err := net.ResolveTCPAddr(network, c.Local)
		if err != nil {
			return err
		}
		dialer.LocalAddr = local
	}
	if _, _, err := net.SplitHostPort(c.Remote); err != nil {
		return err
	}
	backoff := time.Second
	for s.ctx.Err() == nil {
		conn, err := dialer.DialContext(s.ctx, network, c.Remote)
		if err == nil {
			p, ok := s.add(conn.RemoteAddr().String(), conn)
			if !ok {
				return s.ctx.Err()
			}
			s.setState("已连接", conn.LocalAddr().String())
			backoff = time.Second
			err = s.read(p)
		}
		if s.ctx.Err() != nil {
			return s.ctx.Err()
		}
		if !c.Reconnect {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		s.setState("等待重连", "")
		s.event(Target{Channel: Network}, "INFO", "", nil, fmt.Sprintf("%s · %s 后重连", err, backoff))
		timer := time.NewTimer(backoff)
		select {
		case <-s.ctx.Done():
			timer.Stop()
			return s.ctx.Err()
		case <-timer.C:
			backoff = min(8*time.Second, 2*backoff)
		}
	}
	return s.ctx.Err()
}

func (s *Session) listen(c NetworkConfig) error {
	admit, err := c.filter()
	if err != nil {
		return err
	}
	var lc net.ListenConfig
	listener, err := lc.Listen(s.ctx, family("tcp", c.Family), c.Local)
	if err != nil {
		return err
	}
	defer listener.Close()
	s.mu.Lock()
	s.listener = listener
	s.mu.Unlock()
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	s.setState("监听中", listener.Addr().String())
	for {
		conn, err := listener.Accept()
		if err != nil {
			return err
		}
		addr := conn.RemoteAddr().(*net.TCPAddr)
		s.mu.Lock()
		full := len(s.peers) >= 128
		s.mu.Unlock()
		if full || !admit(addr.IP) {
			_ = conn.Close()
			s.event(Target{Channel: Network, Peer: addr.String()}, "INFO", "", nil, "已拒绝客户端")
			continue
		}
		p, ok := s.add(addr.String(), conn)
		if !ok {
			return s.ctx.Err()
		}
		s.event(Target{Network, p.label, p.id}, "INFO", "", nil, "客户端接入")
		s.children.Go(func() {
			if err := s.read(p); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) && s.ctx.Err() == nil {
				s.event(Target{Network, p.label, p.id}, "ERR", "", nil, err.Error())
			}
		})
	}
}

func (s *Session) packet(c NetworkConfig) error {
	network := family("udp", c.Family)
	var group net.IP
	if c.Group != "" {
		group = net.ParseIP(c.Group)
		if group == nil || !group.IsMulticast() {
			return errors.New("请输入有效的组播地址")
		}
		if network == "udp" {
			if group.To4() != nil {
				network = "udp4"
			} else {
				network = "udp6"
			}
		}
	}
	var iface *net.Interface
	if c.Interface != "" {
		var err error
		iface, err = net.InterfaceByName(c.Interface)
		if err != nil {
			return err
		}
	}
	local, err := net.ResolveUDPAddr(network, c.Local)
	if err != nil {
		return err
	}
	conn, err := net.ListenUDP(network, local)
	if err != nil {
		return err
	}
	defer conn.Close()
	if c.Broadcast {
		if network == "udp6" {
			return errors.New("广播仅支持 IPv4")
		}
		if err := setBroadcast(conn); err != nil {
			return err
		}
	}
	if group != nil || iface != nil {
		p := ipv4.NewPacketConn(conn)
		q := ipv6.NewPacketConn(conn)
		isV6 := network == "udp6" || (local.IP.To4() == nil && local.IP.To16() != nil)
		if group != nil {
			addr := &net.UDPAddr{IP: group}
			if isV6 {
				err = q.JoinGroup(iface, addr)
			} else {
				err = p.JoinGroup(iface, addr)
			}
			if err != nil {
				return err
			}
		}
		if iface != nil {
			if isV6 {
				err = q.SetMulticastInterface(iface)
			} else {
				err = p.SetMulticastInterface(iface)
			}
			if err != nil {
				return err
			}
		}
	}
	s.mu.Lock()
	id := destinationSequence.Add(1)
	s.udp, s.udpID, s.family = conn, id, network
	s.mu.Unlock()
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	s.setState("已打开", conn.LocalAddr().String())
	buf := make([]byte, 65536)
	for {
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			return err
		}
		target := Target{Network, addr.String(), id}
		if s.raw != nil {
			s.raw(target, buf[:n])
		}
		s.event(target, "RX", "", buf[:n], "")
	}
}

func resolveUDP(ctx context.Context, endpoint, family string) (netip.AddrPort, error) {
	host, port, err := net.SplitHostPort(endpoint)
	if err != nil {
		return netip.AddrPort{}, err
	}
	value, err := strconv.ParseUint(port, 10, 16)
	if err != nil || value == 0 || host == "" {
		return netip.AddrPort{}, errors.New("请输入有效的 UDP 目标地址和端口")
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		protocol := "ip"
		if family == "udp4" || family == "udp6" {
			protocol += family[len(family)-1:]
		}
		addresses, err := net.DefaultResolver.LookupNetIP(ctx, protocol, host)
		if err != nil {
			return netip.AddrPort{}, err
		}
		if len(addresses) == 0 {
			return netip.AddrPort{}, errors.New("UDP 目标域名没有匹配的地址")
		}
		ip = addresses[0]
	}
	ip = ip.Unmap()
	if (family == "udp4" && !ip.Is4()) || (family == "udp6" && !ip.Is6()) {
		return netip.AddrPort{}, errors.New("UDP 目标地址与监听地址族不一致")
	}
	return netip.AddrPortFrom(ip, uint16(value)), nil
}
