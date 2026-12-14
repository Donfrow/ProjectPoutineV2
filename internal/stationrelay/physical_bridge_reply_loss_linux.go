//go:build callbackstationqa

package stationrelay

import (
	"bytes"
	"context"
	"errors"
	"net"
	"time"

	"projectpoutinev2/internal/voicewire"
)

var ErrPhysicalBridgeNativeReplyLostQA = errors.New("physical bridge command reached the native socket and its reply was deliberately lost")

// ExecutePhysicalBridgeWithNativeReplyLossQA uses the real local ESL connection.
// Only the outbound bridge command interrupts the response path after its full write.
func ExecutePhysicalBridgeWithNativeReplyLossQA(ctx context.Context, scope PhysicalBridgeScope, proof PhysicalBridgeProof,
	grant voicewire.CallbackPhysicalBridgeGrantResponse, creds PhysicalBridgeCredentials, spend func() error) error {
	var setupUntil time.Time
	if scope.SetupUntil != nil {
		setupUntil = *scope.SetupUntil
	}
	confirmed := false
	err := executePhysicalBridge(ctx, scope, proof, grant, creds, spend,
		func(ctx context.Context) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
			if err != nil {
				return nil, err
			}
			return &physicalBridgeNativeReplyLossConnection{
				Conn:      conn,
				command:   []byte("api " + signPhysicalBridgeWindow(creds.SigningKey, proof.Envelope, grant, setupUntil) + "\n\n"),
				confirmed: func() { confirmed = true },
			}, nil
		}, time.Now)
	if confirmed && err != nil {
		return ErrPhysicalBridgeNativeReplyLostQA
	}
	return err
}

type physicalBridgeNativeReplyLossConnection struct {
	net.Conn
	command   []byte
	confirmed func()
}

func (c *physicalBridgeNativeReplyLossConnection) Write(body []byte) (int, error) {
	n, err := c.Conn.Write(body)
	if err != nil || n != len(body) || !bytes.Equal(body, c.command) {
		return n, err
	}
	if err := c.Conn.Close(); err != nil {
		return n, err
	}
	c.confirmed()
	// Tell the normal native adapter to return before invoking its reader.
	return n, ErrPhysicalBridgeNativeReplyLostQA
}
