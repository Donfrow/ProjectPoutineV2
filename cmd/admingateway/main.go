package main

import (
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

const node = "k3d-projectpoutine-v2-dev-server-0"

func main() {
	host := net.ParseIP(os.Getenv("BRIDGE_HOST"))
	if host.To4() == nil || host.IsUnspecified() {
		log.Fatal("missing Docker bridge address")
	}
	for port, target := range map[string]string{
		"28443": node + ":31443", "28444": node + ":31444",
		"18445": "127.0.0.1:28445", "28446": node + ":31446",
	} {
		l, err := net.Listen("tcp4", ":"+port)
		if err != nil {
			log.Fatal(err)
		}
		go serve(l, host, target, port == "28443" || port == "28446")
	}
	// The portal uses this network namespace's loopback. Give both
	// processes one lifetime, including after a Docker engine restart.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	child := exec.Command("/portal", "--runtime", "/runtime")
	child.Stderr = os.Stderr
	if err := child.Start(); err != nil {
		log.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	select {
	case err := <-done:
		log.Fatalf("tenant portal exited: %v", err)
	case <-stop:
		child.Process.Signal(syscall.SIGTERM)
		<-done
	}
}

func serve(l net.Listener, host net.IP, target string, portal bool) {
	slots := make(chan struct{}, 128)
	for {
		c, err := l.Accept()
		if err != nil {
			log.Fatal(err)
		}
		peer := c.RemoteAddr().(*net.TCPAddr).IP
		if !peer.Equal(host) && !(portal && peer.IsLoopback()) {
			c.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
			go func() { defer func() { <-slots }(); relay(c, target) }()
		default:
			c.Close()
		}
	}
}

// Forward opaque TLS. Resolve the node again on each connection.
func relay(c net.Conn, target string) {
	defer c.Close()
	upstream, err := net.DialTimeout("tcp4", target, 4*time.Second)
	if err != nil {
		return
	}
	defer upstream.Close()
	deadline := time.Now().Add(8 * time.Hour)
	c.SetDeadline(deadline)
	upstream.SetDeadline(deadline)
	done := make(chan error, 2)
	pump := func(dst, src net.Conn) {
		_, err := io.Copy(dst, src)
		dst.(*net.TCPConn).CloseWrite()
		done <- err
	}
	go pump(c, upstream)
	go pump(upstream, c)
	if <-done == nil {
		select {
		case <-done:
		case <-time.After(30 * time.Second):
		}
	}
}
