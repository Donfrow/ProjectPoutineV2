package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"os"
	"path/filepath"
	"time"
)

func loadCallbackStationClientCA(path string) (*x509.Certificate, error) {
	if path == "" {
		return nil, nil
	}
	if !filepath.IsAbs(path) {
		return nil, errors.New("client CA path must be absolute")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("client CA is unavailable")
	}
	root, err := parseCallbackPhysicalEndClientCA(data, time.Now())
	if err != nil {
		return nil, errors.New("client CA must be a single current root certificate")
	}
	return root, nil
}

func addCallbackStationClientCA(roots *x509.CertPool, root *x509.Certificate, legacyPEM []byte, dedicated []*x509.Certificate) error {
	if callbackClientCAUsesLegacyKey(root, legacyPEM) {
		return errors.New("callback Browser or Station client CA overlaps a legacy voice trust root")
	}
	for _, existing := range dedicated {
		if bytes.Equal(root.RawSubjectPublicKeyInfo, existing.RawSubjectPublicKeyInfo) {
			return errors.New("callback Browser or Station client CA overlaps another dedicated voice trust root")
		}
	}
	roots.AddCert(root)
	return nil
}

func (app *application) verifyDedicatedCallbackStationClient(state tls.ConnectionState) (bool, error) {
	if link := app.callbackBrowserLink; link != nil && link.activation != nil && link.activation.clientCA != nil {
		allowed, belongs := link.activation.privateClient(&state)
		if belongs {
			if allowed {
				return true, nil
			}
			return true, errors.New("callback Browser client has the wrong trust root or purpose")
		}
	}
	if station := app.callbackStation; station != nil && station.activation != nil && station.activation.clientCA != nil {
		allowed, belongs := station.activation.verifyStationTLS(state)
		if belongs {
			if allowed {
				return true, nil
			}
			return true, errors.New("callback Station client has the wrong trust root or purpose")
		}
	}
	return false, nil
}
