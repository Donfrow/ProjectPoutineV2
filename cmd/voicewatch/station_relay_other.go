//go:build !linux

package main

import "errors"

func commandStationRelay(string) error {
	return errors.New("private station relay requires Linux")
}
