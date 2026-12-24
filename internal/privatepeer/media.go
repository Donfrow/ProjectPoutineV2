package privatepeer

import (
	"net"
	"net/netip"
	"strconv"
	"strings"
)

func mediaSocket(ip net.IP) (*net.UDPConn, error) {
	for range 32 {
		s, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
		if err != nil {
			return nil, err
		}
		if s.LocalAddr().(*net.UDPAddr).Port%2 == 0 {
			return s, nil
		}
		s.Close()
	}
	return nil, errProtocol
}

// Pin media to the signaling host and one bidirectional PCMU stream.
func parseMedia(body string, peer netip.Addr) (netip.AddrPort, bool) {
	var port uint64
	var connection bool
	invalid := netip.AddrPort{}
	if !strings.HasPrefix(body, "v=0\r\n") {
		return invalid, false
	}
	for _, raw := range strings.Split(body, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, "c="):
			if line != "c=IN IP4 "+peer.String() {
				return invalid, false
			}
			connection = true
		case strings.HasPrefix(line, "m="):
			f := strings.Fields(line)
			if port != 0 || len(f) != 4 || f[0] != "m=audio" || f[2] != "RTP/AVP" || f[3] != "0" {
				return invalid, false
			}
			n, err := strconv.ParseUint(f[1], 10, 16)
			if err != nil || n < 1024 || n == 5060 || n%2 != 0 {
				return invalid, false
			}
			port = n
		case strings.HasPrefix(line, "a=rtpmap:"):
			if !strings.EqualFold(line, "a=rtpmap:0 PCMU/8000") && !strings.EqualFold(line, "a=rtpmap:0 PCMU/8000/1") {
				return invalid, false
			}
		case line == "a=inactive", line == "a=sendonly", line == "a=recvonly", strings.HasPrefix(line, "a=ice-"), strings.HasPrefix(line, "a=candidate:"), strings.HasPrefix(line, "a=crypto:"):
			return invalid, false
		}
	}
	if !connection || port == 0 {
		return invalid, false
	}
	return netip.AddrPortFrom(peer, uint16(port)), true
}

func (c *Call) relay(in, out *net.UDPConn, source, destination netip.AddrPort) {
	// RTP v2, fixed header, PT 0, 10..60 ms of 8 kHz PCMU. Never forward
	// other protocols, telephone events, RTCP, header extensions or padding.
	var pkt [12 + 480 + 1]byte
	for {
		n, from, err := in.ReadFromUDPAddrPort(pkt[:])
		if err != nil {
			c.stop(true)
			return
		}
		if from != source || n < 12+80 || n == len(pkt) || pkt[0] != 0x80 || pkt[1]&0x7f != 0 {
			continue
		}
		if _, err = out.WriteToUDPAddrPort(pkt[:n], destination); err != nil {
			c.stop(true)
			return
		}
	}
}
