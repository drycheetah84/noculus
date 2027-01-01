package calls

import (
	"net"

	"github.com/pion/stun/v4"
)

// stunServer also answers those who only ask for their own address. That
// shows from outside whether the port is open.
type stunServer struct{ net.PacketConn }

func (s *stunServer) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		n, from, err := s.PacketConn.ReadFrom(b)
		if err != nil || !stun.IsMessage(b[:n]) {
			return n, from, err
		}
		m := &stun.Message{Raw: append([]byte{}, b[:n]...)}
		if m.Decode() != nil || m.Type != stun.BindingRequest || m.Contains(stun.AttrUsername) {
			return n, from, nil
		}
		if a, ok := from.(*net.UDPAddr); ok {
			if r, err := stun.Build(m, stun.BindingSuccess, &stun.XORMappedAddress{IP: a.IP, Port: a.Port}, stun.Fingerprint); err == nil {
				_, _ = s.PacketConn.WriteTo(r.Raw, from)
			}
		}
	}
}
