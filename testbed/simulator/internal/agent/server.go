package agent

import (
	"fmt"
	"net"
	"sync"
)

// Server UDP 服务：按 (端口, community) 分发到虚拟设备。
// 一个端口可承载多台设备（community 路由）；每端口一个 goroutine。
// 本机/CI 侧运行，不对真实设备产生任何流量（round12 2.3 隔离纪律）。
type Server struct {
	mu     sync.Mutex
	byKey  map[string]*Device // key = fmt.Sprintf("%d/%s", port, community)
	conns  map[int]*net.UDPConn
	ports  []int
	closed bool
}

// Register 登记设备（须在建连前完成）。
func (s *Server) Register(d *Device) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byKey == nil {
		s.byKey = map[string]*Device{}
	}
	key := fmt.Sprintf("%d/%s", d.Personality.Port, d.Personality.Community)
	if _, dup := s.byKey[key]; dup {
		panic(fmt.Sprintf("agent: duplicate (port,community): %s", key))
	}
	s.byKey[key] = d
}

// Listen 绑定全部已登记端口。
func (s *Server) Listen() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conns = map[int]*net.UDPConn{}
	portSet := map[int]bool{}
	for _, d := range s.byKey {
		portSet[d.Personality.Port] = true
	}
	for port := range portSet {
		addr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
		conn, err := net.ListenUDP("udp", addr)
		if err != nil {
			s.closeLocked()
			return fmt.Errorf("agent: listen udp %d: %w", port, err)
		}
		s.conns[port] = conn
		s.ports = append(s.ports, port)
	}
	sortInts(s.ports)
	return nil
}

func sortInts(a []int) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// Serve 阻塞读循环（每端口一个 goroutine，由 Start 封装）。
func (s *Server) Start() error {
	if err := s.Listen(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for port, conn := range s.conns {
		go s.readLoop(port, conn)
	}
	return nil
}

func (s *Server) readLoop(port int, conn *net.UDPConn) {
	buf := make([]byte, 65536)
	for {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return
			}
			continue
		}
		resp, dev := s.dispatch(port, buf[:n])
		if resp == nil {
			continue
		}
		_, werr := conn.WriteToUDP(resp, from)
		if werr != nil {
			_ = dev // 写失败仅丢包，不影响引擎状态
		}
	}
}

// dispatch 按 (port, community) 找设备并处理；community 不符 → nil（静默丢弃）。
func (s *Server) dispatch(port int, pkt []byte) ([]byte, *Device) {
	req, err := decodeCommunityOnly(pkt)
	if err != nil {
		return nil, nil
	}
	s.mu.Lock()
	d := s.byKey[fmt.Sprintf("%d/%s", port, req)]
	s.mu.Unlock()
	if d == nil {
		return nil, nil
	}
	resp, err := d.Handle(pkt)
	if err != nil {
		return nil, d
	}
	return resp, d
}

// decodeCommunityOnly 只解到 community（分派不需要完整 PDU 校验；完整校验在 Device.Handle）。
func decodeCommunityOnly(pkt []byte) (string, error) {
	r := &simpleTLV{b: pkt}
	tag, body, err := r.next()
	if err != nil || tag != 0x30 {
		return "", fmt.Errorf("bad outer")
	}
	r2 := &simpleTLV{b: body}
	if _, _, err := r2.next(); err != nil { // version
		return "", err
	}
	commTag, commBody, err := r2.next()
	if err != nil || commTag != 0x04 {
		return "", fmt.Errorf("bad community")
	}
	return string(commBody), nil
}

type simpleTLV struct {
	b []byte
	i int
}

func (r *simpleTLV) next() (byte, []byte, error) {
	if r.i+2 > len(r.b) {
		return 0, nil, fmt.Errorf("truncated")
	}
	tag := r.b[r.i]
	r.i++
	l := int(r.b[r.i])
	r.i++
	if l >= 0x80 {
		n := l & 0x7F
		if n == 0 || n > 4 || r.i+n > len(r.b) {
			return 0, nil, fmt.Errorf("bad length")
		}
		l = 0
		for k := 0; k < n; k++ {
			l = l<<8 | int(r.b[r.i+k])
		}
		r.i += n
	}
	if r.i+l > len(r.b) {
		return 0, nil, fmt.Errorf("truncated body")
	}
	out := r.b[r.i : r.i+l]
	r.i += l
	return tag, out, nil
}

// Close 关闭全部监听。
func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.closeLocked()
}

func (s *Server) closeLocked() {
	for _, c := range s.conns {
		_ = c.Close()
	}
	s.conns = nil
}

// Addr 返回端口监听地址（127.0.0.1）。
func Addr(port int) string { return fmt.Sprintf("127.0.0.1:%d", port) }
