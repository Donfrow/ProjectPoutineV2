package protecteddigits

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/textproto"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

type nativeSwitch struct {
	t          *testing.T
	conn       net.Conn
	reader     *bufio.Reader
	call, core string
	rtp        *net.UDPConn
	peer       *net.UDPAddr
	logs       bytes.Buffer
}

func (s *nativeSwitch) check(err error) {
	s.t.Helper()
	if err != nil {
		s.t.Fatal(err)
	}
}
func (s *nativeSwitch) send(cmd string) { _, err := io.WriteString(s.conn, cmd+"\n\n"); s.check(err) }
func (s *nativeSwitch) next() (textproto.MIMEHeader, []byte) {
	h, e := textproto.NewReader(s.reader).ReadMIMEHeader()
	s.check(e)
	n, _ := strconv.Atoi(h.Get("Content-Length"))
	if n < 0 || n > 131072 {
		s.t.Fatal("unexpected frame")
	}
	b := make([]byte, n)
	_, e = io.ReadFull(s.reader, b)
	s.check(e)
	if bytes.Contains(b, []byte(marker)) || bytes.Contains(b, []byte("DTMF-Digit")) {
		s.t.Fatal("unexpected sensitive data in event")
	}
	return h, b
}
func (s *nativeSwitch) event(kind string) map[string]string {
	for {
		h, b := s.next()
		if strings.HasPrefix(h.Get("Reply-Text"), "-ERR") {
			s.t.Fatal("command rejected")
		}
		if h.Get("Content-Type") != "text/event-json" {
			continue
		}
		var m map[string]string
		s.check(json.Unmarshal(b, &m))
		if m["Event-Name"] == "CHANNEL_HANGUP_COMPLETE" && kind != "CHANNEL_HANGUP_COMPLETE" {
			s.t.Fatal("unexpected terminal event waiting for " + kind)
		}
		if m["Event-Name"] == kind {
			return m
		}
	}
}
func newNative(t *testing.T) *nativeSwitch {
	s := &nativeSwitch{t: t}
	const home = "/voice-runtime"
	for _, d := range []string{"conf", "run", "log", "db", "temp", "cache", "storage", "recordings", "prompts"} {
		s.check(os.Mkdir(home+"/"+d, 0700))
	}
	raw, e := os.ReadFile("/template.xml")
	s.check(e)
	password := rand.Text()
	s.check(os.WriteFile(home+"/conf/freeswitch.xml", bytes.ReplaceAll(raw, []byte("__VOICE_ESL_PASSWORD__"), []byte(password)), 0600))
	wav := new(bytes.Buffer)
	wav.WriteString("RIFF")
	put := func(x any) { s.check(binary.Write(wav, binary.LittleEndian, x)) }
	put(uint32(16036))
	wav.WriteString("WAVEfmt ")
	put(uint32(16))
	put(uint16(1))
	put(uint16(1))
	put(uint32(8000))
	put(uint32(16000))
	put(uint16(2))
	put(uint16(16))
	wav.WriteString("data")
	put(uint32(16000))
	for i := 0; i < 8000; i++ {
		put(int16(6000 * math.Sin(2*math.Pi*440*float64(i)/8000)))
	}
	s.check(os.WriteFile(home+"/prompts/secure.wav", wav.Bytes(), 0600))
	args := []string{"-nf", "-nc", "-nonat", "-nonatmap", "-base", home, "-mod", "/opt/freeswitch/mod", "-scripts", "/opt/freeswitch/scripts"}
	for _, d := range []string{"conf", "run", "log", "db", "temp", "cache", "storage", "recordings"} {
		args = append(args, "-"+d, home+"/"+d)
	}
	cmd := exec.Command("/opt/freeswitch/bin/freeswitch", args...)
	cmd.Stdout = &s.logs
	cmd.Stderr = &s.logs
	s.check(cmd.Start())
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		if bytes.Contains(s.logs.Bytes(), []byte(marker)) {
			t.Error("marker in switch output")
		}
	})
	for i := 0; i < 75; i++ {
		s.conn, e = net.DialTimeout("tcp4", "127.0.0.1:8021", time.Second)
		if e == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	s.check(e)
	t.Cleanup(func() { s.conn.Close() })
	s.check(s.conn.SetDeadline(time.Now().Add(22 * time.Second)))
	s.reader = bufio.NewReader(s.conn)
	s.next()
	for _, cmd := range []string{"auth " + password, "event json CHANNEL_PARK CHANNEL_EXECUTE_COMPLETE CHANNEL_HANGUP_COMPLETE"} {
		s.send(cmd)
		h, _ := s.next()
		if !strings.HasPrefix(h.Get("Reply-Text"), "+OK") {
			t.Fatal("event setup")
		}
	}
	time.Sleep(800 * time.Millisecond)
	s.startCall()
	m := s.event("CHANNEL_PARK")
	s.call = m["Unique-ID"]
	s.core = m["Core-UUID"]
	if !uuid.MatchString(s.call) || !uuid.MatchString(s.core) || m["variable_sensitive_dtmf"] != "true" {
		t.Fatal("unsafe park")
	}
	t.Log("park verified")
	return s
}

func (s *nativeSwitch) startCall() {
	socket := func() *net.UDPConn {
		c, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		s.check(e)
		s.t.Cleanup(func() { c.Close() })
		s.check(c.SetDeadline(time.Now().Add(15 * time.Second)))
		return c
	}
	sip := socket()
	s.rtp = socket()
	from := "<sip:probe@" + sip.LocalAddr().String() + ">;tag=" + rand.Text()
	to := "<sip:7002@127.0.0.1:5060>"
	id := rand.Text() + "@127.0.0.1"
	send := func(method, target, body string) {
		msg := fmt.Sprintf("%s %s SIP/2.0\r\nVia: SIP/2.0/UDP %s;branch=z9hG4bK%s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: 1 %s\r\nContact: <sip:probe@%s>\r\nMax-Forwards: 10\r\nContent-Type: application/sdp\r\nContent-Length: %d\r\n\r\n%s", method, target, sip.LocalAddr(), rand.Text(), from, to, id, method, sip.LocalAddr(), len(body), body)
		_, e := sip.WriteToUDP([]byte(msg), &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 5060})
		s.check(e)
	}
	send("INVITE", "sip:7002@127.0.0.1:5060", fmt.Sprintf("v=0\r\no=probe 1 1 IN IP4 127.0.0.1\r\ns=protected\r\nc=IN IP4 127.0.0.1\r\nt=0 0\r\nm=audio %d RTP/AVP 0 101\r\na=rtpmap:0 PCMU/8000\r\na=rtpmap:101 telephone-event/8000\r\na=fmtp:101 0-15\r\na=ptime:20\r\na=sendrecv\r\n", s.rtp.LocalAddr().(*net.UDPAddr).Port))
	for {
		b := make([]byte, 8192)
		n, addr, e := sip.ReadFromUDP(b)
		s.check(e)
		if addr.String() != "127.0.0.1:5060" {
			s.t.Fatal("SIP peer")
		}
		msg := string(b[:n])
		if strings.HasPrefix(msg, "SIP/2.0 1") {
			continue
		}
		if !strings.HasPrefix(msg, "SIP/2.0 200") || !strings.Contains(msg, "101 telephone-event") {
			s.t.Fatal("SIP negotiation")
		}
		var port int
		var contact string
		for _, line := range strings.Split(msg, "\r\n") {
			if strings.HasPrefix(line, "To: ") {
				to = line[4:]
			}
			if strings.HasPrefix(line, "Contact: ") {
				contact = strings.Trim(line[9:], "<>")
			}
			if strings.HasPrefix(line, "m=audio ") {
				fmt.Sscanf(line, "m=audio %d", &port)
			}
		}
		if port < 16384 || port > 16407 || !strings.Contains(contact, "127.0.0.1") {
			s.t.Fatal("invalid target")
		}
		send("ACK", contact, "")
		s.peer = &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
		return
	}
}
func (s *nativeSwitch) execute(id string, r *Receiver) {
	arg := "/opt/freeswitch/scripts/collect.lua " + id
	s.send("sendmsg " + s.call + "\ncall-command: execute\nexecute-app-name: lua\nexecute-app-arg: " + arg)
	packet := make([]byte, 2048)
	s.check(s.rtp.SetReadDeadline(time.Now().Add(4 * time.Second)))
	for j := 0; j < 10; j++ {
		p := bytes.Repeat([]byte{255}, 172)
		p[0] = 128
		p[1] = 0
		binary.BigEndian.PutUint16(p[2:], uint16(j))
		binary.BigEndian.PutUint32(p[4:], uint32(160*j))
		binary.BigEndian.PutUint32(p[8:], 123456)
		_, err := s.rtp.WriteToUDP(p, s.peer)
		s.check(err)
		time.Sleep(20 * time.Millisecond)
	}
	for {
		n, addr, e := s.rtp.ReadFromUDP(packet)
		s.check(e)
		if addr.String() == s.peer.String() && n == 172 && (packet[1]&127) == 0 && bytes.Count(packet[12:172], []byte{255}) < 120 {
			break
		}
	}
	r.mu.Lock()
	claimed := r.ops[id] != nil && r.ops[id].claimed && len(r.ops[id].sealed) == 0
	r.mu.Unlock()
	if !claimed {
		s.t.Fatal("missing native claim before input")
	}
	s.t.Log("one-use claim and native prompt verified")
	var seq uint16 = 10
	send := func(b []byte, ts uint32) {
		b[0] = 128
		binary.BigEndian.PutUint16(b[2:], seq)
		binary.BigEndian.PutUint32(b[4:], ts)
		binary.BigEndian.PutUint32(b[8:], 123456)
		_, e := s.rtp.WriteToUDP(b, s.peer)
		s.check(e)
		seq++
		time.Sleep(20 * time.Millisecond)
	}
	for _, v := range marker + "#" {
		ts := uint32(seq) * 160
		for i := 0; i < 7; i++ {
			b := make([]byte, 16)
			b[1] = 101
			if i == 0 {
				b[1] |= 128
			}
			b[12] = byte(v - '0')
			if v == '#' {
				b[12] = 11
			}
			b[13] = 10
			if i >= 4 {
				b[13] |= 128
			}
			binary.BigEndian.PutUint16(b[14:], uint16(min(i+1, 4)*160))
			send(b, ts)
		}
		for i := 0; i < 4; i++ {
			b := bytes.Repeat([]byte{255}, 172)
			b[1] = 0
			send(b, uint32(seq)*160)
		}
	}
	for {
		m := s.event("CHANNEL_EXECUTE_COMPLETE")
		if m["Application"] != "lua" {
			continue
		}
		if m["Application-Data"] != arg || m["Unique-ID"] != s.call || m["Core-UUID"] != s.core || m["variable_sensitive_dtmf"] != "true" {
			s.t.Fatal("wrong execution completion")
		}
		break
	}
	s.t.Log("exact execution completion")
}
func (s *nativeSwitch) finish() {
	s.send("api uuid_kill " + s.call)
	m := s.event("CHANNEL_HANGUP_COMPLETE")
	if m["Unique-ID"] != s.call || m["Core-UUID"] != s.core {
		s.t.Fatal("wrong release")
	}
	files, err := os.ReadDir("/voice-runtime/recordings")
	s.check(err)
	if len(files) != 0 {
		s.t.Fatal("unexpected recording")
	}
	s.t.Log("native hangup verified, no recording")
}
