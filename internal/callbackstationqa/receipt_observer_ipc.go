//go:build linux && amd64 && callbackstationqa

package callbackstationqa

import "projectpoutinev2/internal/callbackreceipt"

const MaxReceiptObserverFrameBytes = 4096

// ReceiptObserverRequest supplies fixture configuration to an observer child.
// The child obtains receipt evidence from its own native subscription.
type ReceiptObserverRequest struct {
	Mode    string                `json:"mode"`
	Scope   callbackreceipt.Scope `json:"scope"`
	Address string                `json:"address,omitempty"`
}

type ReceiptObserverMessage struct {
	Kind    string              `json:"kind"`
	Ack     callbackreceipt.Ack `json:"ack,omitzero"`
	Pending int                 `json:"pending"`
}
