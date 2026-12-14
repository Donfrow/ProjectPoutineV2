package voicewire

import "time"

const (
	CallbackBrowserLinkAdapterName = "callback-browser-adapter.projectpoutine-v2.internal"
	CallbackBrowserLinkCheckout    = "/internal/voice/v1/callback-browser/checkout"
	CallbackBrowserLinkAnswer      = "/internal/voice/v1/callback-browser/answer"
	CallbackBrowserLinkLease       = "/internal/voice/v1/callback-browser/lease"
	CallbackBrowserLinkOwnerLease  = "/internal/voice/v1/callback-browser/owner-lease"
)

type CallbackBrowserLinkScope struct {
	Tenant      string `json:"tenant"`
	Attempt     string `json:"attempt"`
	Runtime     string `json:"runtime"`
	Request     string `json:"request"`
	Grant       string `json:"grant"`
	AdapterBoot string `json:"adapterBoot"`
	Revision    int64  `json:"revision"`
}

func (s CallbackBrowserLinkScope) Valid() bool {
	return IsUUID(s.Tenant) && IsUUID(s.Attempt) && IsUUID(s.Runtime) && IsUUID(s.Request) &&
		IsUUID(s.Grant) && IsUUID(s.AdapterBoot) && s.Revision > 0
}

type CallbackBrowserLinkAnswerRequest struct {
	CallbackBrowserLinkScope
	Lease  string `json:"lease"`
	Answer string `json:"answer"`
}

type CallbackBrowserLinkLeaseRequest struct {
	CallbackBrowserLinkScope
	Lease string `json:"lease"`
	Ready bool   `json:"ready"`
}

type CallbackBrowserLinkOffer struct {
	Offer    string    `json:"offer"`
	Lease    string    `json:"lease"`
	Deadline time.Time `json:"deadline"`
}

type CallbackBrowserLinkReady struct {
	Deadline         time.Time  `json:"deadline"`
	ReadyUntil       time.Time  `json:"readyUntil"`
	ConnectedUntil   *time.Time `json:"connectedUntil,omitempty"`
	ConnectedLeaseID string     `json:"connectedLeaseId,omitempty"`
}
