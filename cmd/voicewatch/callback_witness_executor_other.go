//go:build !linux

package main

import "context"

func runPrivateExecutor(context.Context) error { return errWitness }
