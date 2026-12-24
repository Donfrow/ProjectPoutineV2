//go:build connectorlab && !workbench

package main

import (
	"context"
	"net/http"
)

const benchEnabled = false

func benchRegister(*http.ServeMux, *application, labConfig) {}
func benchCallbackWorker(context.Context, labConfig)        {}
func benchCall(labHTTP, labConfig, []string) error          { return errConnector }
