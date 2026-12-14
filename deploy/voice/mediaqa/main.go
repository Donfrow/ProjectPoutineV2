// mediaqa verifies the fixed echo, observation and admission routes of the isolated switch.
package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"projectpoutinev2/internal/localsip"
)

func loopback(port int) *net.UDPAddr {
	return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
}

func until(ctx context.Context, duration time.Duration) time.Time {
	end := time.Now().Add(duration)
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(end) {
		return deadline
	}
	return end
}

func runCall(ctx context.Context) (int, error) {
	sip, err := net.ListenUDP("udp4", loopback(0))
	if err != nil {
		return 0, fmt.Errorf("open local SIP socket: %w", err)
	}
	defer sip.Close()
	rtp, err := net.ListenUDP("udp4", loopback(0))
	if err != nil {
		return 0, fmt.Errorf("open local RTP socket: %w", err)
	}
	defer rtp.Close()
	dialog := localsip.NewDialog(sip, localsip.Echo)
	defer dialog.Cleanup(ctx)
	port, err := dialog.Establish(ctx, rtp.LocalAddr().(*net.UDPAddr).Port)
	if err != nil {
		return 0, err
	}
	stream := newRTPStream(rtp, port)
	frames, err := stream.echo(ctx)
	if err != nil {
		return 0, err
	}
	byeCtx, stopMedia := context.WithCancel(ctx)
	mediaDone := make(chan struct{})
	go func() {
		defer close(mediaDone)
		stream.keepalive(byeCtx)
	}()
	err = dialog.Terminate(ctx)
	stopMedia()
	<-mediaDone
	if err != nil {
		return 0, err
	}
	return frames, nil
}

func runPark(ctx context.Context, admission, switchBye bool) error {
	sip, err := net.ListenUDP("udp4", loopback(0))
	if err != nil {
		return fmt.Errorf("open local SIP socket: %w", err)
	}
	defer sip.Close()
	rtp, err := net.ListenUDP("udp4", loopback(0))
	if err != nil {
		return fmt.Errorf("open local RTP socket: %w", err)
	}
	defer rtp.Close()
	target, extension := localsip.Park, "7002"
	hold := 7 * time.Second
	if admission {
		target, extension = localsip.Admission, "7003"
		hold = 12 * time.Second
	}
	dialog := localsip.NewDialog(sip, target)
	defer dialog.Cleanup(ctx)
	port, err := dialog.Establish(ctx, rtp.LocalAddr().(*net.UDPAddr).Port)
	if err != nil {
		return err
	}
	started := time.Now()
	if admission {
		fmt.Println("V2 loopback 7003 established.")
	}
	mediaCtx, stopMedia := context.WithCancel(ctx)
	mediaDone := make(chan struct{})
	go func() {
		defer close(mediaDone)
		newRTPStream(rtp, port).keepalive(mediaCtx)
	}()
	defer func() {
		stopMedia()
		<-mediaDone
	}()
	if switchBye {
		if err := dialog.AwaitRemoteBye(ctx); err != nil {
			return err
		}
		elapsed := time.Since(started)
		if elapsed < 16*time.Second || elapsed > 25*time.Second {
			return fmt.Errorf("switch-originated BYE fell outside the 20-second park fixture window: %s", elapsed.Round(time.Millisecond))
		}
		fmt.Printf("V2 loopback %s received a matched switch BYE and sent its 200 response after %s.\n", extension, elapsed.Round(time.Millisecond))
		return nil
	}
	// Keep the call open while an independent reader checks the PARK record.
	open := time.NewTimer(hold)
	defer open.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-open.C:
	}
	if err := dialog.Terminate(ctx); err != nil {
		return err
	}
	fmt.Printf("V2 loopback %s received a matched 200 reply to the client BYE.\n", extension)
	return nil
}

func main() {
	var mode string
	switch {
	case len(os.Args) == 1:
		mode = "echo"
	case len(os.Args) == 2:
		mode = os.Args[1]
	default:
		fmt.Fprintln(os.Stderr, "V2 loopback media QA accepts only fixed fixture modes")
		os.Exit(1)
	}
	root, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch mode {
	case "park-client-bye", "park-switch-bye", "admission-client-bye", "admission-switch-bye":
		ctx, cancel := context.WithTimeout(root, 30*time.Second)
		defer cancel()
		if err := runPark(ctx, mode == "admission-client-bye" || mode == "admission-switch-bye",
			mode == "park-switch-bye" || mode == "admission-switch-bye"); err != nil {
			fmt.Fprintf(os.Stderr, "V2 loopback park QA: %v\n", err)
			os.Exit(1)
		}
		return
	case "bridge-caller", "bridge-caller-remote-bye", "bridge-caller-soak",
		"bridge-station", "bridge-station-bye", "bridge-station-expire":
		ctx, cancel := context.WithTimeout(root, 47*time.Second)
		defer cancel()
		if err := runBridgeFixture(ctx, mode); err != nil {
			fmt.Fprintf(os.Stderr, "V2 loopback bridge QA: %v\n", err)
			os.Exit(1)
		}
		return
	case "browser-caller":
		ctx, cancel := context.WithTimeout(root, 48*time.Second)
		defer cancel()
		if err := runBrowserCaller(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "V2 browser-microphone QA: %v\n", err)
			os.Exit(1)
		}
		return
	case "echo":
	default:
		fmt.Fprintln(os.Stderr, "V2 loopback media QA accepts only fixed fixture modes")
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(root, 21*time.Second)
	defer cancel()
	var echoed [2]int
	for i := range echoed {
		if i > 0 {
			// Let the switch's one-second session budget refill before the next independent dialog.
			select {
			case <-ctx.Done():
				fmt.Fprintln(os.Stderr, "V2 loopback media QA exceeded its dialog time budget")
				os.Exit(1)
			case <-time.After(1100 * time.Millisecond):
			}
		}
		count, err := runCall(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "V2 loopback media QA dialog %d: %v\n", i+1, err)
			os.Exit(1)
		}
		echoed[i] = count
	}
	fmt.Printf("V2 loopback SIP/PCMU echo passed: dialogs=2, frames=%d/%d.\n", echoed[0], echoed[1])
}
