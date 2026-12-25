//go:build connectorlab

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
)

// This entry point exists only in the dedicated offline Linux lab binary.
const labRoot = "/lab"

type labTenant struct {
	Slug, ID, Queue, Binding, Account, KeyHex, Password string
	Agent, Quality, Reporting, Station                  string
	QualityPeer, PeerPassword                           string
}
type labConfig struct {
	Control string
	Tenants []labTenant
}
type labProof struct {
	Fetched, Sent        int
	MessageID, Recipient string
}

func labRun(args []string) error {
	invalid := errors.New("invalid lab runtime")
	if _, err := os.Stat("/.dockerenv"); err != nil || len(args) < 1 || os.Geteuid() == 0 {
		return invalid
	}
	ifaces, err := net.Interfaces()
	if err != nil || len(ifaces) != 1 || ifaces[0].Flags&net.FlagLoopback == 0 {
		return invalid
	}
	if args[0] == "fixture" && len(args) == 1 {
		return labFixture()
	}
	var c labConfig
	raw, err := os.ReadFile(labRoot + "/lab.json")
	if err != nil || json.Unmarshal(raw, &c) != nil || len(c.Tenants) != 3 || len(c.Control) < 32 {
		return invalid
	}
	if args[0] == "serve" && len(args) == 1 {
		return labServe(c)
	}
	if args[0] == "effects" && len(args) == 1 {
		p, err := labReceipts()
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]int{"fetched": p.Fetched, "sent": p.Sent})
	}
	return labClient(c, args)
}

func main() {
	if err := labRun(os.Args[1:]); err != nil {
		// Never print raw HTTP, provider, configuration or database errors.
		fmt.Fprintf(os.Stderr, "lab command failed (%T)\n", err)
		os.Exit(1)
	}
}
